package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/calibre"
	"dalibre/internal/catalog"
)

func TestListBookStatusPicker(t *testing.T) {
	a := newTestApp(t)
	a.settings.ListView = true
	a.settings.HideDetail = true
	a.query.Sort, a.query.Descending = catalog.SortTitle, false
	view := ui.NewTester(a.View, 1440, 900)
	view.Frame()
	book, other := a.visible()[0], a.visible()[1]
	if err := view.Click(other.Title); err != nil {
		t.Fatal(err)
	}
	statusTitle, ratingTitle := locales.CommonBookStatus(), locales.CommonRating()
	statusHeader, hasStatus := view.AccessByRole(ui.RoleColumnHeader, statusTitle)
	ratingHeader, hasRating := view.AccessByRole(ui.RoleColumnHeader, ratingTitle)
	formatsHeader, hasFormats := view.AccessByRole(ui.RoleColumnHeader, locales.BooksColFormats())
	if !hasStatus || !hasRating || !hasFormats || statusHeader.Bounds.X <= ratingHeader.Bounds.X || statusHeader.Bounds.X >= formatsHeader.Bounds.X {
		t.Fatalf("book status column is missing or out of order: %q", view.Texts())
	}

	assertSelection := func() {
		t.Helper()
		if a.curID != other.ID || !a.chosen.Has(other.ID) || a.chosen.Has(book.ID) {
			t.Fatal("book status interaction changed the selected row")
		}
		if a.query.Sort != catalog.SortTitle || a.query.Descending || a.visible()[0].ID != book.ID {
			t.Fatal("book status interaction changed the list's sort order")
		}
	}
	buttonLabel := func(value string) string { return locales.GetBooksLabelValue(statusTitle, value) }
	options := []struct {
		text   string
		status calibre.BookStatus
	}{
		{locales.BookStatusWantToRead(), calibre.BookStatusWantToRead},
		{locales.BookStatusReading(), calibre.BookStatusReading},
		{locales.BookStatusRead(), calibre.BookStatusRead},
		{locales.BookStatusDropped(), calibre.BookStatusDropped},
		{locales.BookStatusArchived(), calibre.BookStatusArchived},
	}
	labels := make([]string, len(options))
	for i, option := range options {
		labels[i] = option.text
	}
	shownText := "—"
	for _, option := range options {
		button, ok := view.AccessByRole(ui.RoleMenuButton, buttonLabel(shownText))
		if !ok {
			t.Fatalf("missing book status button for %q", shownText)
		}
		r := button.Bounds
		view.ClickAt(r.X+r.W/2, r.Y+r.H/2)
		assertSelection()
		if got := view.Menu(); !slices.Equal(got, labels) {
			t.Fatalf("status picker options = %q, want %q", got, labels)
		}
		for _, choice := range options {
			control, ok := view.AccessByRole(ui.RoleMenuItemRadio, choice.text)
			if !ok || control.Checked != (choice.text == shownText) {
				t.Fatalf("status option %q: present = %t, checked = %t, current = %q", choice.text, ok, control.Checked, shownText)
			}
		}
		if err := view.Click(option.text); err != nil {
			t.Fatal(err)
		}
		if len(view.Menu()) != 0 {
			t.Fatal("status picker stayed open after selecting an option")
		}
		saved, err := a.lib.Book(book.ID)
		if err != nil {
			t.Fatal(err)
		}
		if saved.Status != option.status {
			t.Fatalf("selected %q saved status %q, want %q", option.text, saved.Status, option.status)
		}
		shownText = option.text
		if _, ok := view.AccessByRole(ui.RoleMenuButton, buttonLabel(shownText)); !ok {
			t.Fatalf("saved status %q is missing from the list", shownText)
		}
		assertSelection()
	}

	if err := view.Click(ratingTitle); err != nil {
		t.Fatal(err)
	}
	if a.query.Sort != catalog.SortRating {
		t.Fatal("the rating header did not sort the list")
	}
	if err := view.RightClick(ratingTitle); err != nil {
		t.Fatal(err)
	}
	if err := view.ChooseMenuItem(statusTitle); err != nil {
		t.Fatal(err)
	}
	if _, ok := view.AccessByRole(ui.RoleColumnHeader, statusTitle); ok {
		t.Fatal("the book status column stayed visible after hiding it")
	}
}

func TestListStatusColumnFollowsRatingInSavedOrder(t *testing.T) {
	a := newTestApp(t)
	a.settings.ListView = true
	a.settings.HideDetail = true
	a.settings.ListColumns.Order = []string{"cover", "title", "rating", "author", "series", "formats", "size", "added"}
	view := ui.NewTester(a.View, 1440, 900)
	view.Frame()
	want := []string{"cover", "title", "rating", bookStatusColumn, "author", "series", "formats", "size", "added"}
	if got := a.settings.ListColumns.Order; !slices.Equal(got, want) {
		t.Fatalf("updated column order = %v, want %v", got, want)
	}
	rating, hasRating := view.AccessByRole(ui.RoleColumnHeader, locales.CommonRating())
	status, hasStatus := view.AccessByRole(ui.RoleColumnHeader, locales.CommonBookStatus())
	author, hasAuthor := view.AccessByRole(ui.RoleColumnHeader, locales.CommonAuthor())
	if !hasRating || !hasStatus || !hasAuthor || rating.Bounds.X >= status.Bounds.X || status.Bounds.X >= author.Bounds.X {
		t.Fatal("the status column did not appear after rating in the customized layout")
	}
}
