// Package catalog filters, sorts and counts a library's books for the
// views, independently of how they are drawn.
package catalog

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"dalibre/internal/calibre"
)

// Shelf is a fixed view in the sidebar.
type Shelf int

const (
	AllBooks Shelf = iota
	RecentlyAdded
)

// FilterKind is the kind of a sidebar filter.
type FilterKind int

const (
	NoFilter FilterKind = iota
	ByFormat
	ByAuthor
	BySeries
	ByTag
	ByPublisher
	ByLanguage
	ByBookType
	ByBookStatus
)

// Filter narrows the books to those with a value.
type Filter struct {
	Kind  FilterKind
	Value string
}

// SortKey orders the books.
type SortKey int

const (
	SortDateAdded SortKey = iota
	SortTitle
	SortAuthor
	SortSeries
	SortRating
	SortPublished
	SortSize
	SortModified
)

// SortKeys lists the orders with their labels, for menus.
var SortKeys = []struct {
	Key   SortKey
	Label string
}{
	{SortDateAdded, "Date added"}, {SortTitle, "Title"}, {SortAuthor, "Author"}, {SortSeries, "Series"},
	{SortRating, "Rating"}, {SortPublished, "Published"}, {SortSize, "Size"}, {SortModified, "Modified"},
}

// Label returns the sort key's label.
func (k SortKey) Label() string {
	for _, s := range SortKeys {
		if s.Key == k {
			return s.Label
		}
	}
	return ""
}

// Query is everything that decides which books show, in which order.
type Query struct {
	Shelf       Shelf
	Filter      Filter // The original exact filter used by API callers.
	Facets      []Filter
	MatchAnyTag bool
	Search      string
	Sort        SortKey
	Descending  bool
}

// Equal compares the search and selection used to cache a view.
func (q Query) Equal(other Query) bool {
	return q.Shelf == other.Shelf && q.Filter == other.Filter &&
		q.MatchAnyTag == other.MatchAnyTag && q.Search == other.Search &&
		q.Sort == other.Sort && q.Descending == other.Descending &&
		slices.Equal(q.Facets, other.Facets)
}

// RecentDays is how far back "Recently added" reaches.
const RecentDays = 30

// Apply returns the books the query selects, ordered.
func Apply(books []*calibre.Book, q Query, now time.Time) []*calibre.Book {
	out := filterBooks(books, q, now, nil)
	sortBooks(out, q)
	return out
}

// View caches one immutable library snapshot. Replace it when the books or
// reference time change. Results are read-only and keep the original tie order.
type View struct {
	query          Query
	ordered, shown []*calibre.Book
	search         []string
	searchBytes    int
}

// Keep the optional text cache bounded even when a library has very long tags.
const maxSearchBytes = 8 << 20

func (v *View) Apply(books []*calibre.Book, q Query, now time.Time) []*calibre.Book {
	if v.shown != nil && v.query.Equal(q) {
		return v.shown
	}
	if v.ordered == nil || v.query.Sort != q.Sort || v.query.Descending != q.Descending {
		v.ordered = append(make([]*calibre.Book, 0, len(books)), books...)
		sortBooks(v.ordered, q)
		v.search, v.searchBytes = nil, 0
	}
	v.query = q
	v.query.Facets = slices.Clone(q.Facets)
	if q.Shelf == AllBooks && q.Filter.Kind == NoFilter && len(q.Facets) == 0 && strings.TrimSpace(q.Search) == "" {
		v.shown = v.ordered
	} else {
		v.shown = filterBooks(v.ordered, q, now, v)
	}
	return v.shown
}

