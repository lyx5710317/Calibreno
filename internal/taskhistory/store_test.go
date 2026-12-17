package taskhistory

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestHistoryRecoversInterruptedItemsWithoutChangingCompletedResults(t *testing.T) {
	root := filepath.Join(t.TempDir(), "task history & settings")
	store := New(root)
	id := start(t, store, Job{
		Library: "library-one", Kind: "weread", TargetID: "account", Target: "WeRead", Origin: "desktop",
		Items: []Item{
			{BookID: 11, BookUUID: "first", Title: "第一本书", SourceFormat: "TXT"},
			{BookID: 12, BookUUID: "second", Title: "第二本书", Format: "EPUB"},
			{BookID: 13, BookUUID: "third", Title: "第三本书"},
			{BookID: 14, BookUUID: "fourth", Title: "第四本书"},
		},
	})
	update(t, store, id, 0, Result{State: Sending, Format: "EPUB", Fingerprint: "sha-first", Size: 20})
	update(t, store, id, 0, Result{State: Confirmed, ProviderID: "receipt-one", Detail: "weread_imported"})
	update(t, store, id, 1, Result{State: Sending, Fingerprint: "sha-second", ProviderID: "receipt-two"})
	update(t, store, id, 3, Result{State: Failed, Detail: "missing_format"})
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store = New(root)
	t.Cleanup(func() { _ = store.Close() })
	history := list(t, store, "library-one")
	if len(history) != 1 || history[0].ID != id || history[0].Origin != "desktop" ||
		history[0].Target != "WeRead" || history[0].CreatedAt.IsZero() {
		t.Fatalf("reopened history = %+v", history)
	}
	items := history[0].Items
	if len(items) != 4 {
		t.Fatalf("items = %+v", items)
	}
	first := items[0]
	if first.Title != "第一本书" || first.State != Confirmed || first.Detail != "weread_imported" ||
		first.SourceFormat != "TXT" || first.Format != "EPUB" || first.Fingerprint != "sha-first" ||
		first.Size != 20 || first.ProviderID != "receipt-one" {
		t.Fatalf("completed transfer lost details: %+v", first)
	}
	if items[1].State != Review || items[1].Detail != "interrupted" ||
		items[2].State != Canceled || items[2].Detail != "interrupted_before_send" ||
		items[3].State != Failed || items[3].Detail != "missing_format" {
		t.Fatalf("interrupted or failed items restored incorrectly: %+v", items)
	}
	update(t, store, id, 1, Result{State: Confirmed, Detail: "manual_confirmation"})
	second := list(t, store, "library-one")[0].Items[1]
	if second.State != Confirmed || second.ProviderID != "receipt-two" || second.Fingerprint != "sha-second" {
		t.Fatalf("reconciliation lost provider evidence: %+v", second)
	}
	if err := store.Update(id, 0, Result{State: Failed}); !errors.Is(err, errState) {
		t.Fatalf("overwriting a confirmed transfer returned %v", err)
	}
}

func TestOverlappingTransferIsAtomicAndScopedToBookAndTarget(t *testing.T) {
	store := New("")
	t.Cleanup(func() { _ = store.Close() })
	job := Job{
		Library: "one", Kind: "boox", TargetID: "target", CreatedAt: time.Unix(100, 0),
		Items: []Item{{BookID: 7, BookUUID: "book-one"}},
	}
	first := start(t, store, job)
	update(t, store, first, 0, Result{State: Sending})
	overlap := job
	overlap.Items = []Item{{BookID: 11, BookUUID: "book-two"}, {BookID: 19, BookUUID: "book-one"}}
	if _, err := store.Start(overlap); !errors.Is(err, ErrInFlight) {
		t.Fatalf("overlapping book with same UUID: %v", err)
	}
	if history := list(t, store, "one"); len(history) != 1 || len(history[0].Items) != 1 {
		t.Fatalf("rejected batch left history entries: %+v", history)
	}

	otherLibrary := job
	otherLibrary.Library = "two"
	start(t, store, otherLibrary)
	otherTarget := job
	otherTarget.TargetID = "second-target"
	start(t, store, otherTarget)
	update(t, store, first, 0, Result{State: Failed, Detail: "missing_file"})
	job.PreviousID = first
	retry := start(t, store, job)
	history := list(t, store, "one")
	if len(history) != 3 || history[0].ID != retry || history[0].PreviousID != first ||
		history[2].ID != first || history[2].Items[0].State != Failed {
		t.Fatalf("retry updated or hid its original attempt: %+v", history)
	}
	if got := list(t, store, "two"); len(got) != 1 || got[0].Library != "two" {
		t.Fatalf("returning records from another library: %+v", got)
	}
}

