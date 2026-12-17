package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"dalibre/internal/batch"
	"dalibre/internal/bookconvert"
	"dalibre/internal/calibre"
	"dalibre/internal/plugin"
	"dalibre/internal/settings"
	"dalibre/internal/taskhistory"
)

func setTestActivityStore(t *testing.T, a *App) string {
	t.Helper()
	a.taskHistory.Close()
	root := t.TempDir()
	a.taskHistory = taskhistory.New(root)
	t.Cleanup(func() { a.taskHistory.Close() })
	return root
}

func TestOPDSActivityTracksDesktopAndMCP(t *testing.T) {
	a := newTestApp(t)
	setTestActivityStore(t, a)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/book.txt" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte("a local fixture"))
	}))
	defer server.Close()
	p := newCatalogSource(&settings.Catalog{ID: "test", Name: "Fixture", URL: server.URL + "/feed", LocalNetwork: true}, "", nil)
	a.catalogs = []*plugin.Plugin{p}
	book := plugin.Result{ID: server.URL + "/signed?token=private", Title: "OPDS desktop",
		Formats: []plugin.Format{{Format: "TXT", URL: server.URL + "/book.txt"}}}
	a.downloadBook(p, book, "TXT")
	if len(a.downloads) != 1 || a.downloads[0].err != nil || a.downloads[0].bookID == 0 {
		t.Fatalf("desktop download: %#v", a.downloads)
	}
	book.ID, book.Title = "urn:fixture:mcp", "OPDS MCP"
	var guardCalls int
	if id, err := (mcpHost{a: a}).Download(context.Background(), a.lib, p, book, "TXT", func() error {
		guardCalls++
		return nil
	}); id == 0 || err != nil || guardCalls == 0 {
		t.Fatalf("MCP download: id=%d guards=%d err=%v", id, guardCalls, err)
	}
	jobs, err := a.loadTaskHistory(a.lib, batch.LibraryKey(a.lib))
	if err != nil || len(jobs) != 2 || jobs[0].Origin != "mcp" || jobs[1].Origin != "desktop" {
		t.Fatalf("job history: %#v, %v", jobs, err)
	}
	for _, job := range jobs {
		item := job.Items[0]
		if item.State != taskhistory.Confirmed || item.Activity.Phase != "imported" || item.BookID == 0 ||
			item.BookUUID == "" || item.Fingerprint == "" || len(item.Activity.Key) != 64 {
			t.Fatalf("unverified or sensitive record: %#v %#v", item, item.Activity)
		}
	}
}

