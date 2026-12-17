package app

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/theme"
	"dalibre/internal/settings"
)

func TestDetailToolbarToggleIsTemporary(t *testing.T) {
	a := newTestApp(t)
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	a.settings = settings.Load(settingsPath)
	a.settings.Opened(a.lib.Root, a.libID)
	if err := a.settings.Save(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	const title = "Dune"
	id := bookID(t, a, title)
	view := ui.NewTester(a.View, 1440, 680)
	if err := view.Click(title); err != nil {
		t.Fatal(err)
	}
	assertShown := func(want bool) {
		t.Helper()
		if a.settings.HideDetail || a.detailShown() != want || view.HasText(locales.DetailOverlineDetails()) != want {
			t.Fatalf("detail panel shown = %t, saved hidden = %t; want shown = %t and default visible", a.detailShown(), a.settings.HideDetail, want)
		}
		if selected := a.selectedIDs(); !slices.Equal(selected, []int64{id}) || a.curID != id || !a.chosen.Has(id) {
			t.Fatalf("details visibility changed the selection to %v, current %d", selected, a.curID)
		}
	}
	clickToolbar := func() {
		t.Helper()
		add, haveAdd := view.AccessByRole(ui.RoleButton, locales.CommonAddBooks())
		toggle, haveToggle := view.AccessByRole(ui.RoleButton, locales.MainDetailsTooltip())
		gap := toggle.Bounds.X - add.Bounds.X - add.Bounds.W
		if !haveAdd || !haveToggle || gap < 0 || gap > theme.Space8 || toggle.Bounds.Y != add.Bounds.Y {
			t.Fatalf("detail toggle should sit directly to the right of Add books: add %v, toggle %v", add.Bounds, toggle.Bounds)
		}
		r := toggle.Bounds
		view.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	}
	for _, width := range []int{1440, 1040} {
		view.SetSize(width, 680)
		view.Frame()
		assertShown(true)
		clickToolbar()
		assertShown(false)
		clickToolbar()
		assertShown(true)
	}
	view.Key(ui.Cmd|ui.Alt, ui.KeyI)
	assertShown(false)
	view.Key(ui.Cmd|ui.Alt, ui.KeyI)
	assertShown(true)
	after, err := os.ReadFile(settingsPath)
	if err != nil || !bytes.Equal(after, before) {
		t.Fatalf("a temporary detail change rewrote the settings file: %v", err)
	}
}

func TestDetailToolbarTemporaryShowRespectsHiddenDefaultOnRestart(t *testing.T) {
	a := newTestApp(t)
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	a.settings = settings.Load(settingsPath)
	a.settings.Opened(a.lib.Root, a.libID)
	a.settings.HideDetail = true
	if err := a.settings.Save(); err != nil {
		t.Fatal(err)
	}
	const title = "Dune"
	view := ui.NewTester(a.View, 1040, 680)
	if err := view.Click(title); err != nil {
		t.Fatal(err)
	}
	if a.detailShown() {
		t.Fatal("the configured hidden default was not applied")
	}
	if err := view.Click(locales.MainDetailsTooltip()); err != nil {
		t.Fatal(err)
	}
	if !a.detailShown() || !a.settings.HideDetail || !settings.Load(settingsPath).HideDetail {
		t.Fatal("temporarily showing details changed the configured default")
	}
	reopened := New(settingsPath)
	t.Cleanup(func() {
		reopened.batchStore.Close()
		if reopened.lib != nil {
			reopened.lib.Close()
		}
	})
	reopened.run = func(fn func()) { fn() }
	reopened.covers.thumbs = nil
	reopened.openLibrary(reopened.startupLibrary())
	reopenedView := ui.NewTester(reopened.View, 1040, 680)
	if err := reopenedView.Click(title); err != nil {
		t.Fatal(err)
	}
	if reopened.detailShown() || reopenedView.HasText(locales.DetailOverlineDetails()) {
		t.Fatal("new app instance applied the previous window's temporary choice")
	}
}