func TestRetryUsesLatestFailedAttempt(t *testing.T) {
	for _, result := range []State{Confirmed, Review, Failed} {
		t.Run(string(result), func(t *testing.T) {
			store := New("")
			t.Cleanup(func() { _ = store.Close() })
			job := Job{Library: "one", Kind: "boox", TargetID: "reader", Items: []Item{{BookID: 7, BookUUID: "book-one"}}}
			first := start(t, store, job)
			update(t, store, first, 0, Result{State: Failed})
			job.PreviousID = first
			retry := start(t, store, job)
			update(t, store, retry, 0, Result{State: result})
			history := list(t, store, "one")
			if len(history) != 2 || history[0].ID != retry || history[0].Items[0].HasRetry ||
				history[1].ID != first || !history[1].Items[0].HasRetry || history[1].Items[0].State != Failed {
				t.Fatalf("retry lineage incorrect: %+v", history)
			}
			if _, err := store.Start(job); !errors.Is(err, ErrRetryUnavailable) {
				t.Fatalf("retrying the obsolete row returned %v", err)
			}
			job.PreviousID = retry
			if result == Failed {
				start(t, store, job)
			} else if _, err := store.Start(job); !errors.Is(err, ErrRetryUnavailable) {
				t.Fatalf("retrying a result in %s returned %v", result, err)
			}
		})
	}
}

func TestRetryRequiresSameLibraryDestinationAndBook(t *testing.T) {
	store := New("")
	t.Cleanup(func() { _ = store.Close() })
	job := Job{Library: "one", Kind: "boox", TargetID: "reader", Items: []Item{{BookID: 7, BookUUID: "book-one"}}}
	id := start(t, store, job)
	update(t, store, id, 0, Result{State: Failed})
	job.PreviousID = id
	otherLibrary, otherKind, otherTarget, otherBook := job, job, job, job
	otherLibrary.Library = "two"
	otherKind.Kind = "koreader"
	otherTarget.TargetID = "another-reader"
	otherBook.Items = []Item{{BookID: 7, BookUUID: "different-book"}}
	for _, invalid := range []Job{otherLibrary, otherKind, otherTarget, otherBook} {
		if _, err := store.Start(invalid); !errors.Is(err, ErrRetryUnavailable) {
			t.Errorf("cross-scope retry %+v returned %v", invalid, err)
		}
	}
	history := list(t, store, "one")
	if len(history) != 1 || history[0].Items[0].HasRetry {
		t.Fatalf("invalid retry left history entries: %+v", history)
	}
	start(t, store, job)
}

func TestConcurrentStartsAllowOneAttempt(t *testing.T) {
	store := New("")
	t.Cleanup(func() { _ = store.Close() })
	job := Job{Library: "lib", Kind: "koreader", TargetID: "target", Items: []Item{{BookID: 5}}}
	const attempts = 8
	results := make(chan error, attempts)
	var group sync.WaitGroup
	for range attempts {
		group.Go(func() {
			_, err := store.Start(job)
			results <- err
		})
	}
	group.Wait()
	close(results)
	succeeded := 0
	for err := range results {
		switch {
		case err == nil:
			succeeded++
		case !errors.Is(err, ErrInFlight):
			t.Fatalf("unexpected simultaneous start failure: %v", err)
		}
	}
	if succeeded != 1 {
		t.Fatalf("accepted %d attempts, want one", succeeded)
	}
}

func TestListKeepsOlderReviewItems(t *testing.T) {
	store := New("")
	t.Cleanup(func() { _ = store.Close() })
	job := Job{
		Library: "lib", Kind: "boox", TargetID: "target",
		CreatedAt: time.Now().Add(-time.Hour), Items: []Item{{BookID: 5}},
	}
	review := start(t, store, job)
	update(t, store, review, 0, Result{State: Review})
	for range recentJobs + 1 {
		job.CreatedAt = job.CreatedAt.Add(time.Second)
		id := start(t, store, job)
		update(t, store, id, 0, Result{State: Confirmed})
	}
	history := list(t, store, "lib")
	if len(history) != recentJobs+1 || history[len(history)-1].ID != review {
		t.Fatalf("history has %d jobs and needs to include the older unconfirmed item", len(history))
	}
}

func start(t *testing.T, store *Store, job Job) string {
	t.Helper()
	id, err := store.Start(job)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func update(t *testing.T, store *Store, id string, index int, result Result) {
	t.Helper()
	if err := store.Update(id, index, result); err != nil {
		t.Fatal(err)
	}
}

func list(t *testing.T, store *Store, library string) []Job {
	t.Helper()
	jobs, err := store.List(library)
	if err != nil {
		t.Fatal(err)
	}
	return jobs
}
