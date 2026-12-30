//go:build !lite

package app

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"dalibre/internal/boox"
	"dalibre/internal/calibre"
	"dalibre/internal/mcp"
	"dalibre/internal/settings"
	"dalibre/internal/weread"
)

func mcpTarget(t *testing.T, h mcpHost, kind string) mcp.TransferTarget {
	t.Helper()
	targets, err := h.TransferTargets(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(targets, func(target mcp.TransferTarget) bool { return target.Kind == kind })
	if i < 0 {
		t.Fatalf("missing %s destination: %+v", kind, targets)
	}
	return targets[i]
}

func TestMCPBOOXTransferPinsDestinationAndReportsUnconfirmed(t *testing.T) {
	a := newTestApp(t)
	a.settings.MCP.On = true
	h := mcpHost{a}
	const address = "http://192.168.10.19:8085"
	a.settings.BOOXAddress = address
	target := mcpTarget(t, h, "boox")
	if target.State != "ready" || strings.Contains(target.ID, "192.168.") || !slices.Contains(target.Formats, "EPUB") {
		t.Fatalf("BOOX target = %+v", target)
	}
	calls := 0
	a.readingTransfers.send = func(_ context.Context, gotAddress, format, name, file string) (boox.Outcome, error) {
		calls++
		if gotAddress != address || format != "EPUB" || name != "Dune - Frank Herbert.epub" || a.busy == "" {
			t.Fatalf("send got %q, %q, %q with busy %q", gotAddress, format, name, a.busy)
		}
		if data, err := os.ReadFile(file); err != nil || string(data) != "x" {
			t.Fatalf("expected the synthetic book, got %q, %v", data, err)
		}
		return boox.Unconfirmed, nil
	}
	req := mcp.TransferRequest{LibraryID: a.libID, TargetID: target.ID, BookIDs: []int64{bookID(t, a, "Dune")}}
	var results []mcp.TransferBookResult
	report := func(r mcp.TransferBookResult) { results = append(results, r) }
	a.settings.MCP.ReadOnly = true
	if err := h.SendBooks(t.Context(), req, report); err == nil || calls != 0 {
		t.Fatalf("read-only BOOX send: %v (%d calls)", err, calls)
	}
	a.settings.MCP.ReadOnly = false
	if err := h.SendBooks(t.Context(), req, report); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || len(results) != 1 || results[0].State != "unconfirmed" || results[0].Format != "EPUB" || a.busy != "" {
		t.Fatalf("BOOX result = %+v, calls = %d, busy = %q", results, calls, a.busy)
	}
	a.settings.BOOXAddress = "http://192.168.10.20:8085"
	if next := mcpTarget(t, h, "boox"); next.ID == target.ID {
		t.Fatalf("replacement BOOX reused destination ID: %+v", next)
	}
	if err := h.SendBooks(t.Context(), req, report); err == nil || calls != 1 {
		t.Fatalf("stale destination: %v (%d calls)", err, calls)
	}
	req.TargetID = mcpTarget(t, h, "boox").ID
	a.readingTransfers.send = func(context.Context, string, string, string, string) (boox.Outcome, error) {
		return "", boox.ErrRejected
	}
	a.toasts = nil
	if err := h.SendBooks(t.Context(), req, report); err != nil || len(results) != 2 || results[1].State != "failed" ||
		len(a.toasts) != 1 || !a.toasts[0].error || !strings.Contains(a.toasts[0].text, "Dune") {
		t.Fatalf("rejected BOOX send: %+v, %v, toasts = %+v", results, err, a.toasts)
	}
}

func TestMCPWeReadTransferKeepsPendingAndAvoidsDuplicates(t *testing.T) {
	a := newTestApp(t)
	a.settings.MCP.On = true
	calls := 0
	a.weRead.client = &weReadSendTestClient{send: func(_ string) (weread.Status, error) {
		calls++
		if calls == 1 {
			return weread.StatusPending, nil
		}
		return weread.StatusLoginRequired, nil
	}}
	id, err := a.lib.AddBook(calibre.NewBook{File: sampleEPUB(t, t.TempDir(), importSample{title: "Second file"})})
	if err != nil {
		t.Fatal(err)
	}
	a.reload(nil)
	h := mcpHost{a}
	target := mcpTarget(t, h, "weread")
	if target.State != "ready" || !slices.Equal(target.Formats, []string{"EPUB"}) {
		t.Fatalf("WeRead target = %+v", target)
	}
	req := mcp.TransferRequest{LibraryID: a.libID, TargetID: target.ID, BookIDs: []int64{bookID(t, a, "Dune")}}
	var states, previous []string
	report := func(r mcp.TransferBookResult) {
		states = append(states, r.State)
		previous = append(previous, r.PreviousState)
	}
	for range 2 {
		if err := h.SendBooks(t.Context(), req, report); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 || !slices.Equal(states, []string{"pending", "duplicate"}) ||
		!slices.Equal(previous, []string{"", "pending"}) || len(a.weRead.records) != 1 ||
		a.weRead.records[0].Status != weread.StatusPending || a.weRead.busy || a.busy != "" {
		t.Fatalf("WeRead states = %v, calls = %d, records = %+v, busy = %q", states, calls, a.weRead.records, a.busy)
	}
	req.BookIDs = []int64{id}
	err = h.SendBooks(t.Context(), req, report)
	if err == nil || calls != 2 || !slices.Equal(states, []string{"pending", "duplicate", "login_required"}) ||
		mcpTarget(t, h, "weread").State != "login_required" {
		t.Fatalf("expired login: %v, states = %v, calls = %d", err, states, calls)
	}
}

func TestMCPKOReaderTransferUsesConnectedReaderAndReportsReceipt(t *testing.T) {
	a := newTestApp(t)
	a.settings.MCP.On = true
	pump := queuePosts(a)
	a.settings.Wireless = settings.Wireless{On: true, Port: freePort(t)}
	a.applyDevice()
	pump()
	reader := &koreader{}
	connectKOReader(t, a, pump, reader)
	t.Cleanup(func() { a.device.srv.Close() })
	target := a.mcpTransferDestinations()[0].info
	if target.State != "ready" || !slices.Equal(target.Formats, []string{"EPUB", "PDF"}) {
		t.Fatalf("KOReader target = %+v", target)
	}
	req := mcp.TransferRequest{LibraryID: a.libID, TargetID: target.ID, BookIDs: []int64{bookID(t, a, "Dune")}}
	var results []mcp.TransferBookResult
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- (mcpHost{a}).SendBooks(ctx, req, func(r mcp.TransferBookResult) { results = append(results, r) })
	}()
	for {
		pump()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			if len(results) != 1 || results[0].State != "confirmed" || a.busy != "" {
				t.Fatalf("KOReader results = %+v, busy = %q", results, a.busy)
			}
			reader.mu.Lock()
			defer reader.mu.Unlock()
			if len(reader.got) != 1 || !strings.HasSuffix(reader.got[0], ".epub") {
				t.Fatalf("reader received %q", reader.got)
			}
			return
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		default:
			time.Sleep(time.Millisecond)
		}
	}
}
