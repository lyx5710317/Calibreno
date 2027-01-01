package app

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/batch"
	"dalibre/internal/calibre"
)

func TestHealthCoverRepairWithBackup(t *testing.T) {
	for _, scenario := range []string{"missing", "broken", "empty"} {
		t.Run(scenario, func(t *testing.T) {
			a := newTestApp(t)
			a.batchStore.Close()
			a.batchStore = batch.NewStore(t.TempDir())
			id := a.books[0].ID
			data := testCoverJPEG(t, 70, 100)
			if err := a.lib.SetCover(id, data); err != nil {
				t.Fatal(err)
			}
			a.reload(nil)
			b := a.byID[id]
			path := a.lib.CoverPath(b)
			original := []byte("broken jpg")
			var err error
			if scenario == "missing" {
				err = os.Remove(path)
			} else {
				if scenario == "empty" {
					original = []byte{}
				}
				err = os.WriteFile(path, original, 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			a.healthOpen = true
			a.runLibraryHealthScan()
			var issue calibre.LibraryHealthIssue
			for _, f := range a.health.report.Issues {
				if f.BookID == b.ID && f.Format == "" {
					issue = f
					break
				}
			}
			if healthRepairTitle(issue) != locales.HealthReplaceCover() {
				t.Fatal(issue)
			}
			p := &healthRepairPlan{book: b, issue: issue, version: a.version, confirm: true}
			if err := p.prepare(writeTemp(t, "cover.jpg", string(data))); err != nil {
				t.Fatal(err)
			}
			a.health.repair = p
			tt := ui.NewTester(a.View, 1150, 780)
			tt.Frame()
			clickBatch(t, tt, locales.HealthReplaceCover())
			if a.busy != "" || a.health.repair != nil || !a.byID[id].HasCover {
				t.Fatal(a.busy, a.toasts)
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, data) {
				t.Fatal("failed to repair", err, a.toasts)
			}
			list, err := a.batchStore.List(a.batchKey)
			if err != nil || len(list) != 1 || list[0].Enriched != 1 {
				t.Fatal(list, err, a.toasts)
			}
			entries, err := a.batchStore.ListRecovery(a.lib, list[0].ID)
			if err != nil || len(entries) != 1 {
				t.Fatal(err)
			}
			if _, err = restoreBatchCoverRecovery(a.batchStore, a.lib, entries[0], []string{"cover"}); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if scenario == "missing" {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
			} else if err != nil || !bytes.Equal(got, original) {
				t.Fatal("original not restored", err)
			}
		})
	}
}

func TestHealthRelinkReviewAndCancel(t *testing.T) {
	a := newTestApp(t)
	b := a.books[0]
	d, err := a.lib.Details(b)
	if err != nil {
		t.Fatal(err)
	}
	path := d.Files[0].Path
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	a.healthOpen = true
	a.runLibraryHealthScan()
	var issue calibre.LibraryHealthIssue
	for _, f := range a.health.report.Issues {
		if f.Kind == calibre.LibraryHealthMissing {
			issue = f
			break
		}
	}
	p := &healthRepairPlan{issue: issue, book: b, version: a.version, confirm: true}
	sample := filepath.Join("..", "..", "marketplace", "test", "books", "a.epub")
	expected, err := os.ReadFile(sample)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.prepare(sample); err != nil {
		t.Fatal(err)
	}
	a.health.repair = p
	tt := ui.NewTester(a.View, 1080, 780)
	tt.Frame()
	if !tt.HasText(locales.HealthRelink()) {
		t.Fatal("missing relink action")
	}
	clickBatch(t, tt, locales.CommonCancel())
	if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) || a.health.repair != nil {
		t.Fatal(err)
	}
	p.confirm = true
	a.health.repair = p
	tt.Frame()
	clickBatch(t, tt, locales.HealthRelink())
	if body, err := os.ReadFile(path); err != nil || !bytes.Equal(body, expected) {
		t.Fatal(err, a.toasts)
	}
}

func TestDuplicateSourcePicker(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	a := newTestApp(t)
	keep, first, second := a.books[0], a.books[1], a.books[2]
	for _, book := range []*calibre.Book{first, second} {
		if err := a.lib.AddFormat(book.ID, writeTemp(t, "sample.pdf", book.Title)); err != nil {
			t.Fatal(err)
		}
	}
	a.reload(nil)
	a.runLibraryDuplicateScan()
	a.curID = keep.ID
	a.reviewGroup(a.act.results, 1)
	tt := ui.NewTester(a.View, 1120, 850)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	shot(t, tt, "duplicate-source")
	clickBatch(t, tt, locales.BinChooseSource())
	clickBatch(t, tt, fmt.Sprintf("#%d · %s", second.ID, second.Title))
	if a.reviewCopies.sources["PDF"] != second.ID {
		t.Fatal(a.reviewCopies.sources)
	}
	clickBatch(t, tt, locales.BinCombine())
	tt.Frame()
	clickBatch(t, tt, locales.BinCombine())
	d, err := a.lib.Details(a.byID[keep.ID])
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range d.Files {
		if file.Format == "PDF" {
			got, err := os.ReadFile(file.Path)
			if err != nil || string(got) != second.Title {
				t.Fatal(err, string(got))
			}
			return
		}
	}
	t.Fatal("missing selected PDF")
}

func TestOrganizePauseResume(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	a := newTestApp(t)
	a.batchStore.Close()
	a.batchStore = batch.NewStore(t.TempDir())
	first, second := a.books[0].ID, a.books[1].ID
	a.organizeBooks([]int64{first, second})
	a.batch.mode = batchCommon
	a.batch.publisher = "Publisher"
	a.previewBatchCommon()
	// Hold the first scheduled write until pause has been requested.
	run, post := a.run, a.post
	var job func()
	a.run = func(fn func()) { job = fn }
	a.applyBatchMetadata()
	a.run = run
	p := a.batch.progress
	if p == nil || job == nil || a.busyTotal != 2 {
		t.Fatal("missing batch progress")
	}
	defer p.cancel()
	tt := ui.NewTester(a.View, 1080, 760)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	clickBatch(t, tt, locales.OrganizePause())
	if !p.requesting {
		t.Fatal("pause not requested")
	}
	updates := make(chan func(), 32)
	a.post = func(fn func()) { updates <- fn }
	go job()
	select {
	case fn := <-updates:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("pause timeout")
	}
	if !p.paused || a.busyDone != 0 {
		t.Fatal("did not pause before first write")
	}
	tt.Frame()
	shot(t, tt, "batch-paused")
	if b, err := a.lib.Book(first); err != nil || b.Publisher != "" {
		t.Fatal("premature write", err)
	}
	a.openBatches()
	if a.batch.mode != batchPreview {
		t.Fatal("returning to task lost the current preview")
	}
	clickBatch(t, tt, locales.OrganizeResume())
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		t.Fatal("resume timeout")
	}
	a.post = post
	for len(updates) > 0 {
		fn := <-updates
		fn()
	}
	if a.batch.work || a.batch.progress != nil || a.batch.active.Summary().Enriched != 2 || a.byID[second].Publisher != "Publisher" {
		t.Fatal(a.batch.active.Summary())
	}
	entries, err := a.batchStore.ListRecovery(a.lib, a.batch.active.ID)
	if err != nil || len(entries) != 2 {
		t.Fatal("duplicate or missing writes", err, len(entries))
	}
}

