package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/opds"
	"dalibre/internal/settings"
)

func TestOPDSCatalogNavigationText(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })

	for _, tt := range []struct {
		entry         opds.Entry
		native        bool
		title, detail string
		icon          *ui.SVG
	}{
		{opds.Entry{ID: "urn:dalibre:new", Title: "New books", Summary: "The newest books in the library"}, true, "按添加时间", "按添加时间浏览全部书籍", icons.Clock},
		{opds.Entry{ID: "urn:dalibre:authors", Title: "By author", Content: "Every author, A–Z"}, true, "按作者", "按作者浏览书库", icons.User},
		{opds.Entry{ID: "urn:dalibre:authors:New+books", Title: "New books", Content: "2 books"}, true, "New books", "2 本书", icons.User},
		{opds.Entry{ID: "urn:dalibre:formats", Title: "按格式", Summary: "按文件格式浏览"}, true, "按格式", "按文件格式浏览", icons.File},
		{opds.Entry{ID: "urn:dalibre:statuses", Title: "按书籍状态"}, true, "按书籍状态", "", icons.Bookmark},
		{opds.Entry{ID: "urn:dalibre:new", Title: "New books", Summary: "The newest books in the library"}, false, "New books", "The newest books in the library", icons.Clock},
	} {
		title, detail, icon := catalogEntryText(tt.entry, tt.native)
		if title != tt.title || detail != tt.detail || icon != tt.icon {
			t.Errorf("%q (native %t): got %q, %q, expected icon %t", tt.entry.ID, tt.native, title, detail, icon == tt.icon)
		}
	}
}

func TestOPDSCatalogLanguageHeader(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hant" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })

	requests := make(chan http.Header, 2)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Header.Clone()
		w.WriteHeader(http.StatusNoContent)
	})
	root, other := httptest.NewServer(handler), httptest.NewServer(handler)
	defer root.Close()
	defer other.Close()

	p := newCatalogSource(&settings.Catalog{ID: "language", Name: "Library", URL: root.URL + "/opds", LocalNetwork: true, Username: "reader"}, "pass", nil)
	for _, address := range []string{root.URL + "/opds", other.URL + "/books"} {
		r, err := p.Fetcher()(context.Background(), address)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
	}
	if h := <-requests; h.Get("Accept-Language") != "zh-Hant" || h.Get("Authorization") == "" {
		t.Errorf("catalog headers: %v", h)
	}
	if h := <-requests; h.Get("Accept-Language") != "" || h.Get("Authorization") != "" {
		t.Errorf("unrelated host headers: %v", h)
	}
}

func TestOPDSCatalogNavigationAndPagination(t *testing.T) {
	var lang atomic.Value
	lang.Store("zh-Hans")
	i18n.SetLocaleFunc(func() string { return lang.Load().(string) })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })

	var nextRequests atomic.Int32
	var pdfLanguage atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var contents string
		switch r.URL.Path {
		case "/opds":
			title := "按格式"
			if r.Header.Get("Accept-Language") == "en" {
				title = "By format"
			}
			contents = `<link rel="search" type="application/atom+xml" href="/search?q={searchTerms}"/>
<entry><id>urn:dalibre:formats</id><title>` + title + `</title><link rel="subsection" href="/formats"/></entry>`
		case "/formats":
			contents = `<link rel="next" href="/page-two"/>
<link rel="http://opds-spec.org/facet" opds:facetGroup="格式" title="所有格式" href="/formats"/>
<link rel="http://opds-spec.org/facet" opds:facetGroup="格式" title="PDF" href="/pdf"/>
<entry><id>first</id><title>第一本书</title><link rel="http://opds-spec.org/acquisition" type="application/epub+zip" href="/first.epub"/></entry>`
		case "/page-two":
			if nextRequests.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			contents = `<entry><id>second</id><title>第二本书</title><link rel="http://opds-spec.org/acquisition" type="application/epub+zip" href="/second.epub"/></entry>`
		case "/pdf":
			pdfLanguage.Store(r.Header.Get("Accept-Language"))
			contents = `<entry><id>unsupported</id><title>Unsupported</title><link rel="http://opds-spec.org/acquisition" type="application/json" href="/book.json"/></entry>`
		case "/search":
			// A feed with no matching entries.
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `<feed xmlns="http://www.w3.org/2005/Atom" xmlns:opds="http://opds-spec.org/2010/catalog"><id>urn:dalibre:root</id><title>共享书库</title>`+contents+`</feed>`)
	}))
	defer srv.Close()

	a := newTestApp(t)
	a.settings.OPDS.Catalogs = []*settings.Catalog{{ID: "shared", Name: "共享书库", URL: srv.URL + "/opds", LocalNetwork: true}}
	a.loadCatalogs()
	a.openCatalog("shared")
	view := ui.NewTester(a.View, 1440, 900)
	view.SetLocale("zh-Hans")
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatalf("click %q: %v, visible %q", label, err, view.Texts())
		}
		view.Frame()
	}
	view.Frame()

	click("按格式")
	if !view.HasText("第一本书") {
		t.Fatalf("first page: %q", view.Texts())
	}
	click(locales.CatalogNextPage())
	if !view.HasText("第一本书") || !view.HasText(locales.CatalogNextPageFailed()) {
		t.Fatalf("pagination failure hid books or its retry: %q", view.Texts())
	}
	click(locales.CommonTryAgain())
	if !view.HasText("第一本书") || !view.HasText("第二本书") || view.HasText(locales.CatalogNextPageFailed()) {
		t.Fatalf("pagination retry: %q", view.Texts())
	}
	click("第一本书")
	if a.gb.selected == nil {
		t.Fatal("book details were not selected")
	}
	formatMenu, ok := view.AccessByRole(ui.RoleMenuButton, "格式")
	if !ok {
		t.Fatalf("format menu button not found: %q", view.Texts())
	}
	bounds := formatMenu.Bounds
	view.ClickAt(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
	if menu := strings.Join(view.Menu(), "|"); !strings.Contains(menu, "PDF") {
		t.Fatalf("formats menu: %q", menu)
	}
	if control, ok := view.AccessByRole(ui.RoleMenuItemRadio, "所有格式"); !ok || !control.Checked {
		t.Fatal("the unrestricted format option is not selected by default")
	}
	click("PDF")
	if a.gb.selected != nil || !view.HasText(locales.CatalogUnsupportedTitle()) {
		t.Fatalf("changing format kept selection or hid the unavailable format state: %q", view.Texts())
	}

	lang.Store("en")
	view.SetLocale("en")
	view.Frame()
	if len(a.cp.path) != 2 || pdfLanguage.Load() != "en" || !view.HasText("By format") || !view.HasText(locales.CatalogUnsupportedTitle()) {
		t.Fatalf("language change lost the active format filter or kept old labels: %q", view.Texts())
	}
	click(locales.GetBooksBackTo("共享书库"))
	if !view.HasText("By format") {
		t.Fatalf("root breadcrumb: %q", view.Texts())
	}
	a.cp.text = "未知书名"
	a.catalogSearch()
	view.Frame()
	if !view.HasText(locales.CatalogEmptySearchTitle()) || !view.HasText(locales.OpdsSearchCrumb("未知书名")) {
		t.Fatalf("empty search: %q", view.Texts())
	}
}

