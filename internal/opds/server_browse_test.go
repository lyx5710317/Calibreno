package opds

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"dalibre/internal/calibre"
)

func requestCatalogFeed(t *testing.T, server *Server, path, accept string) (*Feed, *httptest.ResponseRecorder) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://example.test"+path, nil)
	req.Header.Set("Accept-Language", accept)
	w := httptest.NewRecorder()
	server.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("%s returned %d: %s", path, w.Code, w.Body.String())
	}
	feed, err := Parse(strings.NewReader(w.Body.String()), req.URL.String())
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return feed, w
}

func TestServerLocalesKeepStableCatalogLinks(t *testing.T) {
	lib := testLibrary(t)
	server := &Server{Library: func() *calibre.Library { return lib }, Locale: func() string { return "zh-Hans" }}
	zh, response := requestCatalogFeed(t, server, "/opds", "zz")
	withoutPreference, _ := requestCatalogFeed(t, server, "/opds", "")
	en, englishResponse := requestCatalogFeed(t, server, "/opds", "ja;q=0.2, en-US;q=0.8")
	if zh.ID != "urn:dalibre:root" || zh.ID != en.ID || len(zh.Entries) != 8 || len(zh.Entries) != len(en.Entries) {
		t.Fatalf("catalog identity or home entries changed: zh=%+v en=%+v", zh, en)
	}
	if zh.Entries[0].Title != "所有书籍" || withoutPreference.Entries[0].Title != zh.Entries[0].Title || zh.Entries[2].Title != "按格式" ||
		!strings.Contains(zh.Entries[0].Content, "3 本书") || en.Entries[0].Title != "All books" {
		t.Fatalf("unexpected catalog labels and counts: zh=%+v en=%+v", zh.Entries, en.Entries)
	}
	if response.Header().Get("Content-Language") != "zh-Hans" || englishResponse.Header().Get("Content-Language") != "en" ||
		response.Header().Get("Vary") != "Accept-Language" || !strings.Contains(response.Body.String(), `xml:lang="zh-Hans"`) {
		t.Fatalf("locale headers: zh=%v en=%v", response.Header(), englishResponse.Header())
	}
	for i, entry := range zh.Entries {
		if entry.ID != en.Entries[i].ID || entry.Navigation().Href != en.Entries[i].Navigation().Href {
			t.Fatalf("entry %d does not have stable ID and navigation URL", i)
		}
	}
}

