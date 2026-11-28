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
	for _, label := range []string{"A Book for Testing", "Part I", "First chapter", "Aa", "37%"} {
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

func TestReaderLayoutPanelShowsAvailableChoices(t *testing.T) {
	r := &bookReader{
		a:        New(""),
		book:     &calibre.Book{Title: "A Book for Testing"},
		format:   "EPUB",
		commands: make(chan string, 4),
		state: readerViewState{
			Status:            readerReady,
			FontSize:          120,
			PageMode:          "double",
			CanSetWritingMode: true,
			WritingMode:       "original",
		},
	}
	tt := ui.NewTester(r.view, 660, 460)
	tt.Frame()
	if err := tt.Click(locales.ReaderLayout()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, label := range []string{
		"120%", locales.ReaderDoubleColumn(), locales.ReaderScrollMode(),
		locales.ReaderOriginalWritingMode(), locales.ReaderVerticalWritingMode(), locales.ReaderSingleColumnFallback(),
	} {
		if !tt.HasText(label) {
			t.Errorf("missing %q in layout panel; texts %q", label, tt.Texts())
		}
	}
	for _, choice := range []struct{ label, command string }{
		{locales.ReaderScrollMode(), `globalThis.calibrenoReader?.setPageMode("scroll")`},
		{locales.ReaderVerticalWritingMode(), `globalThis.calibrenoReader?.setWritingMode("vertical")`},
	} {
		if err := tt.Click(choice.label); err != nil {
			t.Fatal(err)
		}
		select {
		case command := <-r.commands:
			if command != choice.command {
				t.Errorf("selected %q, got %q instead of %q", choice.label, command, choice.command)
			}
		default:
			t.Fatalf("selected %q without issuing a reader command", choice.label)
		}
	}
	r.state.DoubleSpread = true
	r.state.CanSetWritingMode = false
	tt.Frame()
	if tt.HasText(locales.ReaderSingleColumnFallback()) || tt.HasText(locales.ReaderVerticalWritingMode()) {
		t.Fatalf("displayed unavailable layout options; texts %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if r.showLayout || tt.HasText(locales.ReaderDoubleColumn()) {
		t.Fatal("Escape did not dismiss the reading layout panel")
	}
	r.state.FixedLayout = true
	tt.Frame()
	if tt.HasText("Aa") {
		t.Fatal("fixed-layout EPUB offered reflow controls")
	}
	if err := tt.Click(locales.ReaderNextPage()); err != nil {
		t.Fatalf("fixed-layout EPUB missing page control: %v", err)
	}
}