func TestOPDSCatalogProbeErrors(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/private":
			w.WriteHeader(http.StatusUnauthorized)
		case "/missing":
			w.WriteHeader(http.StatusNotFound)
		case "/unavailable":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			_, _ = io.WriteString(w, "<html>plain site</html>")
		}
	}))
	defer srv.Close()

	a := newTestApp(t)
	a.openCatalogSheet("")
	view := ui.NewTester(a.View, 1440, 900)
	view.SetLocale("zh-Hans")
	for _, tt := range []struct{ path, title, body string }{
		{"/private", locales.SettingsSignInTitle(), locales.SettingsSignInBody()},
		{"/missing", locales.SettingsCatalogConnectionFailedTitle(), locales.ErrorMissing()},
		{"/unavailable", locales.SettingsCatalogConnectionFailedTitle(), locales.ErrorUnavailable()},
		{"/html", locales.SettingsNotCatalogTitle(), locales.ErrorNotOPDS()},
	} {
		a.catEdit.url = srv.URL + tt.path
		a.checkCatalogSheet()
		view.Frame()
		if !view.HasText(tt.title) || !view.HasText(tt.body) {
			t.Errorf("%s: did not show %q and %q: %q", tt.path, tt.title, tt.body, view.Texts())
		}
	}
}

func TestOPDSShareUsesAppLocaleForErrors(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })

	a := newTestApp(t)
	a.secrets = memorySecrets{shareSecret: "pw"}
	a.settings.OPDS.Share = settings.Share{On: true, Port: freePort(t), Username: "reader", Password: true}
	a.applyShare()
	if a.share == nil || a.share.opds == nil {
		t.Fatal("library sharing did not start")
	}
	defer func() {
		a.settings.OPDS.Share.On = false
		a.applyShare()
	}()

	for _, tt := range []struct {
		address    string
		code       int
		authorized bool
		message    string
	}{
		{"/opds", http.StatusUnauthorized, false, locales.OpdsLibrarySignIn()},
		{"/opds/missing", http.StatusNotFound, true, locales.ErrorMissing()},
		{"/opds", http.StatusServiceUnavailable, true, locales.OpdsNoLibrary()},
	} {
		if tt.code == http.StatusServiceUnavailable {
			a.libShared.Store(nil)
		}
		req := httptest.NewRequest(http.MethodGet, tt.address, nil)
		if tt.authorized {
			req.SetBasicAuth("reader", "pw")
		}
		w := httptest.NewRecorder()
		a.share.opds.ServeHTTP(w, req)
		if w.Code != tt.code || w.Header().Get("Content-Language") != "zh-Hans" || strings.TrimSpace(w.Body.String()) != tt.message {
			t.Errorf("expected localized %d %q, got %d %q", tt.code, tt.message, w.Code, w.Body.String())
		}
	}
}
