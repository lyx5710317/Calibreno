package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/batch"
	"dalibre/internal/taskhistory"
)

func TestTaskHistoryShowsMixedResultsAfterReopen(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })

	a := newTestApp(t)
	if len(a.books) < 3 {
		t.Fatal("need three books")
	}
	dir := t.TempDir()
	s := taskhistory.New(dir)
	items := transferHistoryItems(a.books[:3])
	id, err := s.Start(taskhistory.Job{
		Library: batch.LibraryKey(a.lib), Kind: "boox", TargetID: "test", Target: "BOOX",
		Origin: "mcp", Items: items,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, update := range []struct {
		index int
		state taskhistory.State
		cause string
	}{
		{0, taskhistory.Sending, ""},
		{0, taskhistory.Confirmed, ""},
		{1, taskhistory.Sending, ""},
		{2, taskhistory.Failed, "no_format"},
	} {
		if err := s.Update(id, update.index, taskhistory.Result{State: update.state, Format: "EPUB", Detail: update.cause}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	a.taskHistory = taskhistory.New(dir)
	t.Cleanup(a.ShutdownTaskHistory)

	view := ui.NewTester(a.View, 1440, 900)
	view.SetLocale("zh-Hans")
	view.Frame()
	clickBatch(t, view, locales.TaskHistoryTitle())
	for _, phrase := range []string{locales.TaskHistoryConfirmed(), locales.TaskHistoryReview(), locales.TaskHistoryFailed(), locales.TaskHistoryNoFormat()} {
		if !slices.ContainsFunc(view.Texts(), func(text string) bool { return strings.Contains(text, phrase) }) {
			t.Fatalf("missing %q in %v", phrase, view.Texts())
		}
	}
	if _, available := view.Find(locales.TaskHistoryRetry()); available {
		t.Fatal("unknown result or unsupported format offered an unsafe retry")
	}
	filter, found := view.AccessByRole(ui.RoleMenuButton, locales.TaskHistoryAllStates())
	if !found {
		t.Fatalf("status filter is missing: %v", view.Texts())
	}
	bounds := filter.Bounds
	view.ClickAt(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
	clickBatch(t, view, locales.TaskHistoryReview())
	if slices.ContainsFunc(view.Texts(), func(text string) bool { return strings.Contains(text, locales.TaskHistoryNoFormat()) }) {
		t.Fatalf("pending filter includes a failed book: %v", view.Texts())
	}
}

func TestTaskHistoryDefersRefreshUntilLibraryHasOpened(t *testing.T) {
	a := newTestApp(t)
	t.Cleanup(a.ShutdownTaskHistory)

	a.loading = true
	a.refreshTaskHistory()
	if a.taskHistoryView.loading || a.taskHistoryView.refresh {
		t.Fatal("task history reserved a refresh against the library being replaced")
	}

	a.loading = false
	a.refreshTaskHistory()
	if a.taskHistoryView.loading || a.taskHistoryView.err != nil {
		t.Fatalf("task history could not finish loading after opening: %+v", a.taskHistoryView)
	}
}
