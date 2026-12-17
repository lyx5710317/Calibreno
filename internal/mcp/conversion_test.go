package mcp

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"dalibre/internal/bookconvert"
)

type conversionTestHost struct {
	testHost
	convert func(context.Context, ConversionRequest, func(int, int)) (bookconvert.Result, error)
}

func (*conversionTestHost) ConversionOptions(context.Context) (ConversionOptions, error) {
	return ConversionOptions{Available: true, Routes: map[string][]string{"PDF": {"EPUB"}}}, nil
}

func (h *conversionTestHost) ConvertBook(ctx context.Context, in ConversionRequest, progress func(int, int)) (bookconvert.Result, error) {
	return h.convert(ctx, in, progress)
}

func TestLibraryContextAndGuard(t *testing.T) {
	lib := testLibrary(t)
	s := New(&testHost{lib: lib}, "test", true)
	cs := connect(t, s)
	var info libraryContext
	if msg := call(t, cs, "get_library_context", noIn{}, &info); msg != "" ||
		info.Version != "test" || !info.LibraryOpen || info.LibraryID == "" ||
		info.LibraryID != lib.UUID() || info.LibraryName != filepath.Base(lib.Root) || !info.AllowsChanges {
		t.Fatalf("context = %+v; %s", info, msg)
	}
	books, err := lib.Books()
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"library_id": "different", "ids": []int64{books[0].ID}, "patch": map[string]any{"title": "Edited"}}
	if msg := call(t, cs, "update_books", args, nil); !strings.Contains(msg, "open library changed") {
		t.Fatalf("update on a different library: %s", msg)
	}
	if b, err := lib.Book(books[0].ID); err != nil || b.Title != books[0].Title {
		t.Fatalf("guard did not preserve book: %+v, %v", b, err)
	}
	args["library_id"] = info.LibraryID
	var out updateOut
	if msg := call(t, cs, "update_books", args, &out); msg != "" || len(out.Updated) != 1 || out.Updated[0].Title != "Edited" {
		t.Fatalf("guarded update: %+v; %s", out, msg)
	}
}

func TestNativeConversionJobs(t *testing.T) {
	h := &conversionTestHost{testHost: testHost{lib: testLibrary(t)}}
	started := make(chan ConversionRequest, 1)
	finish := make(chan struct{})
	h.convert = func(ctx context.Context, req ConversionRequest, progress func(int, int)) (bookconvert.Result, error) {
		progress(1, 4)
		started <- req
		select {
		case <-finish:
			return bookconvert.Result{Total: 4, Saved: []int{2}}, nil
		case <-ctx.Done():
			return bookconvert.Result{}, ctx.Err()
		}
	}
	s := New(h, "test", true)
	t.Cleanup(func() { s.SetAllowChanges(false) })
	cs := connect(t, s)
	var info libraryContext
	if msg := call(t, cs, "get_library_context", noIn{}, &info); msg != "" || !info.Conversion.Available ||
		!slices.Equal(info.Conversion.Routes["PDF"], []string{"EPUB"}) {
		t.Fatalf("context = %+v; %s", info, msg)
	}
	req := ConversionRequest{LibraryID: "different", BookID: 1, From: "pdf", To: "epub", Pages: []int{2}}
	if msg := call(t, cs, "convert_book", req, nil); !strings.Contains(msg, "open library changed") {
		t.Fatalf("conversion on a different library: %s", msg)
	}
	req.LibraryID = info.LibraryID
	read := func(id conversionJobID) conversionStatus {
		t.Helper()
		var status conversionStatus
		if msg := call(t, cs, "get_conversion_job", id, &status); msg != "" {
			t.Fatal(msg)
		}
		return status
	}
	wait := func(id conversionJobID, state string) conversionStatus {
		t.Helper()
		until := time.Now().Add(3 * time.Second)
		for {
			status := read(id)
			if status.State == state {
				return status
			}
			if time.Now().After(until) {
				t.Fatalf("job = %+v; want %s", status, state)
			}
			time.Sleep(time.Millisecond)
		}
	}
	start := func() conversionJobID {
		t.Helper()
		var queued conversionStatus
		if msg := call(t, cs, "convert_book", req, &queued); msg != "" || queued.JobID == "" || queued.State != "queued" {
			t.Fatalf("start = %+v; %s", queued, msg)
		}
		select {
		case startedReq := <-started:
			if startedReq.LibraryID != req.LibraryID || startedReq.From != "PDF" || startedReq.To != "EPUB" ||
				!slices.Equal(startedReq.Pages, req.Pages) {
				t.Fatalf("converter got %+v", startedReq)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("conversion did not start")
		}
		return conversionJobID{JobID: queued.JobID}
	}

	preview := start()
	if status := read(preview); status.State != "running" || !status.Preview || status.Done != 1 || status.Total != 4 {
		t.Fatalf("preview progress: %+v", status)
	}
	if msg := call(t, cs, "convert_book", req, nil); !strings.Contains(msg, "already running") {
		t.Fatalf("concurrent conversion: %s", msg)
	}
	finish <- struct{}{}
	if status := wait(preview, "succeeded"); status.Result == nil || !slices.Equal(status.Result.Saved, []int{2}) {
		t.Fatalf("preview result: %+v", status)
	}

	req.Pages = nil
	job := start()
	var cancelling conversionStatus
	if msg := call(t, cs, "cancel_conversion_job", job, &cancelling); msg != "" || cancelling.State != "cancelling" {
		t.Fatalf("cancel = %+v; %s", cancelling, msg)
	}
	wait(job, "cancelled")

	active := start()
	s.SetAllowChanges(false)
	if got := toolNames(t, cs); slices.Contains(got, "convert_book") || slices.Contains(got, "get_conversion_job") {
		t.Fatalf("conversion tools remain exposed: %v", got)
	}
	s.SetAllowChanges(true)
	wait(active, "cancelled")
}
