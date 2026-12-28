package catalog

import (
	"slices"
	"testing"
	"time"

	"dalibre/internal/calibre"
)

var now = time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC)

func books() []*calibre.Book {
	return []*calibre.Book{
		{ID: 1, Title: "The Three-Body Problem", Sort: "Three-Body Problem, The", Authors: []string{"Liu Cixin"}, AuthorSort: "Cixin, Liu",
			Series: "Remembrance", SeriesIndex: 1, Tags: []string{"SF"}, Formats: []string{"EPUB", "MOBI"}, Rating: 8, Timestamp: now.AddDate(0, 0, -2)},
		{ID: 2, Title: "The Dark Forest", Sort: "Dark Forest, The", Authors: []string{"Liu Cixin"}, AuthorSort: "Cixin, Liu",
			Series: "Remembrance", SeriesIndex: 2, Tags: []string{"SF"}, Formats: []string{"EPUB"}, Rating: 10, Timestamp: now.AddDate(0, -3, 0)},
		{ID: 3, Title: "Dune", Sort: "Dune", Authors: []string{"Frank Herbert"}, AuthorSort: "Herbert, Frank",
			Formats: []string{"PDF"}, Timestamp: now.AddDate(-1, 0, 0)},
	}
}

func ids(bs []*calibre.Book) []int64 {
	var out []int64
	for _, b := range bs {
		out = append(out, b.ID)
	}
	return out
}

func TestViewReusesOrderWithoutChangingMatches(t *testing.T) {
	list := books()
	extra := *list[0]
	extra.ID, extra.Title = 4, "重庆往事"
	list = append(list, &extra)
	var view View
	for _, order := range SortKeys {
		for _, desc := range []bool{false, true} {
			for _, q := range []Query{
				{}, {Search: "chongqing"}, {Search: "frank pdf"},
				{Facets: []Filter{{ByTag, "sf"}}}, {Shelf: RecentlyAdded},
				{Filter: Filter{ByFormat, "EPUB"}}, {Search: "nothing here"},
			} {
				q.Sort, q.Descending = order.Key, desc
				got, want := ids(view.Apply(list, q, now)), ids(Apply(list, q, now))
				if !slices.Equal(got, want) {
					t.Fatalf("%+v: got %v, want %v", q, got, want)
				}
			}
		}
	}
	q := Query{Facets: []Filter{{ByTag, "SF"}}}
	view.Apply(list, q, now)
	q.Facets[0].Value = "No matches"
	if len(view.Apply(list, q, now)) != 0 {
		t.Fatal("editing a facet in place reused stale results")
	}
	if !slices.Equal(ids(list), []int64{1, 2, 3, 4}) {
		t.Fatal("sorting changed the source snapshot")
	}
}

func TestViewSearchBudgetDoesNotDropResults(t *testing.T) {
	var v View
	list := books()
	v.Apply(list, Query{}, now)
	v.search = make([]string, len(list))
	v.searchBytes = maxSearchBytes
	if got := ids(v.Apply(list, Query{Search: "Herbert"}, now)); !slices.Equal(got, []int64{3}) || v.searchBytes != maxSearchBytes {
		t.Fatalf("cache limit changed matches %v or exceeded its budget", got)
	}
}

func TestApply(t *testing.T) {
	cases := []struct {
		q    Query
		want []int64
	}{
		{Query{}, []int64{3, 2, 1}},
		{Query{Descending: true}, []int64{1, 2, 3}},
		{Query{Sort: SortTitle}, []int64{2, 3, 1}},
		{Query{Sort: SortSeries}, []int64{3, 1, 2}},
		{Query{Shelf: RecentlyAdded}, []int64{1}},
		{Query{Filter: Filter{ByFormat, "epub"}, Sort: SortTitle}, []int64{2, 1}},
		{Query{Filter: Filter{ByAuthor, "Frank Herbert"}}, []int64{3}},
		{Query{Search: "liu forest"}, []int64{2}},
		{Query{Search: "pdf"}, []int64{3}},
	}
	for _, c := range cases {
		if got := ids(Apply(books(), c.q, now)); !equal(got, c.want) {
			t.Errorf("%+v: got %v want %v", c.q, got, c.want)
		}
	}
}

