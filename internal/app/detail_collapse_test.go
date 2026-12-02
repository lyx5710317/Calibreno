package app

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/settings"
)

func TestDetailCollapseKeepsSelectionAndPersists(t *testing.T) {
	a := newTestApp(t)
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	a.settings = settings.Load(settingsPath)
	a.settings.Opened(a.lib.Root, a.libID)
	const title = "Dune"
	id := bookID(t, a, title)
	metadata := a.byID[id].Metadata(nil)
	metadata.Comments = strings.Repeat("<p>More information about this book.</p>", 35)
	if err := a.lib.UpdateMetadata(id, metadata); err != nil {
		t.Fatal(err)
	}
	a.reload(nil)
	view := ui.NewTester(a.View, 1440, 680)
	if err := view.Click(title); err != nil {
		t.Fatal(err)
	}
	button, ok := view.AccessByRole(ui.RoleButton, locales.DetailCollapse())
	if !ok {
		t.Fatal("the selected book has no detail collapse button")
	}
	heading, ok := view.Find(locales.DetailOverlineDetails())
	if !ok {
		t.Fatal("the selected book has no details heading")
	}
	x, y := heading.X+heading.W/2, heading.Y+heading.H/2
	view.Move(x, y)
	view.Scroll(x, y, 0, 140)
	scrolled, ok := view.Find(locales.DetailOverlineDetails())
	if !ok || scrolled.Y >= heading.Y {
		t.Fatalf("details did not scroll: heading moved from %v to %v", heading, scrolled)
	}
	fixed, ok := view.AccessByRole(ui.RoleButton, locales.DetailCollapse())
	if !ok || fixed.Bounds != button.Bounds {
		t.Fatalf("collapse button moved with scroll content: %v to %v", button.Bounds, fixed.Bounds)
	}
	r := fixed.Bounds
	view.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	if !a.settings.HideDetail || !settings.Load(settingsPath).HideDetail || a.detailShown() {
		t.Fatal("the button did not collapse and persist the detail preference")
	}
	assertSelection := func() {
		t.Helper()
		if selected := a.selectedIDs(); !slices.Equal(selected, []int64{id}) || a.curID != id || !a.chosen.Has(id) {
			t.Fatalf("details visibility changed the selection to %v, current %d", selected, a.curID)
		}
	}
	assertSelection()
	view.Key(ui.Cmd|ui.Alt, ui.KeyI)
	if a.settings.HideDetail || settings.Load(settingsPath).HideDetail || !a.detailShown() {
		t.Fatal("the existing shortcut did not restore and persist the detail panel")
	}
	if _, ok := view.AccessByRole(ui.RoleButton, locales.DetailCollapse()); !ok {
		t.Fatal("the restored detail panel is missing its collapse button")
	}
	assertSelection()
}