func TestShutdownWhileBatchPaused(t *testing.T) {
	a := newTestApp(t)
	p := a.startBatchProgress(5)
	p.toggle()
	updates := make(chan func(), 2)
	a.post = func(fn func()) { updates <- fn }
	saved := false
	go func() {
		defer close(p.done)
		_ = p.checkpoint(a, 3, func() error { saved = true; return nil })
	}()
	select {
	case fn := <-updates:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("missing pause")
	}
	if !saved || !p.paused || a.busyDone != 3 {
		t.Fatal("must persist before pause")
	}
	a.ShutdownBatchRecovery()
	select {
	case <-p.done:
	default:
		t.Fatal("paused worker is stuck")
	}
}

func TestHealthRegisterActualRow(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	a := newTestApp(t)
	b := a.books[0]
	if err := os.WriteFile(a.lib.CoverPath(b), testCoverJPEG(t, 90, 125), 0600); err != nil {
		t.Fatal(err)
	}
	a.healthOpen = true
	a.runLibraryHealthScan()
	tt := ui.NewTester(a.View, 1120, 790)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	shot(t, tt, "health-maintenance")
	clickBatch(t, tt, locales.HealthRegisterCover())
	tt.Frame()
	if a.health.repair == nil || !a.health.repair.confirm || a.byID[b.ID].HasCover {
		t.Fatal("expected review before registration")
	}
	clickBatch(t, tt, locales.HealthRegisterCover())
	if !a.byID[b.ID].HasCover || a.health.repairing || a.health.version != a.version {
		t.Fatal("registration not reflected in health report", a.toasts)
	}
}
