package app

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/theme"
	"dalibre/internal/calibre"
	"dalibre/internal/catalog"
)

func TestFilterLabelsAndSearchFollowLocaleAndReload(t *testing.T) {
	tag := "en"
	i18n.SetLocaleFunc(func() string { return tag })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	a := newTestApp(t)
	english := a.filterPickers()[0].name
	tag = "zh-Hans"
	if fresh := a.filterPickers()[0].name; fresh == english || fresh != locales.CommonAuthor() {
		t.Fatal("picker retained its previous language")
	}
	a.query.Search = "Dune"
	if len(a.visible()) != 1 {
		t.Fatal("fixture not visible")
	}
	book := a.byID[bookID(t, a, "Dune")]
	metadata := book.Metadata(a.detailsOf(book))
	metadata.Title = "New title"
	if err := a.lib.UpdateMetadata(book.ID, metadata); err != nil {
		t.Fatal(err)
	}
	a.reload(nil)
	if len(a.visible()) != 0 {
		t.Fatal("search kept the previous snapshot")
	}
	a.query.Search = "new title"
	if len(a.visible()) != 1 {
		t.Fatal("new title missing after reload")
	}
}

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
	liu := locales.FiltersPickerRowLabel("Liu Cixin", 2)
	row, ok := view.AccessByRole(ui.RoleButton, liu)
	if _, radio := view.AccessByRole(ui.RoleRadio, liu); !ok || radio || row.Bounds.W < 250 {
		t.Fatalf("author option must be a full-width button: button=%t, radio=%t, bounds=%v", ok, radio, row.Bounds)
	}
	view.ClickAt(row.Bounds.X+row.Bounds.W-4, row.Bounds.Y+row.Bounds.H/2)
	view.Frame()
	books("The Dark Forest")
	if _, ok := view.AccessByRole(ui.RoleButton, liu); ok {
		t.Fatal("choosing an author did not close the picker")
	}
	click(locales.CommonAuthor())
	click(locales.FiltersPickerRowLabel("Frank Herbert", 1))
	books("Dune")
	click(locales.MainSearchLabel())
	view.Type("forest")
	view.Frame()
	books()

	search := locales.FiltersSearchTag("forest")
	click(locales.WidgetsRemoveTag(search))
	books("Dune")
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

