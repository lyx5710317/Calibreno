package aimemory

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestStorePersistsLibraryMemories(t *testing.T) {
	ctx := t.Context()
	root := filepath.Join(t.TempDir(), "记忆 #1")
	store := NewStore(root)
	defer store.Close()

	suggestion, err := store.Add(ctx, "mine", Rule, "优先用 Kindle\t读取日文 EPUB", Agent)
	if err != nil || suggestion.Confirmed || suggestion.Source != Agent {
		t.Fatalf("save suggestion: %+v, %v", suggestion, err)
	}
	other, err := store.Add(ctx, "other", Rule, suggestion.Text, Manual)
	if err != nil || !other.Confirmed || other.ID == suggestion.ID {
		t.Fatalf("save to separate library: %+v, %v", other, err)
	}
	results, err := store.Search(ctx, "mine", "日文 kindle", Rule, 0)
	if err != nil || len(results) != 0 {
		t.Fatalf("search before confirmation: %+v, %v", results, err)
	}

	confirmed, err := store.Add(ctx, "mine", Rule, "  优先用 ｋｉｎｄｌｅ 读取日文 EPUB  ", Manual)
	if err != nil || !confirmed.Confirmed || confirmed.ID != suggestion.ID || confirmed.Source != Agent {
		t.Fatalf("manual confirmation of suggestion: %+v, %v", confirmed, err)
	}
	retry, err := store.Add(ctx, "mine", Rule, suggestion.Text, Agent)
	if err != nil || retry != confirmed {
		t.Fatalf("retry changed the saved rule: %+v, %v", retry, err)
	}

	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := NewStore(root)
	defer reopened.Close()
	results, err = reopened.Search(ctx, "mine", "日文 KINDLE", Rule, 0)
	if err != nil || len(results) != 1 || results[0] != confirmed {
		t.Fatalf("confirmed memory after reopen: %+v, %v", results, err)
	}
	results, err = reopened.Search(ctx, "mine", "kindle", Decision, 0)
	if err != nil || len(results) != 0 {
		t.Fatalf("search for another kind: %+v, %v", results, err)
	}
	results, err = reopened.List(ctx, "other")
	if err != nil || len(results) != 1 || results[0] != other {
		t.Fatalf("wrong library after reopen: %+v, %v", results, err)
	}
}

func TestStoreUpdatesAndDeletesWithinLibrary(t *testing.T) {
	ctx := t.Context()
	store := NewStore("")
	defer store.Close()
	suggestion, err := store.Add(ctx, "mine", Preference, "text from agent", Agent)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Add(ctx, "mine", Decision, "mixed-case text", Manual)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := store.Update(ctx, "other", suggestion.ID, Rule, "wrong library", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update outside owning library: %v", err)
	}
	if err := store.Delete(ctx, "other", suggestion.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete outside owning library: %v", err)
	}
	if _, err := store.Update(ctx, "mine", suggestion.ID, Decision, "MIXED-CASE TEXT", true); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("update to duplicate: %v", err)
	}
	entries, err := store.List(ctx, "mine")
	if err != nil || len(entries) != 2 || entries[0] != suggestion {
		t.Fatalf("pending suggestion after failed writes: %+v, %v", entries, err)
	}

	confirmed, err := store.Update(ctx, "mine", suggestion.ID, Rule, "edited and confirmed", true)
	if err != nil || !confirmed.Confirmed || confirmed.Source != Agent || confirmed.CreatedAt != suggestion.CreatedAt {
		t.Fatalf("confirm edited candidate: %+v, %v", confirmed, err)
	}
	edited, err := store.Update(ctx, "mine", suggestion.ID, Rule, "edited again", false)
	if err != nil || !edited.Confirmed || edited.Text != "edited again" {
		t.Fatalf("edit confirmed memory: %+v, %v", edited, err)
	}
	if err := store.Delete(ctx, "mine", suggestion.ID); err != nil {
		t.Fatal(err)
	}
	results, err := store.Search(ctx, "mine", "edited", "", 0)
	if err != nil || len(results) != 0 {
		t.Fatalf("search after deletion: %+v, %v", results, err)
	}
}

