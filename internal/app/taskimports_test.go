package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/batch"
)

func TestTaskHistoryOpensOriginalImportBatch(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })

	a := newTestApp(t)
	t.Cleanup(a.ShutdownTaskHistory)
	target := batch.New(a.batchKey, "Test import")
	target.Items = []batch.Item{
		batch.NewItem(filepath.Join(t.TempDir(), "done.epub"), batch.Added),
		batch.NewItem(filepath.Join(t.TempDir(), "review.epub"), batch.Review),
	}
	if err := a.batchStore.Save(target); err != nil {
		t.Fatal(err)
	}
	recorded := batch.New(a.batchKey, "MCP")
	recorded.RecordOnly = true
	recorded.Items = []batch.Item{batch.NewItem(filepath.Join(t.TempDir(), "unreadable.epub"), batch.Failed)}
	if err := a.batchStore.Save(recorded); err != nil {
		t.Fatal(err)
	}
	other := batch.New("other-library", "Other library import")
	if err := a.batchStore.Save(other); err != nil {
		t.Fatal(err)
	}
	view := ui.NewTester(a.View, 1440, 900)
	view.SetLocale("zh-Hans")
	view.Frame()
	clickBatch(t, view, locales.TaskHistoryTitle())
	clickBatch(t, view, locales.TaskHistoryImports())
	if !view.HasText("Test import") || view.HasText("Other library import") {
		t.Fatalf("unexpected import history: %v", view.Texts())
	}
	clickBatch(t, view, locales.TaskHistoryContinueBatch())
	if a.page != pageBatch || a.batch.active == nil || a.batch.active.ID != target.ID || a.batch.mode != batchOverview {
		t.Fatalf("did not return to original batch: page=%v batch=%+v", a.page, a.batch.active)
	}
	a.selectBatchView(recorded.ID, batchResult)
	view.Frame()
	if a.batch.mode != batchResult || view.HasText(locales.CommonRetry()) || view.HasText(locales.BatchRecoveryTitle()) {
		t.Fatalf("MCP history displays editable batch actions: %v", view.Texts())
	}
	clickBatch(t, view, locales.BatchBack())
	if a.batch.active == nil || a.batch.active.ID != target.ID || a.batch.mode != batchOverview || len(a.batch.history) != 1 {
		t.Fatalf("return from MCP history did not resume the import workspace: %+v", a.batch)
	}
}
