package opds

import (
	"encoding/xml"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"golang.org/x/text/language"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/calibre"
	"dalibre/internal/catalog"
)

var catalogLanguages, catalogLanguageMatcher = opdsLanguages()

func opdsLanguages() ([]string, language.Matcher) {
	names := []string{"en"}
	for _, name := range locales.Catalog.Languages() {
		if name != "en" {
			names = append(names, name)
		}
	}
	tags := make([]language.Tag, len(names))
	for i, name := range names {
		tags[i] = language.Make(name)
	}
	return names, language.NewMatcher(tags)
}

type catalogResponse struct {
	*Server
	lang string
	text locales.Messages
	now  time.Time
}

func (s *Server) response(r *http.Request) catalogResponse {
	fallback := "en"
	if s.Locale != nil {
		fallback = s.Locale()
	}
	_, index := language.MatchStrings(catalogLanguageMatcher, r.Header.Get("Accept-Language"), fallback)
	lang := catalogLanguages[index]
	return catalogResponse{Server: s, lang: lang, text: locales.In(lang), now: time.Now()}
}

func (s catalogResponse) languageHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Language", s.lang)
	w.Header().Add("Vary", "Accept-Language")
}

func (s catalogResponse) problem(w http.ResponseWriter, message string, status int) {
	s.languageHeaders(w)
	http.Error(w, message, status)
}

func (s catalogResponse) notFound(w http.ResponseWriter) {
	s.problem(w, s.text.ErrorMissing(), http.StatusNotFound)
}

func (s catalogResponse) write(w http.ResponseWriter, kind string, v any) {
	s.languageHeaders(w)
	w.Header().Set("Content-Type", kind+";charset=utf-8")
	w.Write([]byte(xml.Header))
	enc := xml.NewEncoder(w)
	enc.Indent("", " ")
	enc.Encode(v)
}

func (s catalogResponse) feed(id, title string, self, kind string) *outFeed {
	return &outFeed{
		Xmlns: "http://www.w3.org/2005/Atom", XmlnsDC: "http://purl.org/dc/terms/", XmlnsOPDS: "http://opds-spec.org/2010/catalog",
		XmlnsOS: "http://a9.com/-/spec/opensearch/1.1/", Language: s.lang,
		ID: "urn:dalibre:" + id, Title: title, Updated: s.now.UTC().Format(time.RFC3339), Author: &outAuthor{Name: "Calibreno"},
		Links: []outLink{
			{Rel: "self", Href: self, Type: kind},
			{Rel: "start", Href: s.prefix(), Type: navType, Title: s.title()},
			{Rel: "search", Href: s.prefix() + "/search.xml", Type: TypeOpenSearch, Title: s.text.MainSearchLabel()},
		},
	}
}

func (s catalogResponse) root(w http.ResponseWriter, books []*calibre.Book) {
	f := s.feed("root", s.title(), s.prefix(), navType)
	nav := func(path, title, summary, kind string) {
		f.Entries = append(f.Entries, outEntry{ID: "urn:dalibre:" + path, Title: title, Updated: f.Updated,
			Content: &outContent{Type: "text", Body: summary}, Links: []outLink{{Rel: "subsection", Href: s.prefix() + "/" + path, Type: kind}}})
	}
	counts := catalog.Tally(books, s.now)
	nav("all", s.text.MainNavAllBooks(), s.text.OpdsAllBooksDescription()+" · "+s.text.CommonBookCount(counts.All), acqType)
	nav("recent", s.text.MainNavRecentlyAdded(), s.text.OpdsRecentlyAddedDescription()+" · "+s.text.CommonBookCount(counts.Recent), acqType)
	for _, group := range browseDimensions {
		if group.inHome {
			nav(group.route, group.title(s.text), s.text.CommonBookCount(group.bookCount(books)), navType)
		}
	}
	s.write(w, navType, f)
}

func (s catalogResponse) openSearch(w http.ResponseWriter) {
	type urlT struct {
		Type     string `xml:"type,attr"`
		Template string `xml:"template,attr"`
	}
	d := struct {
		XMLName     xml.Name `xml:"OpenSearchDescription"`
		Xmlns       string   `xml:"xmlns,attr"`
		ShortName   string   `xml:"ShortName"`
		Description string   `xml:"Description"`
		Language    string   `xml:"Language"`
		URL         urlT     `xml:"Url"`
	}{Xmlns: "http://a9.com/-/spec/opensearch/1.1/", ShortName: s.title(), Description: s.text.GetBooksSearchSource(s.title()),
		Language: s.lang, URL: urlT{Type: TypeAtom, Template: s.prefix() + "/search?q={searchTerms}"}}
	s.write(w, TypeOpenSearch, d)
}

func (s catalogResponse) listBooks(w http.ResponseWriter, lib *calibre.Library, books []*calibre.Book, path string, values url.Values, page int) {
	title := s.text.MainNavAllBooks()
	query := catalog.Query{Sort: catalog.SortTitle}
	switch path {
	case "new":
		title = s.text.OpdsByDateAdded()
		query.Sort, query.Descending = catalog.SortDateAdded, true
	case "recent":
		title = s.text.MainNavRecentlyAdded()
		query.Shelf, query.Sort, query.Descending = catalog.RecentlyAdded, catalog.SortDateAdded, true
	case "search":
		title = s.text.OpdsSearchCrumb(values.Get("q"))
	}
	s.bookFeed(w, lib, books, path, title, query, values, page)
}

func (s catalogResponse) feedURL(path string, params url.Values, page int) string {
	v := cloneValues(params)
	if page > 1 {
		v.Set("page", strconv.Itoa(page))
	}
	href := s.prefix() + "/" + path
	if encoded := v.Encode(); encoded != "" {
		href += "?" + encoded
	}
	return href
}

func cloneValues(values url.Values) url.Values {
	copy := make(url.Values, len(values)+1)
	for name, values := range values {
		copy[name] = values
	}
	return copy
}

func pageRange(total, page int) (int, int) {
	if page-1 > total/PageSize {
		return total, total
	}
	from := (page - 1) * PageSize
	return from, from + min(PageSize, total-from)
}

func (s catalogResponse) pageLinks(f *outFeed, path, kind string, params url.Values, page, to, total int) {
	if to < total {
		f.Links = append(f.Links, outLink{Rel: "next", Href: s.feedURL(path, params, page+1), Type: kind, Title: s.text.CatalogNextPage()})
	}
	if page > 1 {
		f.Links = append(f.Links, outLink{Rel: "previous", Href: s.feedURL(path, params, page-1), Type: kind, Title: s.text.OpdsPreviousPage()})
	}
}

func (s catalogResponse) bookFeed(w http.ResponseWriter, lib *calibre.Library, books []*calibre.Book, path, title string, query catalog.Query, values url.Values, page int) {
	params := s.filters(&query, values)
	var list []*calibre.Book
	// Keep the search endpoint empty until a search term is supplied.
	if path != "search" || query.Search != "" {
		list = catalog.Apply(books, query, s.now)
	}
	f := s.feed(path, title, s.feedURL(path, params, page), acqType)
	f.Total = len(list)
	from, to := pageRange(len(list), page)
	s.pageLinks(f, path, acqType, params, page, to, len(list))
	s.facetLinks(f, path, query.Filter.Kind, params, lib, catalog.Tally(books, s.now))
	for _, book := range list[from:to] {
		f.Entries = append(f.Entries, s.entry(lib, book))
	}
	s.write(w, acqType, f)
}
