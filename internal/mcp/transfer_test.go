package mcp

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"dalibre/internal/batch"
	"dalibre/internal/calibre"
)

type transferTestHost struct {
	conversionTestHost
	send func(context.Context, TransferRequest, func(TransferBookResult)) error
}

func (*transferTestHost) TransferTargets(context.Context) ([]TransferTarget, error) {
	return []TransferTarget{
		{ID: "device-1", Kind: "koreader", Name: "Test reader", State: "ready", Formats: []string{"EPUB"}},
		{ID: "we-1", Kind: "weread", Name: "WeRead", State: "login_required", Formats: []string{"EPUB"}},
	}, nil
}

func (h *transferTestHost) SendBooks(ctx context.Context, req TransferRequest, report func(TransferBookResult)) error {
	return h.send(ctx, req, report)
}

type desktopTestHost struct{ transferTestHost }

func (*desktopTestHost) ListImportBatches(context.Context, *calibre.Library) ([]batch.Summary, error) {
	return nil, nil
}

func (*desktopTestHost) GetImportBatch(context.Context, *calibre.Library, string) (*batch.Batch, error) {
	return nil, nil
}

func TestTransferJobTracksReceiptAndRetries(t *testing.T) {
	lib := testLibrary(t)
	h := &transferTestHost{conversionTestHost: conversionTestHost{testHost: testHost{lib: lib}}}
	started := make(chan TransferRequest, 1)
	finish := make(chan struct{})
	h.send = func(ctx context.Context, req TransferRequest, report func(TransferBookResult)) error {
		if req.RequestID == "test-1" {
			report(TransferBookResult{BookID: req.BookIDs[0], Format: req.Format, State: "confirmed"})
		}
		started <- req
		select {
		case <-finish:
			report(TransferBookResult{BookID: req.BookIDs[1], Format: req.Format, State: "unconfirmed"})
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s := New(h, "test", true)
	t.Cleanup(func() { s.SetAllowChanges(false) })
	cs := connect(t, s)

	var targets transferTargets
	if msg := call(t, cs, "list_transfer_targets", noIn{}, &targets); msg != "" || len(targets.Targets) != 2 {
		t.Fatalf("targets = %+v; %s", targets, msg)
	}
	req := TransferRequest{LibraryID: lib.UUID(), TargetID: "we-1", BookIDs: []int64{1, 2}, Format: "epub", RequestID: "test-1"}
	if msg := call(t, cs, "send_books", req, nil); !strings.Contains(msg, "login_required") {
		t.Fatalf("target that needs login: %s", msg)
	}
	req.TargetID = "device-1"
	start := func(in TransferRequest) transferStatus {
		t.Helper()
		var status transferStatus
		if msg := call(t, cs, "send_books", in, &status); msg != "" || status.JobID == "" {
			t.Fatalf("start = %+v; %s", status, msg)
		}
		return status
	}
	read := func(jobID string) transferStatus {
		t.Helper()
		var status transferStatus
		if msg := call(t, cs, "get_transfer_status", transferJobID{JobID: jobID}, &status); msg != "" {
			t.Fatal(msg)
		}
		return status
	}
	wait := func(jobID, state string) transferStatus {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			status := read(jobID)
			if status.State == state {
				return status
			}
			if time.Now().After(deadline) {
				t.Fatalf("transfer %+v, want %s", status, state)
			}
			time.Sleep(time.Millisecond)
		}
	}
	startedRequest := func() TransferRequest {
		t.Helper()
		select {
		case actual := <-started:
			return actual
		case <-time.After(3 * time.Second):
			t.Fatal("transfer did not start")
			return TransferRequest{}
		}
	}
	job := start(req)
	if actual := startedRequest(); actual.Format != "EPUB" || !slices.Equal(actual.BookIDs, req.BookIDs) {
		t.Fatalf("sent request: %+v", actual)
	}
	if job.State != "queued" || read(job.JobID).Done != 1 {
		t.Fatalf("unexpected job/progress: %+v", job)
	}
	if retry := start(req); retry.JobID != job.JobID {
		t.Fatalf("retry launched a new job: %+v", retry)
	}
	conflict := req
	conflict.BookIDs = []int64{3}
	if msg := call(t, cs, "send_books", conflict, nil); !strings.Contains(msg, "different transfer") {
		t.Fatalf("request ID reuse with other books: %s", msg)
	}
	finish <- struct{}{}
	if done := wait(job.JobID, "partial"); len(done.Books) != 2 || done.Books[1].State != "unconfirmed" {
		t.Fatalf("an unconfirmed upload was reported as successful: %+v", done)
	}
	if retry := start(req); retry.JobID != job.JobID {
		t.Fatalf("finished job retry: %+v", retry)
	}
	req.RequestID = "test-2"
	job = start(req)
	startedRequest()
	s.SetAllowChanges(false)
	if names := toolNames(t, cs); slices.Contains(names, "send_books") || slices.Contains(names, "get_transfer_status") {
		t.Fatalf("transfer exposed after switching to read only: %v", names)
	}
	s.SetAllowChanges(true)
	if done := wait(job.JobID, "cancelled"); len(done.Books) != 2 || done.Books[0].State != "skipped" {
		t.Fatalf("cancelled job: %+v", done)
	}
}
