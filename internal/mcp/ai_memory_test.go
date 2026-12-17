package mcp

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"dalibre/internal/aimemory"
)

type memoryTestHost struct {
	*testHost
	store  *aimemory.Store
	search func(context.Context, string, string, aimemory.Kind, int) ([]aimemory.Entry, error)
}

func (h *memoryTestHost) SearchAIMemory(ctx context.Context, libraryID, query string, kind aimemory.Kind, limit int) ([]aimemory.Entry, error) {
	if h.search != nil {
		return h.search(ctx, libraryID, query, kind, limit)
	}
	return h.store.Search(ctx, libraryID, query, kind, limit)
}

func (h *memoryTestHost) ProposeAIMemory(ctx context.Context, libraryID string, kind aimemory.Kind, text string) (aimemory.Entry, error) {
	return h.store.Add(ctx, libraryID, kind, text, aimemory.Agent)
}

func TestAIMemoryTools(t *testing.T) {
	lib := testLibrary(t)
	store := aimemory.NewStore("")
	t.Cleanup(func() { store.Close() })
	ctx := context.Background()
	const confirmedText = "优先校对中文书籍的出版社"
	confirmed, err := store.Add(ctx, lib.UUID(), aimemory.Preference, confirmedText, aimemory.Manual)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(ctx, "other-library", aimemory.Preference, confirmedText, aimemory.Manual); err != nil {
		t.Fatal(err)
	}
	h := &memoryTestHost{testHost: &testHost{lib: lib}, store: store}
	s := New(h, "test", false)
	cs := connect(t, s)
	checkTools := func(want bool) {
		t.Helper()
		names := toolNames(t, cs)
		if slices.Contains(names, searchAIMemoryTool) != want || slices.Contains(names, proposeAIMemoryTool) != want {
			t.Errorf("want memory tools present=%t, got %v", want, names)
		}
		var info libraryContext
		if msg := call(t, cs, "get_library_context", noIn{}, &info); msg != "" || info.LibraryID != lib.UUID() || info.AIMemoryAvailable != want {
			t.Errorf("library context: %+v (error %q)", info, msg)
		}
	}

	checkTools(false)
	s.SetAIMemoryEnabled(true)
	grant := s.currentAIMemoryGrant()
	checkTools(true)
	s.SetAllowChanges(true)
	checkTools(true)
	s.SetAllowChanges(false)
	checkTools(true)

	for _, id := range []string{"", " ", "other-library", " " + lib.UUID()} {
		if msg := call(t, cs, searchAIMemoryTool, searchAIMemoryIn{LibraryID: id}, nil); !strings.Contains(msg, "get_library_context") {
			t.Errorf("unexpected search response for library %q: %q", id, msg)
		}
		if msg := call(t, cs, proposeAIMemoryTool, proposeAIMemoryIn{LibraryID: id, Kind: aimemory.Rule, Text: "wrong scope"}, nil); !strings.Contains(msg, "get_library_context") {
			t.Errorf("unexpected proposal response for library %q: %q", id, msg)
		}
	}

	var match searchAIMemoryOut
	if msg := call(t, cs, searchAIMemoryTool, searchAIMemoryIn{LibraryID: lib.UUID(), Query: "中文书籍", Kind: aimemory.Preference}, &match); msg != "" ||
		match.LibraryID != lib.UUID() || len(match.Memories) != 1 || match.Memories[0].ID != confirmed.ID || match.Memories[0].Text != confirmedText {
		t.Fatalf("confirmed memory search: %+v (error %q)", match, msg)
	}

	const proposalText = "转换时保留原始版本"
	var proposal proposeAIMemoryOut
	in := proposeAIMemoryIn{LibraryID: lib.UUID(), Kind: aimemory.Rule, Text: proposalText}
	if msg := call(t, cs, proposeAIMemoryTool, in, &proposal); msg != "" || proposal.Status != "pending" || proposal.ID == "" {
		t.Fatalf("proposal: %+v (error %q)", proposal, msg)
	}
	pendingID := proposal.ID
	if msg := call(t, cs, proposeAIMemoryTool, in, &proposal); msg != "" || proposal.Status != "pending" || proposal.ID != pendingID {
		t.Fatalf("duplicate proposal: %+v (error %q)", proposal, msg)
	}
	if msg := call(t, cs, searchAIMemoryTool, searchAIMemoryIn{LibraryID: lib.UUID(), Query: proposalText}, &match); msg != "" || match.Memories == nil || len(match.Memories) != 0 {
		t.Fatalf("pending memory search: %+v (error %q)", match, msg)
	}
	in.Kind, in.Text = aimemory.Preference, confirmedText
	if msg := call(t, cs, proposeAIMemoryTool, in, &proposal); msg != "" || proposal.Status != "already_confirmed" || proposal.ID != confirmed.ID {
		t.Fatalf("duplicate confirmed memory: %+v (error %q)", proposal, msg)
	}
	if msg := call(t, cs, proposeAIMemoryTool, map[string]any{"library_id": lib.UUID(), "kind": "rule", "text": []string{proposalText}}, nil); msg == "" {
		t.Fatal("malformed text was accepted")
	}
	for _, c := range s.Calls(0) {
		if (c.Tool == searchAIMemoryTool || c.Tool == proposeAIMemoryTool) && (len(c.Args) != 0 || (c.Err != "" && c.Err != "failed")) {
			t.Errorf("private activity wasn't redacted: %+v", c)
		}
	}

	s.SetAIMemoryEnabled(false)
	checkTools(false)
	if _, _, err := s.proposeAIMemory(ctx, grant, in); !errors.Is(err, errAIMemoryDisabled) {
		t.Errorf("stale handler can still propose memories: %v", err)
	}
	s.Close()
	s.SetAIMemoryEnabled(true)
	checkTools(false)
}

