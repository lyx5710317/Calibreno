package opds

import (
	"net/http"
	"net/url"
	"strings"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/calibre"
	"dalibre/internal/catalog"
)

// Catalog browse URLs use a stable value or ID in the name parameter.
type browseDimension struct {
	route      string
	parameter  string // also available as an independent filter on book lists
	kind       catalog.FilterKind
	title      func(locales.Messages) string
	facetLabel func(locales.Messages) string
	inHome     bool
}

var browseDimensions = [...]browseDimension{
	{"formats", "format", catalog.ByFormat, locales.Messages.OpdsByFormat, locales.Messages.MainFilterFormat, true},
	{"types", "type", catalog.ByBookType, locales.Messages.OpdsByBookType, locales.Messages.BookTypesTitle, true},
	{"statuses", "status", catalog.ByBookStatus, locales.Messages.OpdsByBookStatus, locales.Messages.CommonBookStatus, true},
	{"authors", "", catalog.ByAuthor, locales.Messages.OpdsByAuthor, nil, true},
	{"series", "", catalog.BySeries, locales.Messages.OpdsBySeries, nil, true},
	{"tags", "", catalog.ByTag, locales.Messages.OpdsByTag, nil, true},
	{"publishers", "publisher", catalog.ByPublisher, locales.Messages.OpdsByPublisher, locales.Messages.CommonPublisher, false},
	{"languages", "language", catalog.ByLanguage, locales.Messages.OpdsByLanguage, locales.Messages.CommonLanguage, false},
}

const uncategorizedType = "uncategorized"

var libraryStatuses = [...]calibre.BookStatus{
	calibre.BookStatusWantToRead, calibre.BookStatusReading, calibre.BookStatusRead, calibre.BookStatusDropped, calibre.BookStatusArchived,
}

func browseGroup(route string) *browseDimension {
	for i := range browseDimensions {
		if browseDimensions[i].route == route {
			return &browseDimensions[i]
		}
	}
	return nil
}

func (g browseDimension) filter(value string) catalog.Filter {
	if g.kind == catalog.ByBookType && value == uncategorizedType {
		value = ""
	}
	return catalog.Filter{Kind: g.kind, Value: value}
}

// bookCount counts the books that appear in at least one entry of the group.
func (g browseDimension) bookCount(books []*calibre.Book) int {
	total := 0
	for _, b := range books {
		switch g.kind {
		case catalog.ByFormat:
			if len(b.Formats) == 0 {
				continue
			}
		case catalog.ByBookStatus:
			if b.Status == "" {
				continue
			}
		case catalog.ByAuthor:
			if len(b.Authors) == 0 {
				continue
			}
		case catalog.BySeries:
			if b.Series == "" {
				continue
			}
		case catalog.ByTag:
			if len(b.Tags) == 0 {
				continue
			}
		}
		total++
	}
	return total
}

func (s catalogResponse) typeLabel(types []calibre.BookType, id string) string {
	if id == uncategorizedType {
		return s.text.BookTypesUncategorized()
	}
	for _, bookType := range types {
		if bookType.ID == id {
			return s.text.LibraryBookTypeLabel(bookType.ID, bookType.Name)
		}
	}
	return s.text.LibraryBookTypeLabel(id, "")
}

type browseItem struct {
	value, title string
	count        int
}

func (s catalogResponse) browseItems(kind catalog.FilterKind, counts catalog.Counts, types []calibre.BookType) []browseItem {
	var values []catalog.Count
	switch kind {
	case catalog.ByFormat:
		values = counts.Formats
	case catalog.ByBookType:
		byID := make(map[string]int, len(counts.BookTypes))
		for _, item := range counts.BookTypes {
			byID[item.Value] = item.N
		}
		items := make([]browseItem, 0, len(types)+1)
		for _, bookType := range types {
			items = append(items, browseItem{bookType.ID, s.text.LibraryBookTypeLabel(bookType.ID, bookType.Name), byID[bookType.ID]})
		}
		return append(items, browseItem{uncategorizedType, s.text.BookTypesUncategorized(), counts.Uncategorized})
	case catalog.ByBookStatus:
		items := make([]browseItem, 0, len(libraryStatuses))
		for _, status := range libraryStatuses {
			value := string(status)
			items = append(items, browseItem{value, s.text.LibraryBookStatusLabel(value), counts.BookStatuses[status]})
		}
		return items
	case catalog.ByAuthor:
		values = counts.Authors
	case catalog.BySeries:
		values = counts.Series
	case catalog.ByTag:
		values = counts.TagBranches
	case catalog.ByPublisher:
		values = counts.Publishers
	case catalog.ByLanguage:
		values = counts.Languages
	}
	items := make([]browseItem, 0, len(values))
	for _, item := range values {
		title := item.Value
		if kind == catalog.ByLanguage {
			title = s.text.LibraryLanguageName(item.Value)
		}
		items = append(items, browseItem{item.Value, title, item.N})
	}
	return items
}