func filterBooks(books []*calibre.Book, q Query, now time.Time, view *View) []*calibre.Book {
	terms := strings.Fields(strings.ToLower(q.Search))
	if view != nil && len(terms) > 0 && view.search == nil {
		view.search = make([]string, min(len(books), maxSearchBytes/32))
		view.searchBytes = len(view.search) * 16
	}
	facets := newFacetMatcher(q.Facets, q.MatchAnyTag)
	capacity := len(books)
	// Successive queries tend to have similar result sizes. Keep the previous
	// result immutable and avoid allocating an entire library for every key.
	if view != nil && len(terms) > 0 && view.shown != nil {
		capacity = min(capacity, max(128, len(view.shown)+16))
	}
	out := make([]*calibre.Book, 0, capacity)
	for i, b := range books {
		if q.Shelf == RecentlyAdded && now.Sub(b.Timestamp) > RecentDays*24*time.Hour {
			continue
		}
		if !matchFilter(b, q.Filter) || !facets.matches(b) || !view.matchSearch(i, b, terms) {
			continue
		}
		out = append(out, b)
	}
	return out
}

// Compute case-folded fields once per book, never inside the sort comparator.
func sortBooks(out []*calibre.Book, q Query) {
	if len(out) < 2 {
		return
	}
	type row struct {
		book         *calibre.Book
		title, field string
	}
	rows := make([]row, len(out))
	for i, b := range out {
		rows[i] = row{book: b, title: strings.ToLower(b.Sort)}
		switch q.Sort {
		case SortAuthor:
			rows[i].field = strings.ToLower(b.AuthorSort)
		case SortSeries:
			rows[i].field = strings.ToLower(b.Series)
		}
	}
	slices.SortStableFunc(rows, func(a, b row) int {
		var c int
		switch q.Sort {
		case SortTitle:
			// The common tie-breaker below is already the title.
		case SortAuthor:
			c = cmp.Compare(a.field, b.field)
		case SortSeries:
			c = cmp.Compare(a.field, b.field)
			if c == 0 {
				c = cmp.Compare(a.book.SeriesIndex, b.book.SeriesIndex)
			}
		case SortRating:
			c = cmp.Compare(a.book.Rating, b.book.Rating)
		case SortPublished:
			c = a.book.Pubdate.Compare(b.book.Pubdate)
		case SortSize:
			c = cmp.Compare(a.book.Size, b.book.Size)
		case SortModified:
			c = a.book.LastModified.Compare(b.book.LastModified)
		default:
			c = a.book.Timestamp.Compare(b.book.Timestamp)
		}
		if c == 0 {
			c = cmp.Compare(a.title, b.title)
		}
		if q.Descending {
			return -c
		}
		return c
	})
	for i, row := range rows {
		out[i] = row.book
	}
}

func containsFold(list []string, v string) bool {
	return slices.ContainsFunc(list, func(s string) bool { return strings.EqualFold(s, v) })
}

func matchFilter(b *calibre.Book, f Filter) bool {
	switch f.Kind {
	case ByFormat:
		return containsFold(b.Formats, f.Value)
	case ByAuthor:
		return containsFold(b.Authors, f.Value)
	case BySeries:
		return strings.EqualFold(b.Series, f.Value)
	case ByTag:
		return containsFold(b.Tags, f.Value)
	case ByPublisher:
		return strings.EqualFold(b.Publisher, f.Value)
	case ByLanguage:
		return containsFold(b.Languages, f.Value)
	case ByBookType:
		if f.Value == "" {
			return len(b.BookTypeIDs) == 0
		}
		return slices.Contains(b.BookTypeIDs, f.Value)
	case ByBookStatus:
		return f.Value != "" && b.Status == calibre.BookStatus(f.Value)
	}
	return true
}

// matchSearch requires every term in the metadata or the phonetic keys
// for title, authors and series.
func (v *View) matchSearch(i int, b *calibre.Book, terms []string) bool {
	if len(terms) == 0 {
		return true
	}
	var hay string
	cache := v != nil && i < len(v.search)
	if cache {
		hay = v.search[i]
	}
	if hay == "" {
		hay = strings.ToLower(strings.Join([]string{
			b.Title, strings.Join(b.Authors, " "), b.Series, strings.Join(b.Tags, " "), b.Publisher, strings.Join(b.Formats, " "),
		}, "\x00"))
		if cache && len(hay) <= maxSearchBytes-v.searchBytes {
			v.search[i] = hay
			v.searchBytes += len(hay)
		}
	}
	for _, t := range terms {
		if !strings.Contains(hay, t) && !matchesPinyin(b, t) {
			return false
		}
	}
	return true
}