func TestBookStatusFilterUsesSingleSelectionAndKeepsOtherFilters(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	a := newTestApp(t)
	const series, publisher = "Test series", "Test publisher"
	dune := bookID(t, a, "Dune")
	metadata := a.byID[dune].Metadata(nil)
	metadata.Series, metadata.Publisher = series, publisher
	if err := a.lib.UpdateMetadata(dune, metadata); err != nil {
		t.Fatal(err)
	}
	for title, status := range map[string]calibre.BookStatus{
		"Dune":                   calibre.BookStatusReading,
		"The Dark Forest":        calibre.BookStatusRead,
		"The Three-Body Problem": calibre.BookStatusReading,
		"Piranesi":               calibre.BookStatusRead,
		"Invisible Cities":       calibre.BookStatusDropped,
		"红楼梦":                    calibre.BookStatusArchived,
	} {
		id := bookID(t, a, title)
		if err := a.lib.SetBookStatus(a.byID[id], status); err != nil {
			t.Fatal(err)
		}
	}
	a.reload(nil)
	view := ui.NewTester(a.View, 1440, 900)
	view.SetLocale("zh-Hans")
	view.Frame()
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
	}
	types, typesOK := view.AccessByRole(ui.RoleButton, locales.BookTypesTitle())
	status, statusOK := view.AccessByRole(ui.RoleButton, locales.CommonBookStatus())
	gap := status.Bounds.X - types.Bounds.X - types.Bounds.W
	if !typesOK || !statusOK || status.Bounds.Y != types.Bounds.Y || gap < 0 || gap > theme.Space8 {
		t.Fatalf("status must follow book types: type bounds %v, status bounds %v", types.Bounds, status.Bounds)
	}
	for _, choice := range []struct {
		facet, value string
		count        int
		role         ui.Role
	}{
		{locales.CommonSeries(), series, 1, ui.RoleButton},
		{locales.CommonPublisher(), publisher, 1, ui.RoleButton},
		{locales.CommonLanguage(), languageName("eng"), len(samples), ui.RoleButton},
		{locales.CommonTag(), "Classics", 2, ui.RoleCheckBox},
		{locales.BookTypesTitle(), locales.BookTypesUncategorized(), len(samples), ui.RoleCheckBox},
	} {
		click(choice.facet)
		label := locales.FiltersPickerRowLabel(choice.value, choice.count)
		_, roleOK := view.AccessByRole(choice.role, label)
		_, radio := view.AccessByRole(ui.RoleRadio, label)
		if !roleOK || radio || view.HasText(locales.FiltersPickerDone()) != (choice.role == ui.RoleCheckBox) {
			t.Fatalf("invalid choice type for %q in picker %q", label, choice.facet)
		}
		view.Key(0, ui.KeyEscape)
	}

	assertBooks := func(want ...string) {
		t.Helper()
		var names []string
		for _, book := range a.visible() {
			names = append(names, book.Title)
		}
		slices.Sort(names)
		if !slices.Equal(names, want) {
			t.Fatalf("books = %v, want %v for %+v", names, want, a.query.Facets)
		}
	}
	assertRadio := func(label string, checked bool) {
		t.Helper()
		if radio, ok := view.AccessByRole(ui.RoleRadio, label); !ok || radio.Checked != checked {
			t.Fatalf("radio %q: present = %t, checked = %t, want checked = %t", label, ok, radio.Checked, checked)
		}
	}
	choose := func(label string) {
		t.Helper()
		click(label)
		if _, ok := view.AccessByRole(ui.RoleRadio, label); ok {
			t.Fatal("choosing a status did not close its picker")
		}
	}

	unrestricted := locales.FiltersPickerRowLabel(locales.FiltersAnyBookStatus(), len(samples))
	read := locales.FiltersPickerRowLabel(locales.FiltersBookStatusRead(), 2)
	reading := locales.FiltersPickerRowLabel(locales.BookStatusReading(), 2)
	dropped := locales.FiltersPickerRowLabel(locales.BookStatusDropped(), 1)
	click(locales.CommonBookStatus())
	assertRadio(dropped, false)
	choose(dropped)
	assertBooks("Invisible Cities")
	click(locales.CommonBookStatus())
	assertRadio(dropped, true)
	choose(unrestricted)

	click(locales.CommonAuthor())
	click(locales.FiltersPickerRowLabel("Liu Cixin", 2))
	click(locales.CommonBookStatus())
	assertRadio(unrestricted, true)
	assertRadio(read, false)
	choose(read)
	assertBooks("The Dark Forest")

	click(locales.CommonBookStatus())
	assertRadio(read, true)
	assertRadio(reading, false)
	choose(reading)
	assertBooks("The Three-Body Problem")
	author := catalog.Filter{Kind: catalog.ByAuthor, Value: "Liu Cixin"}
	want := []catalog.Filter{author, {Kind: catalog.ByBookStatus, Value: string(calibre.BookStatusReading)}}
	if !slices.Equal(a.query.Facets, want) {
		t.Fatalf("changing status altered other facets or kept the previous status: %v", a.query.Facets)
	}

	click(locales.CommonBookStatus())
	assertRadio(unrestricted, false)
	choose(unrestricted)
	assertBooks("The Dark Forest", "The Three-Body Problem")
	if !slices.Equal(a.query.Facets, []catalog.Filter{author}) {
		t.Fatalf("choosing any status did not preserve the author: %v", a.query.Facets)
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

func TestSidebarFormatsUsesSingleSelectionAndKeepsOtherFilters(t *testing.T) {
	a := newTestApp(t)
	const authorName, search = "Example Author", "Format fixture"
	for _, book := range a.books {
		book.Timestamp = a.booksTime.AddDate(0, 0, -catalog.RecentDays-1)
	}
	titles := map[string]string{
		"EPUB": "The Three-Body Problem",
		"PDF":  "The Dark Forest",
		"CBZ":  "Dune",
	}
	for format, title := range titles {
		book := a.byID[bookID(t, a, title)]
		book.Formats = []string{format}
		book.Timestamp = a.booksTime.Add(-time.Hour)
		book.Authors = []string{authorName}
		book.Series = search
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
	click(locales.MainNavRecentlyAdded())
	click(locales.CommonAuthor())
	click(locales.FiltersPickerRowLabel(authorName, len(titles)))
	click(locales.MainSearchLabel())
	view.Type(search)
	view.Frame()

	author := catalog.Filter{Kind: catalog.ByAuthor, Value: authorName}
	for _, format := range []string{"EPUB", "PDF", "CBZ"} {
		click(format)
		want := []catalog.Filter{author, {Kind: catalog.ByFormat, Value: format}}
		if !slices.Equal(a.query.Facets, want) || a.query.Search != search || a.query.Shelf != catalog.RecentlyAdded {
			t.Fatalf("click %s: query = %+v, want facets %v, search %q and Recently added", format, a.query, want, search)
		}
		if shown := a.visible(); len(shown) != 1 || shown[0].Title != titles[format] {
			t.Fatalf("click %s: expected only %q, got %d books", format, titles[format], len(shown))
		}
	}

	click("CBZ")
	if !slices.Equal(a.query.Facets, []catalog.Filter{author}) || a.query.Search != search || a.query.Shelf != catalog.RecentlyAdded {
		t.Fatalf("click selected format: query = %+v, want format cleared and other conditions kept", a.query)
	}
	if shown := a.visible(); len(shown) != len(titles) {
		t.Fatalf("clear format: got %d books, want %d", len(shown), len(titles))
	}
}