// filters adds one choice per dimension, combined by catalog.Apply. The
// grouping chosen by navigating to a named directory is already a filter.
func (s catalogResponse) filters(query *catalog.Query, values url.Values) url.Values {
	params := url.Values{}
	if name := values.Get("name"); name != "" {
		params.Set("name", name)
	}
	if term := strings.TrimSpace(values.Get("q")); term != "" {
		query.Search = term
		params.Set("q", term)
	}
	for _, group := range browseDimensions {
		if group.parameter == "" || group.kind == query.Filter.Kind {
			continue
		}
		if value := values.Get(group.parameter); value != "" {
			query.Facets = append(query.Facets, group.filter(value))
			params.Set(group.parameter, value)
		}
	}
	return params
}

func (s catalogResponse) groups(w http.ResponseWriter, lib *calibre.Library, books []*calibre.Book, group browseDimension, values url.Values, page int) {
	if value := values.Get("name"); value != "" {
		title := value
		switch group.kind {
		case catalog.ByBookType:
			types, _ := lib.BookTypes()
			title = s.typeLabel(types, value)
		case catalog.ByBookStatus:
			title = s.text.LibraryBookStatusLabel(value)
		case catalog.ByLanguage:
			title = s.text.LibraryLanguageName(value)
		}
		if title == "" {
			s.notFound(w)
			return
		}
		query := catalog.Query{Filter: group.filter(value), Sort: catalog.SortTitle}
		switch group.kind {
		case catalog.BySeries:
			query.Sort = catalog.SortSeries
		case catalog.ByTag:
			// Match descendants of a tag, as in the desktop filter and tally.
			query.Facets = []catalog.Filter{query.Filter}
			query.Filter = catalog.Filter{}
		}
		s.bookFeed(w, lib, books, group.route, title, query, values, page)
		return
	}

	query := catalog.Query{}
	params := s.filters(&query, values)
	selectedBooks := books
	if len(query.Facets) > 0 || query.Search != "" {
		selectedBooks = catalog.Apply(books, query, s.now)
	}
	var types []calibre.BookType
	if group.kind == catalog.ByBookType {
		types, _ = lib.BookTypes()
	}
	items := s.browseItems(group.kind, catalog.Tally(selectedBooks, s.now), types)

	f := s.feed(group.route, group.title(s.text), s.feedURL(group.route, params, page), navType)
	f.Total = len(items)
	from, to := pageRange(len(items), page)
	s.pageLinks(f, group.route, navType, params, page, to, len(items))
	for _, item := range items[from:to] {
		next := cloneValues(params)
		next.Set("name", item.value)
		if group.parameter != "" {
			next.Del(group.parameter)
		}
		f.Entries = append(f.Entries, outEntry{ID: "urn:dalibre:" + group.route + ":" + url.QueryEscape(item.value), Title: item.title, Updated: f.Updated,
			Content: &outContent{Type: "text", Body: s.text.CommonBookCount(item.count)},
			Links:   []outLink{{Rel: "subsection", Href: s.feedURL(group.route, next, 1), Type: acqType}}})
	}
	s.write(w, navType, f)
}

func (s catalogResponse) facetLinks(f *outFeed, path string, intrinsic catalog.FilterKind, params url.Values, lib *calibre.Library, counts catalog.Counts) {
	var types []calibre.BookType
	if intrinsic != catalog.ByBookType {
		types, _ = lib.BookTypes()
	}
	for _, group := range browseDimensions {
		if group.facetLabel == nil || group.kind == intrinsic {
			continue
		}
		items := s.browseItems(group.kind, counts, types)
		active := params.Get(group.parameter)
		if len(items) == 0 && active == "" {
			continue
		}
		label := group.facetLabel(s.text)
		next := cloneValues(params)
		next.Del(group.parameter)
		f.Links = append(f.Links, outLink{Rel: RelFacet, Href: s.feedURL(path, next, 1), Type: acqType, Title: s.text.OpdsAnyFilter(), FacetGroup: label})
		for _, item := range items {
			next.Set(group.parameter, item.value)
			f.Links = append(f.Links, outLink{Rel: RelFacet, Href: s.feedURL(path, next, 1), Type: acqType, Title: item.title,
				FacetGroup: label, ActiveFacet: item.value == active})
		}
	}
}
