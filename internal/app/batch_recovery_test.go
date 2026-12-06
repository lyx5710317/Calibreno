package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/batch"
	"dalibre/internal/calibre"
)

func TestBatchRecoveryDialogRestoresFormat(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })

	a := newTestApp(t)
	book := a.books[0]
	details, err := a.lib.Details(book)
	if err != nil || len(details.Files) != 1 {
		t.Fatalf("test format: %v, %v", details, err)
	}
	original := details.Files[0].Path
	before, _, err := calibre.FileFingerprint(original)
	if err != nil {
		t.Fatal(err)
	}
	incoming := filepath.Join(t.TempDir(), "replacement.epub")
	if err := os.WriteFile(incoming, []byte("replacement bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := batch.New(a.batchKey, "Test import")
	b.Items = []batch.Item{batch.NewItem(incoming, batch.Review)}
	item := &b.Items[0]
	item.Digest, item.Size, err = a.batchStore.Stage(b, item, incoming)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.batchStore.Apply(b, item, a.lib, batch.Replace, book, before); err != nil {
		t.Fatal(err)
	}
	a.batch.active, a.page, a.batch.mode = b, pageBatch, batchResult
	view := ui.NewTester(a.View, 1440, 900)
	view.SetLocale("zh-Hans")
	view.Frame()
	clickBatch(t, view, locales.BatchRecoveryTitle())
	if !view.HasText(locales.BatchRecoveryReady()) || selectedRecoveryCount(&a.batchRecovery) != 1 {
		t.Fatalf("restoration preview missing selected item: %v", view.Texts())
	}
	clickBatch(t, view, locales.BatchRecoveryApply())
	actual, _, err := calibre.FileFingerprint(original)
	if err != nil || actual != before {
		t.Fatalf("original bytes not restored: %s, %v", actual, err)
	}
	if !view.HasText(locales.BatchRecoveryRestored()) {
		t.Fatalf("result did not acknowledge restoration: %v", view.Texts())
	}
	attempts, err := a.batchStore.ListRecoveryAttempts(a.lib, b.ID)
	if err != nil || len(attempts) != 1 || attempts[0].Finished.IsZero() || attempts[0].Targets[0].Restored != 1 {
		t.Fatalf("missing durable recovery result: %+v, %v", attempts, err)
	}
	clickBatch(t, view, locales.BatchRecoveryHistory())
	if !view.HasText(locales.BatchRecoverySummary("1", "0", "0")) {
		t.Fatalf("saved recovery result not shown: %v", view.Texts())
	}
}
