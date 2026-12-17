package app

import (
	"context"
	"os"
	"testing"

	"dalibre/internal/batch"
	"dalibre/internal/boox"
	"dalibre/internal/taskhistory"
	"dalibre/internal/weread"
)

func TestRecordedBOOXTransferDistinguishesResultsAndPreservesRetries(t *testing.T) {
	a := newTestApp(t)
	root := t.TempDir()
	a.taskHistory = taskhistory.New(root)
	t.Cleanup(func() { _ = a.taskHistory.Close() })
	library := batch.LibraryKey(a.lib)
	a.settings.BOOXAddress = testBOOXAddress
	books := a.books[:3]
	calls := 0
	a.readingTransfers.send = func(_ context.Context, _, _, _, _ string) (boox.Outcome, error) {
		defer func() { calls++ }()
		jobs, err := a.taskHistory.List(library)
		if err != nil || len(jobs) == 0 {
			t.Fatalf("send began before recording the task: %v", err)
		}
		i := min(calls, len(jobs[0].Items)-1)
		if jobs[0].Items[i].State != taskhistory.Sending || jobs[0].Items[i].Fingerprint == "" {
			t.Fatalf("item not durable before sending: %+v", jobs[0].Items[i])
		}
		switch calls {
		case 1:
			return boox.Unconfirmed, nil
		case 2:
			return "", boox.ErrRejected
		default:
			return boox.Sent, nil
		}
	}
	a.sendBooksToBOOX([]int64{books[0].ID, books[1].ID, books[2].ID}, "")
	if calls != 3 {
		t.Fatalf("unexpected transfers = %d", calls)
	}
	if err := a.taskHistory.Close(); err != nil {
		t.Fatal(err)
	}
	a.taskHistory = taskhistory.New(root)
	jobs, err := a.taskHistory.List(library)
	if err != nil || len(jobs) != 1 || len(jobs[0].Items) != 3 {
		t.Fatalf("read history after reopen: %+v, %v", jobs, err)
	}
	job := jobs[0]
	want := []taskhistory.State{taskhistory.Confirmed, taskhistory.Review, taskhistory.Failed}
	for i, item := range job.Items {
		if item.State != want[i] || item.BookUUID != books[i].UUID || item.Format == "" {
			t.Fatalf("item %d = %+v", i, item)
		}
	}
	if a.canRetryTransferTask(job, job.Items[1]) {
		t.Fatal("offered to resend an unconfirmed book")
	}
	other, err := a.taskHistory.List("other-library")
	if err != nil || len(other) != 0 {
		t.Fatalf("records leaked to another library: %+v, %v", other, err)
	}
	a.settings.BOOXAddress = "http://192.168.1.30:8086"
	a.retryTransferTask(job, job.Items[2])
	if calls != 3 {
		t.Fatal("resent to a different target")
	}
	a.settings.BOOXAddress = testBOOXAddress
	_, name, err := libraryFormatPaths(a.lib, books[2], job.Items[2].SourceFormat)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, append(append([]byte(nil), body...), 'x'), 0600); err != nil {
		t.Fatal(err)
	}
	a.retryTransferTask(job, job.Items[2])
	if calls != 3 {
		t.Fatal("resent changed bytes")
	}
	if err := os.WriteFile(name, body, 0600); err != nil {
		t.Fatal(err)
	}
	a.retryTransferTask(job, job.Items[2])
	jobs, err = a.taskHistory.List(library)
	if err != nil || len(jobs) != 2 || jobs[0].PreviousID != job.ID || jobs[1].Items[2].State != taskhistory.Failed || calls != 4 {
		t.Fatalf("retry overwrote the original history: %+v, %v, %d", jobs, err, calls)
	}
}

func TestRecordedWeReadManualConfirmationUpdatesLinkedTask(t *testing.T) {
	a := newTestApp(t)
	a.taskHistory = taskhistory.New("")
	t.Cleanup(func() { _ = a.taskHistory.Close() })
	key := batch.LibraryKey(a.lib)
	a.weRead.client = &weReadSendTestClient{send: func(string) (weread.Status, error) {
		jobs, err := a.taskHistory.List(key)
		records := a.weRead.history.Recent()
		if err != nil || len(jobs) != 1 || len(records) == 0 ||
			jobs[0].Items[0].State != taskhistory.Sending || jobs[0].Items[0].ProviderID != records[0].ID {
			t.Fatalf("both records must be linked before the network send: jobs %+v, provider records %+v, error %v", jobs, records, err)
		}
		return weread.StatusPending, nil
	}}
	a.prepareWeRead(a.byID[bookID(t, a, "Dune")])
	jobs, err := a.taskHistory.List(key)
	if err != nil || len(jobs) != 1 || jobs[0].Items[0].State != taskhistory.Review || jobs[0].Items[0].ProviderID == "" {
		t.Fatalf("pending history = %+v, %v", jobs, err)
	}
	library := a.lib
	a.lib = nil // The global WeRead history can confirm a book from another library.
	a.confirmWeRead(jobs[0].Items[0].ProviderID)
	a.lib = library
	jobs, err = a.taskHistory.List(key)
	if err != nil || len(jobs) != 1 || jobs[0].Items[0].State != taskhistory.Confirmed {
		t.Fatalf("verified history = %+v, %v", jobs, err)
	}
}

func TestTaskHistoryReconcilesOnlyMatchingConfirmedWeReadReceipt(t *testing.T) {
	a := newTestApp(t)
	root := t.TempDir()
	store := taskhistory.New(root)
	defer store.Close()
	key := batch.LibraryKey(a.lib)
	items := transferHistoryItems(a.books[:3])
	id, err := store.Start(taskhistory.Job{Library: key, Kind: "weread", TargetID: "weread", Items: items})
	if err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		receipt, fingerprint string
		status               weread.Status
	}{
		{"digest-confirmed", "digest-confirmed", weread.StatusImported},
		{"digest-pending", "digest-pending", weread.StatusPending},
		{"digest-unrelated", "different-digest", weread.StatusImported},
	} {
		receipt, err := a.weRead.history.Begin(items[i].Title, tc.receipt)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Update(id, i, taskhistory.Result{
			State: taskhistory.Sending, ProviderID: receipt.ID, Fingerprint: tc.fingerprint,
		}); err != nil {
			t.Fatal(err)
		}
		if err := a.weRead.history.Finish(receipt.ID, tc.status); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	a.taskHistory = taskhistory.New(root)
	t.Cleanup(a.ShutdownTaskHistory)

	jobs, err := a.loadTaskHistory(a.lib, key)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("reopened history = %+v, %v", jobs, err)
	}
	got := jobs[0].Items
	if len(got) != 3 || got[0].State != taskhistory.Confirmed ||
		got[1].State != taskhistory.Review || got[2].State != taskhistory.Review {
		t.Fatalf("only the exact confirmed receipt should complete its task: %+v", got)
	}
}
