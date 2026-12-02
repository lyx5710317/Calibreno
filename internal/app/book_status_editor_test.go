package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/calibre"
)

func TestBookStatusEditorSavesAndCancels(t *testing.T) {
	a := newTestApp(t)
	book := a.books[0]
	view := ui.NewTester(a.View, 1440, 900)
	pick := func(display, option string) {
		t.Helper()
		view.Frame()
		label := locales.GetBooksLabelValue(locales.CommonBookStatus(), display)
		button, ok := view.AccessByRole(ui.RoleMenuButton, label)
		if !ok {
			t.Fatalf("missing book status picker %q", label)
		}
		r := button.Bounds
		view.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		choice, ok := view.AccessByRole(ui.RoleMenuItemRadio, option)
		if !ok {
			t.Fatalf("missing status %q", option)
		}
		r = choice.Bounds
		view.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	}
	a.openEditor(book)
	pick("—", locales.BookStatusReading())
	if a.edit.status != calibre.BookStatusReading || a.byID[book.ID].Status != "" {
		t.Fatal("status picker did not change just the editor draft")
	}
	if err := view.Click(locales.CommonCancel()); err != nil {
		t.Fatal(err)
	}
	if a.editOpen || a.byID[book.ID].Status != "" {
		t.Fatal("cancel saved the status draft")
	}
	a.openEditor(book)
	longest := locales.BookStatusWantToRead()
	pick("—", longest)
	a.edit.publisher = "Updated Publisher"
	a.edit.types.selected = []string{"fiction"}
	if err := view.Click(locales.CommonSave()); err != nil {
		t.Fatal(err)
	}
	saved, err := a.lib.Book(book.ID)
	if err != nil {
		t.Fatal(err)
	}
	if a.editOpen || saved.Status != calibre.BookStatusWantToRead || saved.Publisher != "Updated Publisher" || !slices.Equal(saved.BookTypeIDs, []string{"fiction"}) {
		t.Fatalf("editor did not save the status and metadata together: %+v", saved)
	}
	a.openEditor(saved)
	view.SetSize(900, 820)
	view.Frame()
	label := locales.GetBooksLabelValue(locales.CommonBookStatus(), longest)
	if button, ok := view.AccessByRole(ui.RoleMenuButton, label); !ok || button.Bounds.W < 120 {
		t.Fatalf("the saved status does not fit in the narrow editor: %+v", button.Bounds)
	}
}

func TestBookStatusEditorWaitsForLatestStatusWrite(t *testing.T) {
	a := newTestApp(t)
	book := a.books[0]
	var work []func()
	a.run = func(fn func()) { work = append(work, fn) }
	a.setBookStatus(book, calibre.BookStatusReading)
	a.setBookStatus(book, calibre.BookStatusRead)
	a.openEditor(book)
	if a.editOpen || len(work) != 1 {
		t.Fatal("editor opened while the first status write was pending")
	}
	work[0]()
	if a.editOpen || len(work) != 2 {
		t.Fatal("editor opened while the latest status write was pending")
	}
	work[1]()
	if !a.editOpen || a.edit.status != calibre.BookStatusRead || a.byID[book.ID].Status != "" || len(work) != 3 {
		t.Fatal("editor did not use the persisted status before the list refreshed")
	}
	work[2]()
	if a.byID[book.ID].Status != calibre.BookStatusRead {
		t.Fatal("list did not adopt the persisted status")
	}
}
