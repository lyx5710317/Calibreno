package app

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/catalog"
)

func TestMultipleLibraryFiltersAndTagBranches(t *testing.T) {
	a := newTestApp(t)
	tags := map[string][]string{
		"Dune":             {"Literature/Fiction/Mystery", "History/Europe"},
		"The Dark Forest":  {"Literature/Fiction/Science fiction"},
		"Piranesi":         {"History/Classic"},
		"Invisible Cities": {"Literature studies"},
	}
	for _, book := range a.books {
		book.Tags = tags[book.Title]
	}
	a.counts = catalog.Tally(a.books, a.booksTime)

	view := ui.NewTester(a.View, 1440, 900)
	view.Frame()
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
		view.Frame()
	}
	books := func(want ...string) {
		t.Helper()
		var names []string
		for _, book := range a.visible() {
			names = append(names, book.Title)
		}
		slices.Sort(names)
		if !slices.Equal(names, want) {
			t.Fatalf("books = %v, want %v for %+v", names, want, a.query)
		}
	}

	click(locales.CommonTag())
	view.Type("Literature")
	view.Frame()
	view.Key(0, ui.KeyEnter)
	view.Frame()
	books("Dune", "The Dark Forest")
	if !view.HasText(locales.FiltersPickerDone()) {
		t.Fatal("choosing a branch closed the tag picker")
	}

	click(locales.FiltersSearchTagsLabel())
	view.Key(ui.Cmd, ui.KeyA)
	view.Key(0, ui.KeyBackspace)
	view.Frame()
	click(locales.FiltersTagExpand("Literature"))
	click(locales.FiltersTagExpand("Literature/Fiction"))
	descendant, ok := view.Find(locales.FiltersPickerRowLabel("Literature/Fiction/Mystery", 1))
	if !ok {
		t.Fatal("expanded branch is missing the third-level tag")
	}
	sibling, ok := view.Find(locales.FiltersPickerRowLabel("Literature studies", 1))
	if !ok || descendant.Y >= sibling.Y {
		t.Fatal("an unrelated tag was shown inside the expanded branch")
	}
	click(locales.FiltersPickerRowLabel("History", 2))
	books("Dune")
	click(locales.FiltersTagMatchAny())
	books("Dune", "Piranesi", "The Dark Forest")
	click(locales.FiltersPickerDone())

	click(locales.CommonAuthor())
	click(locales.FiltersPickerRowLabel("Liu Cixin", 2))
	click(locales.FiltersPickerRowLabel("Frank Herbert", 1))
	click(locales.FiltersPickerDone())
	books("Dune", "The Dark Forest")
	click(locales.MainSearchLabel())
	view.Type("forest")
	view.Frame()
	books("The Dark Forest")

	search := locales.FiltersSearchTag("forest")
	click(locales.WidgetsRemoveTag(search))
	books("Dune", "The Dark Forest")
	label := locales.FiltersChipValue(locales.CommonTag(), "Literature")
	click(locales.WidgetsRemoveTag(label))
	books("Dune")
	click(locales.FiltersClearAll())
	if len(a.visible()) != len(samples) || len(a.query.Facets) != 0 || a.query.MatchAnyTag {
		t.Fatalf("filters did not reset: %+v", a.query)
	}

	click(locales.CommonTag())
	click(locales.FiltersPickerRowLabel("Literature/Fiction/Mystery", 1))
	books("Dune")
	click(locales.FiltersPickerRowLabel("Literature", 2))
	books("Dune", "The Dark Forest")
	if want := []catalog.Filter{{Kind: catalog.ByTag, Value: "Literature"}}; !slices.Equal(a.query.Facets, want) {
		t.Fatalf("parent selection retained another active facet: %+v", a.query.Facets)
	}
}

func TestRecentlyAddedKeepsFormatFiltersOnItsShelf(t *testing.T) {
	a := newTestApp(t)
	for _, book := range a.books {
		book.Timestamp = a.booksTime.AddDate(0, 0, -catalog.RecentDays-1)
	}
	recent := a.byID[bookID(t, a, "Dune")]
	recent.Timestamp = a.booksTime.Add(-time.Hour)
	recent.Formats = []string{"PDF"}
	a.counts = catalog.Tally(a.books, a.booksTime)
	view := ui.NewTester(a.View, 1440, 900)
	view.Frame()
	for _, label := range []string{locales.MainNavRecentlyAdded(), "PDF"} {
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		view.Frame()
	}
	shown := a.visible()
	if a.query.Shelf != catalog.RecentlyAdded || a.viewTitle() != locales.MainNavRecentlyAdded() || len(shown) != 1 || shown[0].ID != recent.ID {
		t.Fatalf("filtered shelf %+v has %d books and heading %s", a.query, len(shown), a.viewTitle())
	}
	if a.facetIndex(catalog.Filter{Kind: catalog.ByFormat, Value: "PDF"}) < 0 || a.counts.Recent != 1 || a.counts.All != len(samples) {
		t.Fatalf("filtered sidebar state %+v, counts %+v", a.query, a.counts)
	}
}