func TestServerUsesLibraryTypesStatusesAndRecentShelf(t *testing.T) {
	lib := testLibrary(t)
	books, err := lib.Books()
	if err != nil {
		t.Fatal(err)
	}
	var older, read *calibre.Book
	for _, book := range books {
		switch book.Title {
		case "Emma":
			older = book
		case "The Left Hand of Darkness":
			read = book
		}
	}
	if older == nil || read == nil {
		t.Fatal("missing seed books")
	}
	custom, err := calibre.NewCustomBookType("私藏")
	if err != nil {
		t.Fatal(err)
	}
	if err := lib.UpdateBookTypes(read, calibre.BookTypeEdit{IDs: []string{"fiction", custom.ID}, Create: []calibre.BookType{custom}}); err != nil {
		t.Fatal(err)
	}
	if err := lib.SetBookStatus(read, calibre.BookStatusRead); err != nil {
		t.Fatal(err)
	}
	if err := lib.SetBookStatus(older, calibre.BookStatusDropped); err != nil {
		t.Fatal(err)
	}
	server := &Server{Library: func() *calibre.Library { return lib }, Locale: func() string { return "zh-Hans" }}
	_, loaded, err := server.load()
	if err != nil {
		t.Fatal(err)
	}
	// Keep the synthetic timestamp and nested tag stable throughout the test.
	server.loaded = time.Now().Add(time.Hour)
	for _, book := range loaded {
		if book.ID == older.ID {
			book.Timestamp = time.Now().AddDate(0, 0, -31)
			book.Tags = []string{"历史/中国"}
		}
	}
	recent, _ := requestCatalogFeed(t, server, "/opds/recent", "")
	legacy, _ := requestCatalogFeed(t, server, "/opds/new", "")
	if recent.ID != "urn:dalibre:recent" || recent.Total != 2 || legacy.ID != "urn:dalibre:new" || legacy.Total != 3 || legacy.Entries[2].Title != older.Title {
		t.Fatalf("recent and legacy sort results: recent=%+v legacy=%+v", recent, legacy)
	}
	types, _ := requestCatalogFeed(t, server, "/opds/types", "")
	customIndex := slices.IndexFunc(types.Entries, func(entry Entry) bool { return entry.Title == "私藏" })
	if customIndex < 0 || types.Entries[customIndex].Content != "1 本书" || types.Entries[len(types.Entries)-1].Title != "未分类" {
		t.Fatalf("custom and uncategorized types: %+v", types.Entries)
	}
	for _, path := range []string{"/opds/types?name=" + url.QueryEscape(custom.ID), "/opds/statuses?name=read", "/opds/search?q=Ursula&format=EPUB&status=read"} {
		feed, response := requestCatalogFeed(t, server, path, "")
		if feed.Total != 1 || len(feed.Entries) != 1 || feed.Entries[0].Title != read.Title || feed.Entries[0].BookStatus != calibre.BookStatusRead ||
			!strings.Contains(response.Body.String(), `<category term="read" label="已读" scheme="urn:calibreno:book-status"`) {
			t.Fatalf("%s did not return the persisted status and matching book: %+v", path, feed)
		}
	}
	statuses, _ := requestCatalogFeed(t, server, "/opds/statuses", "")
	if !slices.ContainsFunc(statuses.Entries, func(entry Entry) bool {
		return entry.Title == "弃读" && entry.Content == "1 本书" && strings.HasSuffix(entry.Navigation().Href, "?name=dropped")
	}) {
		t.Fatalf("missing dropped status group: %+v", statuses.Entries)
	}
	for _, path := range []string{"/opds/statuses?name=dropped", "/opds/all?status=dropped"} {
		feed, response := requestCatalogFeed(t, server, path, "")
		if feed.Total != 1 || len(feed.Entries) != 1 || feed.Entries[0].Title != older.Title || feed.Entries[0].BookStatus != calibre.BookStatusDropped ||
			!strings.Contains(response.Body.String(), `<category term="dropped" label="弃读" scheme="urn:calibreno:book-status"`) {
			t.Fatalf("%s did not return the dropped book: %+v", path, feed)
		}
	}
	search, _ := requestCatalogFeed(t, server, "/opds/search?q=Ursula&format=EPUB&status=read", "")
	if !slices.ContainsFunc(search.Facets(), func(facet Link) bool {
		address, err := url.Parse(facet.Href)
		return err == nil && facet.FacetGroup == "书籍状态" && facet.Title == "弃读" && !facet.Active && address.Query().Get("status") == "dropped"
	}) {
		t.Fatalf("search did not expose the dropped status filter: %+v", search.Facets())
	}
	for _, facet := range search.Facets() {
		address, err := url.Parse(facet.Href)
		if err != nil {
			t.Fatal(err)
		}
		if address.Query().Get("q") != "Ursula" || (facet.Title == "不限" && facet.Active) {
			t.Fatalf("invalid search facet: %+v", facet)
		}
		if facet.FacetGroup == "书籍状态" && facet.Title == "不限" && (address.Query().Has("status") || address.Query().Get("format") != "EPUB") {
			t.Fatalf("clearing status changed another filter: %+v", facet)
		}
	}
	uncategorized, _ := requestCatalogFeed(t, server, "/opds/types?name=uncategorized", "")
	if uncategorized.Total != 2 {
		t.Fatalf("uncategorized count = %d", uncategorized.Total)
	}
	parentTag, _ := requestCatalogFeed(t, server, "/opds/tags?name="+url.QueryEscape("历史"), "")
	tags, _ := requestCatalogFeed(t, server, "/opds/tags", "")
	if len(parentTag.Entries) != 1 || parentTag.Entries[0].Title != older.Title {
		t.Fatalf("parent tag does not include the books in its descendant: %+v", parentTag.Entries)
	}
	if !slices.ContainsFunc(tags.Entries, func(entry Entry) bool { return entry.Title == "历史" && entry.Content == "1 本书" }) {
		t.Fatalf("the tag catalog did not list the parent and its count: %+v", tags.Entries)
	}
	for _, address := range []string{
		"/opds/all?type=fiction&status=archived", // intersect the two groups
		"/opds/all?status=archived&status=read",  // first value in this group only
		"/opds/all?status=unknown", "/opds/all?type=unknown",
	} {
		feed, _ := requestCatalogFeed(t, server, address, "")
		if len(feed.Entries) != 0 || len(feed.Facets()) == 0 {
			t.Fatalf("%s did not keep the empty list with filter controls: %+v", address, feed)
		}
	}
	post := httptest.NewRequest(http.MethodPost, "/opds/statuses?name=archived", nil)
	response := httptest.NewRecorder()
	server.ServeHTTP(response, post)
	persisted, err := lib.Book(read.ID)
	if err != nil || persisted.Status != calibre.BookStatusRead || response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("OPDS accepted a mutation: status=%d library=%v err=%v", response.Code, persisted, err)
	}
}

func TestServerPaginationKeepsSearchAndFilters(t *testing.T) {
	server := &Server{Locale: func() string { return "zh-Hans" }}
	request := httptest.NewRequest(http.MethodGet, "/opds/search", nil)
	response := server.response(request)
	params := url.Values{"q": {"小说 + EPUB"}, "format": {"EPUB"}, "status": {"read"}}
	feed := &outFeed{}
	response.pageLinks(feed, "search", acqType, params, 2, 60, 90)
	if len(feed.Links) != 2 || feed.Links[0].Rel != "next" || feed.Links[1].Rel != "previous" ||
		feed.Links[0].Title != "下一页" || feed.Links[1].Title != "上一页" {
		t.Fatalf("page links: %+v", feed.Links)
	}
	for i, page := range []string{"3", ""} {
		address, err := url.Parse(feed.Links[i].Href)
		if err != nil {
			t.Fatal(err)
		}
		query := address.Query()
		if address.Path != "/opds/search" || query.Get("page") != page || query.Get("q") != params.Get("q") ||
			query.Get("format") != params.Get("format") || query.Get("status") != params.Get("status") {
			t.Fatalf("page link lost the search or filters: %s", address)
		}
	}
}