func TestAIMemoryUnsupportedHost(t *testing.T) {
	s := New(&testHost{lib: testLibrary(t)}, "test", false)
	s.SetAIMemoryEnabled(true)
	cs := connect(t, s)
	if names := toolNames(t, cs); slices.Contains(names, searchAIMemoryTool) || slices.Contains(names, proposeAIMemoryTool) {
		t.Fatalf("memory tools advertised by unsupported host: %v", names)
	}
}

func TestAIMemoryGrantDoesNotFollowLibrarySwitch(t *testing.T) {
	first, second := testLibrary(t), testLibrary(t)
	h := &memoryTestHost{testHost: &testHost{lib: first}}
	s := New(h, "test", false)
	t.Cleanup(s.Close)
	s.SetAIMemoryEnabled(true)
	firstGrant := s.currentAIMemoryGrant()
	if firstGrant == nil {
		t.Fatal("grant not created for the first library")
	}
	h.lib = second
	ctx := context.Background()
	_, info, err := s.getLibraryContext(ctx, nil, noIn{})
	if err != nil || info.LibraryID != second.UUID() || info.AIMemoryAvailable {
		t.Fatalf("new library inherited memory permission: %+v (%v)", info, err)
	}
	for _, library := range []string{first.UUID(), second.UUID()} {
		if _, _, err := s.searchAIMemory(ctx, firstGrant, searchAIMemoryIn{LibraryID: library}); !errors.Is(err, errAIMemoryLibrary) {
			t.Errorf("stale search gave %v", err)
		}
		if _, _, err := s.proposeAIMemory(ctx, firstGrant, proposeAIMemoryIn{LibraryID: library}); !errors.Is(err, errAIMemoryLibrary) {
			t.Errorf("stale suggestion gave %v", err)
		}
	}
	s.SetAIMemoryEnabled(true)
	if grant := s.currentAIMemoryGrant(); grant == nil || grant == firstGrant || grant.library != second || firstGrant.ctx.Err() == nil {
		t.Fatal("enabling the new library did not replace the old grant")
	}
}

func TestAIMemorySearchEnforcesScope(t *testing.T) {
	lib := testLibrary(t)
	h := &memoryTestHost{testHost: &testHost{lib: lib}}
	h.search = func(_ context.Context, scope, query string, kind aimemory.Kind, limit int) ([]aimemory.Entry, error) {
		if scope != lib.UUID() || query != "EPUB" || kind != aimemory.Rule || limit != 50 {
			t.Errorf("unexpected search parameters: %q, %q, %q, %d", scope, query, kind, limit)
		}
		return []aimemory.Entry{
			{ID: "cross-library", LibraryID: "other", Confirmed: true},
			{ID: "pending", LibraryID: scope},
			{ID: "visible", LibraryID: scope, Kind: aimemory.Rule, Text: "Preserve the source EPUB", Source: aimemory.Manual, Confirmed: true},
		}, nil
	}
	s := New(h, "test", false)
	t.Cleanup(s.Close)
	s.SetAIMemoryEnabled(true)
	cs := connect(t, s)
	var out searchAIMemoryOut
	in := searchAIMemoryIn{LibraryID: lib.UUID(), Query: "EPUB", Kind: aimemory.Rule, Limit: 500}
	if msg := call(t, cs, searchAIMemoryTool, in, &out); msg != "" || len(out.Memories) != 1 || out.Memories[0].ID != "visible" {
		t.Fatalf("out-of-scope search results exposed: %+v (error %q)", out, msg)
	}
}

func TestAIMemoryGrantRevocationCancelsInFlightAccess(t *testing.T) {
	lib := testLibrary(t)
	started := make(chan struct{})
	h := &memoryTestHost{testHost: &testHost{lib: lib}}
	h.search = func(ctx context.Context, scope, _ string, _ aimemory.Kind, _ int) ([]aimemory.Entry, error) {
		close(started)
		<-ctx.Done()
		return []aimemory.Entry{{ID: "confirmed", LibraryID: scope, Confirmed: true}}, nil
	}
	s := New(h, "test", false)
	t.Cleanup(s.Close)
	s.SetAIMemoryEnabled(true)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	finished := make(chan error, 1)
	grant := s.currentAIMemoryGrant()
	go func() {
		_, _, err := s.searchAIMemory(ctx, grant, searchAIMemoryIn{LibraryID: lib.UUID()})
		finished <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("search didn't enter the host")
	}
	s.SetAIMemoryEnabled(false)
	s.SetAIMemoryEnabled(true)
	select {
	case err := <-finished:
		if !errors.Is(err, errAIMemoryDisabled) {
			t.Errorf("stale grant returned %v", err)
		}
	case <-ctx.Done():
		t.Fatal("revocation didn't cancel the search")
	}
}
