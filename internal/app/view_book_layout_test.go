package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/settings"
)

func TestBookLayouts(t *testing.T) {
	a := newTestApp(t)
	path := filepath.Join(t.TempDir(), "settings.json")
	a.settings = settings.Load(path)
	a.settings.HideDetail = true
	for title, name := range map[string]string{
		"The Three-Body Problem": "three-body",
		"The Dark Forest":        "dark-forest",
		"Dune":                   "dune",
		"Piranesi":               "piranesi",
		"红楼梦":                    "hongloumeng",
	} {
		img, err := os.ReadFile(filepath.Join("..", "..", "site", "src", "assets", "covers", name+".jpg"))
		if err != nil {
			t.Fatal(err)
		}
		if err := a.lib.SetCover(bookID(t, a, title), img); err != nil {
			t.Fatal(err)
		}
	}
	a.reload(nil)

	tt := ui.NewTester(a.View, 1140, 820)
	tt.Frame()
	tt.Frame()
	gridTile, ok := tt.Find("Dune")
	if !ok || !tt.HasText("Frank Herbert") {
		t.Fatalf("grid is missing book information: %q", tt.Texts())
	}
	shot(t, tt, "library-grid-compact")

	if err := tt.Click("Dune"); err != nil {
		t.Fatal(err)
	}
	dune := bookID(t, a, "Dune")
	switchTo := func(label string, want settings.BookView) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if got := a.settings.BookView(); got != want {
			t.Fatalf("%s selects %q, want %q", label, got, want)
		}
		if got := settings.Load(path).BookView(); got != want {
			t.Fatalf("%s saves %q, want %q", label, got, want)
		}
	}

	switchTo(locales.MainViewCover(), settings.BookViewCover)
	if b := a.current(); b == nil || b.ID != dune || !a.chosen.Has(dune) {
		t.Fatalf("cover mode lost the selection: %v", b)
	}
	tile, ok := tt.Find("Dune")
	if !ok || tile.W >= gridTile.W || tile.H >= gridTile.H || tt.HasText("Frank Herbert") {
		t.Fatalf("cover tile = %v, grid tile = %v, labels = %q", tile, gridTile, tt.Texts())
	}
	shot(t, tt, "library-cover")

	if err := tt.RightClick("Piranesi"); err != nil {
		t.Fatal(err)
	}
	if menu := tt.Menu(); !slices.Contains(menu, locales.CommonOpen()) {
		t.Fatalf("cover context menu = %q", menu)
	}
	tt.Key(0, ui.KeyEscape)
	if err := tt.Click("Piranesi"); err != nil {
		t.Fatal(err)
	}
	if b := a.current(); b == nil || b.Title != "Piranesi" {
		t.Fatalf("clicking the cover selected %v", b)
	}

	switchTo(locales.MainViewList(), settings.BookViewList)
	if !tt.HasText(locales.CommonRating()) {
		t.Fatalf("list is missing its column headers: %q", tt.Texts())
	}
	switchTo(locales.MainViewGrid(), settings.BookViewGrid)
	if !tt.HasText("Frank Herbert") {
		t.Fatalf("returning to grid lost the author label: %q", tt.Texts())
	}
}
