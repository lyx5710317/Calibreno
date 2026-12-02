package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/calibre"
	"dalibre/internal/settings"
)

func TestGridBookStatusVisibility(t *testing.T) {
	a := newTestApp(t)
	path := filepath.Join(t.TempDir(), "settings.json")
	a.settings = settings.Load(path)
	a.settings.HideDetail = true
	book := a.byID[bookID(t, a, "The Three-Body Problem")]
	label := locales.BookStatusWantToRead()
	view := ui.NewTester(a.View, 1040, 640)
	view.Frame()
	if view.HasText(label) {
		t.Fatal("an unset book displayed a status")
	}

	a.setBookStatus(book, calibre.BookStatusWantToRead)
	view.Frame()
	card, cardVisible := view.AccessByRole(ui.RoleListItem, book.Title)
	badge, badgeVisible := view.Find(label)
	if !cardVisible || !badgeVisible || badge.X < card.Bounds.X || badge.X+badge.W > card.Bounds.X+card.Bounds.W {
		t.Fatalf("book status %v does not fit in its grid card %v", badge, card.Bounds)
	}

	toggle := func(hidden bool) {
		t.Helper()
		a.openSettings(sectionGeneral)
		view.Frame()
		setting, ok := view.AccessByRole(ui.RoleSwitch, locales.SettingsShowGridBookStatus())
		if !ok {
			t.Fatal("grid book status switch is missing from General settings")
		}
		b := setting.Bounds
		view.ClickAt(b.X+b.W/2, b.Y+b.H/2)
		if saved := settings.Load(path); saved.HideGridBookStatus != hidden || a.settings.HideGridBookStatus != hidden {
			t.Fatalf("grid book status hidden = %v, saved = %v, want %v", a.settings.HideGridBookStatus, saved.HideGridBookStatus, hidden)
		}
		if err := view.Click(locales.CommonDone()); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		if visible := view.HasText(label); visible == hidden {
			t.Fatalf("grid book status visible = %v, hidden = %v", visible, hidden)
		}
	}
	toggle(true)
	toggle(false)
	a.settings.SetBookView(settings.BookViewCover)
	view.Frame()
	if view.HasText(label) {
		t.Fatal("the cover-only view displayed a book status label")
	}
}