// Count is a value and how many books have it.
type Count struct {
	Value string
	N     int
}

// Counts are the sidebar's numbers.
type Counts struct {
	All, Recent                 int
	Uncategorized               int
	Formats, Authors, Series    []Count
	Tags, Publishers, Languages []Count
	TagBranches                 []Count
	BookTypes                   []Count
	BookStatuses                map[calibre.BookStatus]int
	tagBranchChildren           map[string][]Count
}

// TagChildren lists the immediate children of a tag branch. The empty string
// lists top-level tags. It shares the immutable tally with the flat picker.
func (c *Counts) TagChildren(parent string) []Count {
	return c.tagBranchChildren[strings.ToLower(parent)]
}

// Tally counts books for the sidebar filters. Formats are ordered EPUB, PDF,
// MOBI, AZW3 first.
func Tally(books []*calibre.Book, now time.Time) Counts {
	c := Counts{All: len(books)}
	maps := map[string]map[string]int{}
	branches := map[string]Count{}
	seenBranches := map[string]struct{}{}
	add := func(kind, v string) {
		if v == "" {
			return
		}
		m := maps[kind]
		if m == nil {
			m = map[string]int{}
			maps[kind] = m
		}
		m[v]++
	}
	for _, b := range books {
		if now.Sub(b.Timestamp) <= RecentDays*24*time.Hour {
			c.Recent++
		}
		for _, f := range b.Formats {
			add("format", f)
		}
		for _, a := range b.Authors {
			add("author", a)
		}
		add("series", b.Series)
		clear(seenBranches)
		for _, t := range b.Tags {
			add("tag", t)
			countTagBranches(branches, seenBranches, t)
		}
		if len(b.BookTypeIDs) == 0 {
			c.Uncategorized++
		}
		for _, id := range b.BookTypeIDs {
			add("bookType", id)
		}
		if b.Status != "" {
			if c.BookStatuses == nil {
				c.BookStatuses = make(map[calibre.BookStatus]int)
			}
			c.BookStatuses[b.Status]++
		}
		add("publisher", b.Publisher)
		for _, l := range b.Languages {
			add("language", l)
		}
	}
	sorted := func(kind string) []Count {
		var out []Count
		for v, n := range maps[kind] {
			out = append(out, Count{v, n})
		}
		slices.SortFunc(out, func(a, b Count) int { return cmp.Compare(strings.ToLower(a.Value), strings.ToLower(b.Value)) })
		return out
	}
	c.Formats = sorted("format")
	rank := map[string]int{"EPUB": 0, "PDF": 1, "MOBI": 2, "AZW3": 3}
	slices.SortStableFunc(c.Formats, func(a, b Count) int {
		ra, oka := rank[a.Value]
		rb, okb := rank[b.Value]
		if !oka {
			ra = 99
		}
		if !okb {
			rb = 99
		}
		return cmp.Compare(ra, rb)
	})
	c.Authors, c.Series, c.Tags = sorted("author"), sorted("series"), sorted("tag")
	c.Publishers, c.Languages = sorted("publisher"), sorted("language")
	c.BookTypes = sorted("bookType")
	if len(branches) > 0 {
		c.TagBranches = make([]Count, 0, len(branches))
		for _, branch := range branches {
			c.TagBranches = append(c.TagBranches, branch)
		}
		slices.SortFunc(c.TagBranches, func(a, b Count) int {
			return cmp.Compare(strings.ToLower(a.Value), strings.ToLower(b.Value))
		})
		c.tagBranchChildren = make(map[string][]Count)
		for _, branch := range c.TagBranches {
			parent := strings.ToLower(TagParent(branch.Value))
			c.tagBranchChildren[parent] = append(c.tagBranchChildren[parent], branch)
		}
	}
	return c
}
