package app

import (
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
)

func TestRecycleBinAndUndoReview(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	a := newTestApp(t)
	tt := ui.NewTester(a.View, 1440, 900)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	clickBatch(t, tt, locales.LibraryDuplicateScan())
	clickBatch(t, tt, locales.BinReview())
	shot(t, tt, "review-group")
	if !tt.HasText(locales.BinLast()) {
		t.Fatal(tt.Texts())
	}
	clickBatch(t, tt, locales.BinCheck())
	shot(t, tt, "review-confirm")
	clickBatch(t, tt, locales.BinMove())
	clickBatch(t, tt, locales.BinTitle())
	if len(a.bin.entries) != len(samples)-1 {
		t.Fatalf("entries %v, texts %q", a.bin.entries, tt.Texts())
	}
	shot(t, tt, "recycle")
	tt.SetDark(true)
	tt.SetScale(1.25)
	tt.Frame()
	shot(t, tt, "recycle-dark")
	clickBatch(t, tt, locales.BinUndo())
	if len(a.bin.entries) != 0 {
		t.Fatal(a.bin.entries)
	}
	for _, b := range a.books {
		if len(b.Formats) != 1 {
			t.Fatal(b)
		}
	}
	clickBatch(t, tt, locales.CommonDone())
	a.removeBooks([]int64{a.books[0].ID})
	tt.Frame()
	clickBatch(t, tt, locales.BinTitle())
	clickBatch(t, tt, locales.BinBook())
	if len(a.books) != len(samples) {
		t.Fatal("book not restored")
	}
	clickBatch(t, tt, locales.CommonDone())
	a.removeFormat(a.books[0].ID, "EPUB")
	tt.Frame()
	clickBatch(t, tt, locales.BinTitle())
	clickBatch(t, tt, locales.BinClear())
	clickBatch(t, tt, locales.CommonCancel())
	if len(a.bin.entries) != 1 {
		t.Fatal("cancel purged the entry")
	}
	clickBatch(t, tt, locales.BinFormat())
	if len(a.bin.entries) != 0 {
		t.Fatal("format not restored")
	}
}