func TestStoreValidatesUserAndAgentInput(t *testing.T) {
	ctx := t.Context()
	store := NewStore("")
	defer store.Close()
	for _, input := range []struct {
		library string
		kind    Kind
		text    string
		source  Source
	}{
		{" ", Rule, "valid text", Manual},
		{"mine", Kind("unknown"), "valid text", Manual},
		{"mine", Rule, "\u3000\n", Manual},
		{"mine", Rule, "bad\xFFutf8", Manual},
		{"mine", Rule, "bad\x00text", Manual},
		{"mine", Rule, strings.Repeat("书", MaxTextRunes+1), Manual},
		{"mine", Rule, "valid text", Source("unknown")},
	} {
		_, err := store.Add(ctx, input.library, input.kind, input.text, input.source)
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("accepted invalid input: %v", err)
		}
	}
	if _, err := store.Search(ctx, "mine", "", Kind("unknown"), 1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("accepted invalid kind filter: %v", err)
	}
	if _, err := store.Add(ctx, "mine", Rule, strings.Repeat("书", MaxTextRunes), Manual); err != nil {
		t.Fatalf("rejected the valid size limit: %v", err)
	}
}

func TestStoreDeduplicatesConcurrentSuggestions(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	first, second := NewStore(root), NewStore(root)
	defer first.Close()
	defer second.Close()
	var group sync.WaitGroup
	for i := range 16 {
		store := first
		if i%2 == 1 {
			store = second
		}
		group.Go(func() {
			if _, err := store.Add(ctx, "mine", Rule, "use NeoDB first", Agent); err != nil {
				t.Errorf("concurrent add: %v", err)
			}
		})
	}
	group.Wait()
	entries, err := first.List(ctx, "mine")
	if err != nil || len(entries) != 1 || entries[0].Confirmed {
		t.Fatalf("after repeated suggestions: %+v, %v", entries, err)
	}
}

func TestConcurrentFirstOpenAndConfirmation(t *testing.T) {
	root := t.TempDir()
	start := make(chan struct{})
	var group sync.WaitGroup
	for i := range 4 {
		group.Go(func() {
			s := NewStore(root)
			defer s.Close()
			<-start
			source := Agent
			if i == 1 {
				source = Manual
			}
			if _, err := s.Add(t.Context(), "mine", Rule, "Read in order", source); err != nil {
				t.Errorf("first write: %v", err)
			}
		})
	}
	close(start)
	group.Wait()
	reopened := NewStore(root)
	defer reopened.Close()
	entries, err := reopened.List(t.Context(), "mine")
	if err != nil || len(entries) != 1 || !entries[0].Confirmed {
		t.Fatalf("concurrent confirmation was lost: %+v, %v", entries, err)
	}
}

func TestStoreClosePreservesSuccessfulWrites(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	store := NewStore(root)
	defer store.Close()
	initial, err := store.Add(ctx, "mine", Rule, "initial memory", Manual)
	if err != nil {
		t.Fatal(err)
	}
	const writers = 16
	start := make(chan struct{})
	saved := make(chan Entry, writers)
	var group sync.WaitGroup
	for i := range writers {
		group.Go(func() {
			<-start
			entry, err := store.Add(ctx, "mine", Rule, "memory "+strconv.Itoa(i), Agent)
			if err == nil {
				saved <- entry
			}
		})
	}
	close(start)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	group.Wait()
	close(saved)
	if _, err := store.Add(ctx, "mine", Rule, "late memory", Agent); err == nil {
		t.Fatal("closed store accepted a write")
	}

	expected := map[string]Entry{initial.ID: initial}
	for entry := range saved {
		expected[entry.ID] = entry
	}
	reopened := NewStore(root)
	defer reopened.Close()
	entries, err := reopened.List(ctx, "mine")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(expected) {
		t.Fatalf("reopened database has %d entries, want %d successful writes", len(entries), len(expected))
	}
	for _, entry := range entries {
		if entry != expected[entry.ID] {
			t.Fatal("reopened database did not preserve a successful write")
		}
	}
}
