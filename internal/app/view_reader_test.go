package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/calibre"
	"dalibre/internal/readingstate"
)

func TestReaderContentsToggleKeepsReadingControls(t *testing.T) {
	r := &bookReader{
		a:            New(""),
		book:         &calibre.Book{Title: "A Book for Testing"},
		format:       "EPUB",
		showContents: true,
		state: readerViewState{
			Status:   readerReady,
			Position: &readingstate.Position{Fraction: 0.37},
			FontSize: 120,
			TOC: []readerChapter{{
				Label:    "Part I",
				Children: []readerChapter{{Label: "First chapter", Href: "one.xhtml"}},
			}},
			ActiveHref: "one.xhtml",
		},
	}
	tt := ui.NewTester(r.view, 660, 460)
	tt.Frame()
	for _, label := range []string{"A Book for Testing", "Part I", "First chapter", "120%", "37%"} {
		if !tt.HasText(label) {
			t.Errorf("missing %q; texts %q", label, tt.Texts())
		}
	}
	if err := tt.Click(locales.ReaderHideContents()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if r.showContents || !r.a.settings.ReaderContentsHidden || tt.HasText("First chapter") || !tt.HasText("37%") {
		t.Fatalf("hiding contents disturbed reading controls; texts %q", tt.Texts())
	}
	if err := tt.Click(locales.ReaderShowContents()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !r.showContents || !tt.HasText("First chapter") {
		t.Fatalf("contents did not reopen; texts %q", tt.Texts())
	}
}
