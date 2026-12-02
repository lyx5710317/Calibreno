package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/catalog"
)

func TestListRatingStars(t *testing.T) {
	a := newTestApp(t)
	a.settings.ListView = true
	a.settings.HideDetail = true
	a.query.Sort, a.query.Descending = catalog.SortTitle, false
	tt := ui.NewTester(a.View, 1440, 900)
	tt.Frame()
	book, other := a.visible()[0], a.visible()[1]
	if err := a.lib.SetRating(book, 5); err != nil {
		t.Fatal(err)
	}
	a.reload(nil)
	tt.Frame()
	if err := tt.Click(other.Title); err != nil {
		t.Fatal(err)
	}
	button, ok := tt.AccessByRole(ui.RoleButton, locales.WidgetsStars(5))
	if !ok {
		t.Fatal("rating stars are missing from the list")
	}
	star := button.Bounds
	x, y := star.X+star.W/2, star.Y+star.H/2
	before := tt.Image().RGBAAt(int(x), int(y))
	tt.Move(x, y)
	if tt.Image().RGBAAt(int(x), int(y)) == before {
		t.Fatal("hovering the fifth star did not preview the rating")
	}
	if got := a.byID[book.ID].Rating; got != 5 {
		t.Fatalf("hover changed the stored rating to %d", got)
	}
	tt.ClickAt(x, y)
	if got := a.byID[book.ID].Rating; got != 10 {
		t.Fatalf("clicking the fifth star saved %d, want 10", got)
	}
	tt.ClickAt(x, y)
	if got := a.byID[book.ID].Rating; got != 0 {
		t.Fatalf("clicking the selected star saved %d, want 0", got)
	}
	if a.curID != other.ID || !a.chosen.Has(other.ID) || a.chosen.Has(book.ID) {
		t.Fatal("clicking a star changed the selected row")
	}
	if err := tt.Click(locales.CommonRating()); err != nil {
		t.Fatal(err)
	}
	if a.query.Sort != catalog.SortRating {
		t.Fatal("the rating column header did not sort the list")
	}
}

func TestEditorUsesJustSavedListRating(t *testing.T) {
	a := newTestApp(t)
	book := a.books[0]
	var work []func()
	a.run = func(fn func()) { work = append(work, fn) }
	a.rateBook(book, 2)
	a.openEditor(book)
	if a.editOpen || len(work) != 1 {
		t.Fatal("the editor did not wait for the rating write")
	}
	work[0]()
	if !a.editOpen || a.edit.rating != 1 || a.edit.original.Rating != 2 || len(work) != 2 {
		t.Fatal("the editor opened without the saved rating while the library was refreshing")
	}
	work[1]()
	a.run = func(fn func()) { fn() }
	a.edit.publisher = "Updated Publisher"
	a.saveEditor(0)
	if saved := a.byID[book.ID]; saved.Rating != 2 || saved.Publisher != "Updated Publisher" {
		t.Fatalf("saved rating = %d, publisher = %q", saved.Rating, saved.Publisher)
	}
}

func TestDelayedEditorRequestKeepsCurrentDraft(t *testing.T) {
	a := newTestApp(t)
	first, second := a.books[0], a.books[1]
	var work []func()
	a.run = func(fn func()) { work = append(work, fn) }
	a.rateBook(first, 2)
	a.openEditor(first)
	a.openEditor(second)
	a.edit.title = "Unsaved title"
	work[0]()
	if !a.editOpen || a.edit.id != second.ID || a.edit.title != "Unsaved title" {
		t.Fatal("a delayed editor request replaced the active draft")
	}
}
