package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/calibre"
)

func TestLibraryHealthReusesExactGroups(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	a := newTestApp(t)
	for _, name := range []string{"first", "second"} {
		if _, err := a.lib.AddBook(calibre.NewBook{
			File:     writeTemp(t, name+".txt", "same contents"),
			Metadata: calibre.Metadata{Title: name},
		}); err != nil {
			t.Fatal(err)
		}
	}
	a.reload(nil)
	a.healthOpen = true
	a.runLibraryHealthScan()
	h := a.health.report
	if h == nil || len(h.Duplicates) == 0 {
		t.Fatal("expected exact matches", a.health.err)
	}
	h.PossibleDuplicates = append(h.PossibleDuplicates, calibre.LibraryPossibleDuplicateGroup{BookIDs: []int64{1, 2}})
	h.Issues = append(h.Issues,
		calibre.LibraryHealthIssue{Kind: calibre.LibraryHealthMissing, BookID: 13, Format: "TXT"},
		calibre.LibraryHealthIssue{Kind: calibre.LibraryHealthMissing, Path: "cover.jpg"})
	a.health.version--
	a.reviewHealthCopies()
	if !a.healthOpen || a.act.results != nil {
		t.Fatal("stale report opened for removal")
	}
	a.health.version++
	tt := ui.NewTester(a.View, 1440, 900)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	shot(t, tt, "health-duplicates")
	run := a.run
	a.run = func(func()) { t.Fatal("launched a second scan") }
	clickBatch(t, tt, locales.HealthReviewCopies())
	a.run = run
	if a.healthOpen || a.act.results == nil || a.act.results.duplicates == nil {
		t.Fatal("no duplicate review")
	}
	report := a.act.results.duplicates.report
	if len(report.Groups) != len(h.Duplicates) || report.Groups[0].Digest != h.Duplicates[0].Digest || len(report.Unreadable) != 1 || report.Unreadable[0] != "#13" {
		t.Fatal("lost digest, counted cover or included a suggested match", report)
	}
}

func TestLibraryHealthScanDropsResultsForPreviousLibrary(t *testing.T) {
	a := newTestApp(t)
	generation := a.loadGen
	var callbacks []func()
	a.post = func(fn func()) { callbacks = append(callbacks, fn) }
	a.runLibraryHealthScan()
	if a.health.scan == nil || len(callbacks) == 0 {
		t.Fatal("expected scheduled health scan result")
	}
	a.resetLibraryHealth()
	a.loadGen = generation + 1
	for _, callback := range callbacks {
		callback()
	}
	if a.health.scan != nil || a.health.report != nil || a.health.err != nil {
		t.Fatalf("previous library left a report behind: %+v", a.health)
	}
}

func TestLibraryHealthScanReportsUnavailableRoot(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "unmounted")
	report, err := scanLibraryHealth(t.Context(), missing, nil)
	if !errors.Is(err, os.ErrNotExist) || report.BooksScanned != 0 || len(report.Issues) != 0 {
		t.Fatalf("unavailable library returned a health report: %+v, %v", report, err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := scanLibraryHealth(cancelled, missing, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled scan attempted to open the library: %v", err)
	}
}

func TestLibraryHealthDialogScansFiltersAndLocatesBook(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	a := newTestApp(t)
	id := bookID(t, a, "The Three-Body Problem")
	book, err := a.lib.Book(id)
	if err != nil {
		t.Fatal(err)
	}
	details, err := a.lib.Details(book)
	if err != nil || len(details.Files) != 1 {
		t.Fatalf("sample book format = %+v, %v", details, err)
	}
	if err := os.Remove(details.Files[0].Path); err != nil {
		t.Fatal(err)
	}

	view := ui.NewTester(a.View, 1440, 900)
	view.SetLocale("zh-Hans")
	view.Frame()
	clickBatch(t, view, locales.LibraryHealthTitle())
	if !a.healthOpen || !view.HasText(locales.LibraryHealthIntro()) {
		t.Fatalf("navigation did not open the health dialog: %v", view.Texts())
	}
	clickBatch(t, view, locales.LibraryHealthStart())
	missing := locales.LibraryHealthMissing() + " · EPUB"
	if a.health.report == nil || !view.HasText(missing) {
		t.Fatalf("the health scan did not show the missing EPUB: %v", view.Texts())
	}
	filter := func(current, next string) {
		t.Helper()
		control, found := view.AccessByRole(ui.RoleMenuButton, current)
		if !found {
			t.Fatalf("missing report filter %q: %v", current, view.Texts())
		}
		bounds := control.Bounds
		view.ClickAt(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
		clickBatch(t, view, next)
	}
	filter(locales.LibraryHealthAll(), locales.LibraryHealthMetadata())
	if view.HasText(missing) || !view.HasText(locales.LibraryHealthMissingCover()) {
		t.Fatalf("metadata filter did not separate missing ebooks and covers: %v", view.Texts())
	}
	filter(locales.LibraryHealthMetadata(), locales.LibraryHealthFiles())
	if !view.HasText(missing) || view.HasText(locales.LibraryHealthMissingCover()) {
		t.Fatalf("file filter did not separate missing ebooks and covers: %v", view.Texts())
	}
	clickBatch(t, view, locales.LibraryHealthLocate())
	if a.healthOpen || a.page != pageLibrary || a.curID != id {
		t.Fatalf("locate did not select the affected book: dialog %t, page %v, book %d", a.healthOpen, a.page, a.curID)
	}
}
