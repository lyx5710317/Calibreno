package app

import (
	"path/filepath"
	"testing"
	"time"

	"dalibre/internal/batch"
)

func TestProgressThrottle(t *testing.T) {
	var p progressThrottle
	now := time.Unix(1, 0)
	if !p.due(now, 0, 1000) {
		t.Fatal("missing initial progress")
	}
	for i := 1; i < 999; i++ {
		if p.due(now, i, 1000) {
			t.Fatal("burst leaked through", i)
		}
	}
	now = now.Add(60 * time.Millisecond)
	if !p.due(now, 999, 1000) || !p.due(now, 1000, 1000) || !p.due(now, 1, 3) {
		t.Fatal("lost interval, final or new total")
	}
}

func TestConversionReporterPreservesProgressAndRejectsStaleUI(t *testing.T) {
	s := &conversionSession{running: true}
	var posts []func()
	a := &App{conversion: s, post: func(f func()) { posts = append(posts, f) }}
	task := &activityRun{}
	pages := 0
	reporter := a.conversionReporter(s, task, func(done, total int) {
		pages++
		if done != pages || total != 100 || task.activity.ProgressDone != int64(done) {
			t.Fatalf("page %d of %d, history %d", done, total, task.activity.ProgressDone)
		}
	})
	for i := 1; i <= 100; i++ {
		reporter.onPage(i, 100)
	}
	if pages != 100 || len(posts) < 2 {
		t.Fatalf("pages %d, UI updates %d", pages, len(posts))
	}
	posts[0]()
	if a.busyDone != 1 || a.busyTotal != 100 {
		t.Fatal("missing first page")
	}
	s.workGen++
	posts[len(posts)-1]()
	if a.busyDone != 1 {
		t.Fatal("late progress overwrote next conversion")
	}
}

func TestImportProgressCountsFailuresAndOnlyCurrentRetry(t *testing.T) {
	a := newTestApp(t)
	dir := t.TempDir()
	b := batch.New(a.batchKey, "progress")
	b.Items = []batch.Item{
		batch.NewItem(filepath.Join(dir, "missing.epub"), batch.Waiting),
		batch.NewItem(filepath.Join(dir, "missing.txt"), batch.Waiting),
		batch.NewItem(filepath.Join(dir, "old.pdf"), batch.Skipped),
	}
	if err := a.batchStore.Save(b); err != nil {
		t.Fatal(err)
	}
	if err := a.runImport(b, a.lib, nil, nil, ""); err != nil {
		t.Fatal(err)
	}
	if a.busyDone != 2 || a.busyTotal != 2 || b.Items[1].State != batch.Failed {
		t.Fatalf("failed files counted as %d/%d", a.busyDone, a.busyTotal)
	}
	if err := a.runImport(b, a.lib, nil, nil, b.Items[1].ID); err != nil {
		t.Fatal(err)
	}
	if a.busyDone != 1 || a.busyTotal != 1 {
		t.Fatalf("retry counted as %d/%d", a.busyDone, a.busyTotal)
	}
}