func TestOPDSActivityReconcilesOnlyExactImport(t *testing.T) {
	a := newTestApp(t)
	root := setTestActivityStore(t, a)
	file := filepath.Join(t.TempDir(), "source.txt")
	if err := os.WriteFile(file, []byte("expected bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	hash, size, err := calibre.FileFingerprint(file)
	if err != nil {
		t.Fatal(err)
	}
	key := batch.LibraryKey(a.lib)
	rootID, err := opdsLibraryRootID(a.lib)
	if err != nil {
		t.Fatal(err)
	}
	clonePath := t.TempDir()
	database, err := os.ReadFile(filepath.Join(a.lib.Root, "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clonePath, "metadata.db"), database, 0o600); err != nil {
		t.Fatal(err)
	}
	clone, err := calibre.OpenReadOnly(clonePath)
	if err != nil {
		t.Fatal(err)
	}
	defer clone.Close()
	if batch.LibraryKey(clone) != key {
		t.Fatal("fixture did not clone the same Calibre library UUID")
	}
	prepare := func(name string, book bool, fingerprint, libraryRootID string) (jobID string, bookID int64) {
		t.Helper()
		intent := uuid.NewString()
		activity := &taskhistory.Activity{Key: name, LibraryRootID: libraryRootID, Phase: "importing", IntentUUID: intent}
		jobID, err := a.taskHistory.Start(taskhistory.Job{Library: key, Kind: taskhistory.KindOPDS, TargetID: "configured",
			Items: []taskhistory.Item{{Title: "Identical title", Format: "TXT", Activity: activity}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := a.taskHistory.Update(jobID, 0, taskhistory.Result{State: taskhistory.Sending, Fingerprint: fingerprint, Size: size, Activity: activity}); err != nil {
			t.Fatal(err)
		}
		if book {
			bookID, err = a.lib.AddBook(calibre.NewBook{UUID: intent, Metadata: calibre.Metadata{Title: "Identical title"}, File: file})
			if err != nil {
				t.Fatal(err)
			}
		}
		return jobID, bookID
	}
	exactID, bookID := prepare("exact", true, hash, rootID)
	wrongID, _ := prepare("different-content", true, "wrong", rootID)
	absentID, _ := prepare("not-written", false, hash, rootID)
	legacyID, _ := prepare("legacy-without-root", false, hash, "")
	if err := a.taskHistory.Close(); err != nil {
		t.Fatal(err)
	}
	a.taskHistory = taskhistory.New(root)

	clonedJobs, err := a.loadTaskHistory(clone, key)
	if err != nil || len(clonedJobs) != 4 {
		t.Fatalf("reopen a cloned library: %+v, %v", clonedJobs, err)
	}
	for _, job := range clonedJobs {
		if job.Items[0].State != taskhistory.Review {
			t.Fatalf("cloned library changed interrupted task %s to %v", job.ID, job.Items[0].State)
		}
	}

	for range 2 {
		jobs, err := a.loadTaskHistory(a.lib, key)
		if err != nil || len(jobs) != 4 {
			t.Fatalf("jobs %#v %v", jobs, err)
		}
		for _, job := range jobs {
			item := job.Items[0]
			switch job.ID {
			case exactID:
				if item.State != taskhistory.Confirmed || item.Activity.Phase != "imported" || item.BookID != bookID {
					t.Fatalf("exact committed publication: %+v", item)
				}
			case wrongID, legacyID:
				if item.State != taskhistory.Review {
					t.Fatalf("uncertain import was reconciled: %+v", item)
				}
			case absentID:
				if item.State != taskhistory.Failed {
					t.Fatalf("missing transaction should be retryable: %+v", item)
				}
			}
		}
	}
}

func TestConversionActivityVerifiesPublishedCopyAfterRestart(t *testing.T) {
	a := newTestApp(t)
	root := setTestActivityStore(t, a)
	input := filepath.Join(t.TempDir(), "source.txt")
	if err := os.WriteFile(input, []byte("source"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &conversionSession{local: input}
	output := filepath.Join(t.TempDir(), "converted.epub")
	request := bookconvert.Request{Input: input, Output: output}
	task, err := a.beginConversionActivity(s, "TXT", "EPUB", "desktop", request)
	if err != nil {
		t.Fatal(err)
	}
	if err := task.prepareConversion(s, &request, "TXT"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output, []byte("converted bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if request.BeforePublish == nil {
		t.Fatal("publication has no checkpoint")
	}
	if err := request.BeforePublish(output); err != nil {
		t.Fatal(err)
	}
	if err := a.taskHistory.Close(); err != nil {
		t.Fatal(err)
	}
	a.taskHistory = taskhistory.New(root)
	jobs, err := a.loadTaskHistory(nil, taskhistory.LocalScope)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("local history: %#v, %v", jobs, err)
	}
	item := jobs[0].Items[0]
	if item.State != taskhistory.Confirmed || item.Activity.Phase != "exported" ||
		item.Activity.OutputPath != output || item.Activity.InputDigest == "" {
		t.Fatalf("unverified output: %#v, %#v", item, item.Activity)
	}
}

// A file can be edited after the retry dialog's initial verification.
func TestConversionActivityRefusesChangedRetrySource(t *testing.T) {
	a := newTestApp(t)
	setTestActivityStore(t, a)
	source := filepath.Join(t.TempDir(), "source.txt")
	if err := os.WriteFile(source, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &conversionSession{local: source}
	req := bookconvert.Request{Output: filepath.Join(t.TempDir(), "converted.epub")}
	original, err := a.beginConversionActivity(s, "TXT", "EPUB", "desktop", req)
	if err != nil {
		t.Fatal(err)
	}
	if err := original.prepareConversion(s, &req, "TXT"); err != nil {
		t.Fatal(err)
	}
	original.finishConversion(bookconvert.Result{}, os.ErrInvalid, false, false)
	jobs, err := a.taskHistory.List(taskhistory.LocalScope)
	if err != nil || len(jobs) != 1 || jobs[0].Items[0].Activity.InputDigest == "" {
		t.Fatalf("missing retryable original activity: %+v %v", jobs, err)
	}
	old := jobs[0]
	item := old.Items[0]
	s.previousTask, s.retryTarget, s.retryKey = old.ID, old.TargetID, item.Activity.Key
	s.retryInputDigest = item.Activity.InputDigest
	req.BeforePublish = nil
	retry, err := a.beginConversionActivity(s, "TXT", "EPUB", "desktop", req)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("modified"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := retry.prepareConversion(s, &req, "TXT"); !errors.Is(err, calibre.ErrBookChanged) || req.BeforePublish != nil {
		t.Fatalf("changed input reached the conversion engine: %v", err)
	}
}