func equal(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestTally(t *testing.T) {
	c := Tally(books(), now)
	if c.All != 3 || c.Recent != 1 {
		t.Errorf("all %d recent %d", c.All, c.Recent)
	}
	if len(c.Formats) != 3 || c.Formats[0].Value != "EPUB" || c.Formats[0].N != 2 || c.Formats[1].Value != "PDF" {
		t.Errorf("formats %v", c.Formats)
	}
	if len(c.Authors) != 2 || c.Authors[1].Value != "Liu Cixin" || c.Authors[1].N != 2 {
		t.Errorf("authors %v", c.Authors)
	}
}

func TestFacetedSearch(t *testing.T) {
	library := books()
	library[0].Tags = []string{"文学/小说/悬疑", "奖项/A"}
	library[1].Tags = []string{"文学史/小说", "奖项/B"}
	library[2].Tags = []string{"文学", "文学/散文", "奖项/A"}
	for _, tc := range []struct {
		name string
		q    Query
		want []int64
	}{
		{"parent includes descendants", Query{Facets: []Filter{{ByTag, "文学"}}}, []int64{3, 1}},
		{"middle branch includes grandchildren", Query{Facets: []Filter{{ByTag, " 文学 / 小说 "}}}, []int64{1}},
		{"legacy exact tag", Query{Filter: Filter{ByTag, "文学"}}, []int64{3}},
		{"all tag branches", Query{Facets: []Filter{{ByTag, "文学"}, {ByTag, "奖项/b"}}}, nil},
		{"any tag branch", Query{Facets: []Filter{{ByTag, "文学"}, {ByTag, "奖项/b"}}, MatchAnyTag: true}, []int64{3, 2, 1}},
		{"overlapping tags", Query{Facets: []Filter{{ByTag, "文学"}, {ByTag, "文学/散文"}}, MatchAnyTag: true}, []int64{3, 1}},
		{"alternatives within non-tag groups", Query{Facets: []Filter{
			{ByTag, "文学"}, {ByAuthor, "Frank Herbert"}, {ByAuthor, "LIU CIXIN"}, {ByFormat, "PDF"}, {ByFormat, "MOBI"},
		}}, []int64{3, 1}},
		{"combined exact and text filters", Query{
			Search: "three body", Filter: Filter{ByAuthor, "Liu Cixin"},
			Facets: []Filter{{ByTag, "文学"}, {ByTag, "奖项/a"}, {ByFormat, "epub"}},
		}, []int64{1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ids(Apply(library, tc.q, now)); !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTagBranchCounts(t *testing.T) {
	library := books()
	library[0].Tags = []string{" SF / Space / Opera", "SF/Space", "SF/Space/Opera"}
	library[1].Tags = []string{"sf/space/Travel"}
	library[2].Tags = []string{"SFX/Space"}
	counts := Tally(library, now)
	if want := []Count{{"SF", 2}, {"SF/Space", 2}, {"SF/Space/Opera", 1}, {"sf/space/Travel", 1}, {"SFX", 1}, {"SFX/Space", 1}}; !slices.Equal(counts.TagBranches, want) {
		t.Errorf("tag branches = %v, want %v", counts.TagBranches, want)
	}
	if want := []Count{{"SF/Space/Opera", 1}, {"sf/space/Travel", 1}}; !slices.Equal(counts.TagChildren("sf/Space"), want) {
		t.Errorf("tag children = %v, want %v", counts.TagChildren("sf/Space"), want)
	}
	if slices.ContainsFunc(counts.Tags, func(tag Count) bool { return tag.Value == "SF" }) || len(counts.Tags) != 5 {
		t.Errorf("legacy tags = %v, want original five values only", counts.Tags)
	}
	if !TagContains(" SF / Space ", "sf/Space/Opera") || TagContains("SF", "SFX/Space") || TagContains("", "SF") {
		t.Error("tag paths must respect case-insensitive segment boundaries")
	}
}

func TestBookTypeFiltersAndCounts(t *testing.T) {
	library := books()
	library[0].BookTypeIDs = []string{"fiction", "scienceFiction"}
	library[1].BookTypeIDs = []string{"fiction", "custom:reference"}
	library[2].Tags = []string{"scienceFiction"}
	counts := Tally(library, now)
	if counts.Uncategorized != 1 || !slices.Equal(counts.BookTypes, []Count{
		{Value: "custom:reference", N: 1}, {Value: "fiction", N: 2}, {Value: "scienceFiction", N: 1},
	}) {
		t.Fatalf("book types = %v; uncategorized = %d", counts.BookTypes, counts.Uncategorized)
	}
	for _, tc := range []struct {
		value string
		want  []int64
	}{
		{"", []int64{3}}, {"scienceFiction", []int64{1}}, {"fiction", []int64{2, 1}},
		{"custom:reference", []int64{2}}, {"SCIENCEFICTION", nil},
	} {
		got := ids(Apply(library, Query{Filter: Filter{Kind: ByBookType, Value: tc.value}}, now))
		if !slices.Equal(got, tc.want) {
			t.Errorf("book type %q yielded %v, want %v", tc.value, got, tc.want)
		}
	}
}

func TestBookStatusFiltersAndCounts(t *testing.T) {
	library := books()
	library[0].Status = calibre.BookStatusRead
	library[0].Tags = []string{"SF/Space/First contact"}
	library[1].Status = calibre.BookStatusReading
	library[1].Tags = []string{"SF/Space"}
	counts := Tally(library, now).BookStatuses
	if len(counts) != 2 || counts[calibre.BookStatusRead] != 1 || counts[calibre.BookStatusReading] != 1 {
		t.Fatalf("book statuses = %v", counts)
	}
	for _, tc := range []struct {
		name string
		q    Query
		want []int64
	}{
		{"exact state", Query{Filter: Filter{ByBookStatus, "read"}}, []int64{1}},
		{"case-sensitive", Query{Filter: Filter{ByBookStatus, "READ"}}, nil},
		{"empty is not a state", Query{Filter: Filter{ByBookStatus, ""}}, nil},
		{"independent of rating", Query{Facets: []Filter{{ByBookStatus, "reading"}}}, []int64{2}},
		{"status with keyword and tag branch", Query{Search: "liu", Facets: []Filter{{ByTag, "sf/space"}, {ByBookStatus, "read"}}}, []int64{1}},
		{"different keyword", Query{Search: "forest", Facets: []Filter{{ByTag, "sf/space"}, {ByBookStatus, "read"}}}, nil},
		{"different tag branch", Query{Search: "liu", Facets: []Filter{{ByTag, "sf/other"}, {ByBookStatus, "read"}}}, nil},
		{"multiple status facets", Query{Facets: []Filter{{ByBookStatus, "read"}, {ByBookStatus, "reading"}}}, []int64{2, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ids(Apply(library, tc.q, now)); !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
