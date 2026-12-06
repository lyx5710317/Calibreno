package app

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/settings"
)

func TestOPDSBookViewsPreserveBrowsing(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "en" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })

	const (
		firstTitle  = "Remote Atlas"
		secondTitle = "Remote Atlas Volume Two"
		firstAuthor = "Remote Author"
		section     = "More Atlases"
	)
	var feeds, pdfs atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var content string
		switch r.URL.Path {
		case "/opds":
			content = `<link rel="search" type="application/atom+xml" href="/search?q={searchTerms}&amp;format=EPUB&amp;status=reading"/>
<entry><id>urn:dalibre:authors</id><title>By author</title><link rel="subsection" href="/authors"/></entry>`
		case "/search":
			if q := r.URL.Query(); q.Get("q") != "Atlas" || q.Get("format") != "EPUB" || q.Get("status") != "reading" {
				t.Errorf("search lost its query or filters: %v", q)
			}
			if r.URL.Query().Get("page") == "2" {
				content = `<entry><id>volume-two</id><title>` + secondTitle + `</title><link rel="http://opds-spec.org/acquisition" type="application/epub+zip" href="/volume-two.epub"/></entry>`
			} else {
				content = `<link rel="next" href="/search?q=Atlas&amp;format=EPUB&amp;status=reading&amp;page=2"/>
<link rel="http://opds-spec.org/facet" opds:facetGroup="Format" opds:activeFacet="true" title="EPUB" href="/search?q=Atlas&amp;format=EPUB&amp;status=reading"/>
<entry><id>volume-one</id><title>` + firstTitle + `</title><author><name>` + firstAuthor + `</name></author>
<category scheme="urn:calibreno:book-status" term="reading" label="Reading"/>
<link rel="http://opds-spec.org/acquisition" type="application/epub+zip" href="/volume-one.epub"/>
<link rel="http://opds-spec.org/acquisition" type="application/pdf" href="/volume-one.pdf"/></entry>
<entry><id>more</id><title>` + section + `</title><link rel="subsection" href="/more"/></entry>`
			}
		case "/volume-one.pdf":
			pdfs.Add(1)
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = io.WriteString(w, "%PDF-1.4\n%%EOF\n")
			return
		default:
			http.NotFound(w, r)
			return
		}
		feeds.Add(1)
		_, _ = io.WriteString(w, `<feed xmlns="http://www.w3.org/2005/Atom" xmlns:opds="http://opds-spec.org/2010/catalog"><id>urn:dalibre:root</id><title>Shared Library</title>`+content+`</feed>`)
	}))
	t.Cleanup(server.Close)

	a := newTestApp(t)
	path := filepath.Join(t.TempDir(), "settings.json")
	a.settings = settings.Load(path)
	a.settings.SetBookView(settings.BookViewCover)
	a.settings.HideDetail = true
	a.settings.OPDS.Catalogs = []*settings.Catalog{{ID: "shared", Name: "Shared Library", URL: server.URL + "/opds", LocalNetwork: true}}
	a.loadCatalogs()
	a.openCatalog("shared")
	view := ui.NewTester(a.View, 1440, 900)
	view.SetLocale("en")
	view.Frame()
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatalf("click %q: %v; visible: %q", label, err, view.Texts())
		}
		view.Frame()
	}
	switchTo := func(label string, mode settings.BookView) {
		t.Helper()
		click(label)
		saved := settings.Load(path)
		if a.settings.OPDS.BookView() != mode || saved.OPDS.BookView() != mode ||
			a.settings.BookView() != settings.BookViewCover || saved.BookView() != settings.BookViewCover {
			t.Fatalf("%s selection did not save the independent OPDS layout: in memory %q, saved %q, library %q", label, a.settings.OPDS.BookView(), saved.OPDS.BookView(), saved.BookView())
		}
	}

	if _, ok := view.Find(locales.MainViewGrid()); ok || !view.HasText("By author") {
		t.Fatalf("navigation-only directory has a view switcher or lost its category: %q", view.Texts())
	}
	a.cp.text = "Atlas"
	a.catalogSearch()
	view.Frame()
	if a.settings.OPDS.BookView() != settings.BookViewList || !view.HasText(locales.GetBooksGetFormat("EPUB")) {
		t.Fatalf("remote books must start in the existing list: %q", view.Texts())
	}
	click(locales.CatalogNextPage())
	fs, requests := a.curFeed(), feeds.Load()
	if fs == nil || len(fs.items) != 3 {
		t.Fatalf("pagination did not retain the book and linked section from the first page: %+v", fs)
	}

	switchTo(locales.MainViewGrid(), settings.BookViewGrid)
	grid, gridFound := view.Find(firstTitle)
	nav, navFound := view.Find(section)
	second, secondFound := view.Find(secondTitle)
	if !gridFound || !navFound || !secondFound || !view.HasText(firstAuthor) || !view.HasText(locales.BookStatusReading()) {
		t.Fatalf("grid lost book details, the second page or linked section: %q", view.Texts())
	}
	if !(grid.Y < nav.Y && nav.Y < second.Y) {
		t.Fatalf("grid reordered the mixed feed: first at %v, section at %v, second at %v", grid.Y, nav.Y, second.Y)
	}
	switchTo(locales.MainViewCover(), settings.BookViewCover)
	cover, coverFound := view.AccessByRole(ui.RoleButton, firstTitle)
	if !coverFound || cover.Bounds.W >= grid.W || slices.Contains(view.Texts(), firstAuthor) {
		t.Fatalf("cover mode must have a compact accessible cover, got grid %v, cover %v, visible %q", grid, cover, view.Texts())
	}
	click(firstTitle)
	selected := a.gb.selected
	if selected == nil || selected.result.ID != "volume-one" {
		t.Fatalf("cover click selected %+v", selected)
	}

	click(locales.GetBooksDetailsTooltip())
	pdf, ok := view.AccessByRole(ui.RoleRadio, "PDF")
	if !ok {
		t.Fatalf("selected book has no PDF choice in details: %q", view.Texts())
	}
	view.ClickAt(pdf.Bounds.X+pdf.Bounds.W/2, pdf.Bounds.Y+pdf.Bounds.H/2)
	view.SetSize(1040, 900)
	view.Frame()
	switchTo(locales.MainViewGrid(), settings.BookViewGrid)
	if selectedCard, ok := view.AccessByRole(ui.RoleButton, firstTitle); !ok || !selectedCard.Checked {
		t.Fatal("grid did not mark the book selected in cover mode")
	}
	switchTo(locales.MainViewList(), settings.BookViewList)
	if a.curFeed() != fs || len(fs.items) != 3 || a.cp.text != "Atlas" || a.gb.selected != selected ||
		a.gbFormat(selected.source, selected.result) != "PDF" || feeds.Load() != requests {
		t.Fatal("switching layouts reset results, the query, selected book, chosen format or refetched the feed")
	}
	if !view.HasText(locales.GetBooksGetFormat("PDF")) {
		t.Fatalf("returning to list lost the selected format's shortcut: %q", view.Texts())
	}

	switchTo(locales.MainViewCover(), settings.BookViewCover)
	click(locales.GetBooksDetailsTooltip())
	if err := view.RightClick(firstTitle); err != nil {
		t.Fatal(err)
	}
	getPDF := locales.GetBooksGetFormat("PDF")
	if options := view.Menu(); !slices.Contains(options, getPDF) {
		t.Fatalf("cover download options with details hidden: %q", options)
	}
	click(getPDF)
	if len(a.downloads) != 1 || !a.downloads[0].finished || a.downloads[0].err != nil || pdfs.Load() != 1 {
		t.Fatalf("PDF download did not complete from the cover: %d requests, %+v", pdfs.Load(), a.downloads)
	}
}

func TestOPDSBookViewsLoadCoversOnDemand(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "en" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })

	const books = 120
	var feed strings.Builder
	feed.WriteString(`<feed xmlns="http://www.w3.org/2005/Atom"><id>urn:dalibre:root</id><title>Shared Library</title>`)
	for i := range books {
		fmt.Fprintf(&feed, `<entry><id>book-%d</id><title>Atlas %d</title>
<link rel="http://opds-spec.org/image/thumbnail" href="/covers/%d.jpg"/>
<link rel="http://opds-spec.org/acquisition" type="application/epub+zip" href="/books/%d.epub"/></entry>`, i, i, i, i)
	}
	feed.WriteString("</feed>")
	body := feed.String()
	jpeg := testCoverJPEG(t, 24, 36)
	var mu sync.Mutex
	requests := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/opds":
			_, _ = io.WriteString(w, body)
		case strings.HasPrefix(r.URL.Path, "/covers/"):
			mu.Lock()
			requests[r.URL.Path]++
			mu.Unlock()
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(jpeg)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	a := newTestApp(t)
	a.settings = settings.Load(filepath.Join(t.TempDir(), "settings.json"))
	a.settings.HideDetail = true
	a.settings.OPDS.SetBookView(settings.BookViewCover)
	a.settings.OPDS.Catalogs = []*settings.Catalog{{ID: "shared", Name: "Shared Library", URL: server.URL + "/opds", LocalNetwork: true}}
	a.loadCatalogs()
	a.openCatalog("shared")
	view := ui.NewTester(a.View, 1040, 700)
	view.SetLocale("en")
	view.Frame()

	mu.Lock()
	initial := len(requests)
	mu.Unlock()
	if initial == 0 || initial >= books {
		t.Fatalf("initial viewport requested %d of %d covers, want a visible subset", initial, books)
	}
	for _, label := range []string{locales.MainViewGrid(), locales.MainViewCover()} {
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		view.Frame()
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) >= books {
		t.Fatalf("switching views requested all %d covers", books)
	}
	for path, count := range requests {
		if count != 1 {
			t.Errorf("switching views requested the same cover %s %d times", path, count)
		}
	}
}

func TestEditingOPDSCatalogRefreshesActiveFeed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, password, _ := r.BasicAuth()
		var title string
		switch {
		case r.URL.Path == "/new":
			title = "New address"
		case password == "second":
			title = "Second account feed"
		default:
			title = "First account feed"
		}
		_, _ = fmt.Fprintf(w, `<feed xmlns="http://www.w3.org/2005/Atom"><id>urn:dalibre:root</id>
<title>Shared Library</title><entry><id>atlas</id><title>%s</title>
<link rel="http://opds-spec.org/acquisition" type="application/epub+zip" href="/atlas.epub"/></entry></feed>`, title)
	}))
	defer server.Close()

	a := newTestApp(t)
	a.settings = settings.Load(filepath.Join(t.TempDir(), "settings.json"))
	a.settings.OPDS.SetBookView(settings.BookViewGrid)
	catalog := settings.Catalog{ID: "shared", Name: "Shared Library", URL: server.URL + "/opds", Username: "reader", LocalNetwork: true}
	a.secrets = memorySecrets{catalogSecret(catalog.ID): "first"}
	a.settings.OPDS.Catalogs = []*settings.Catalog{&catalog}
	a.loadCatalogs()
	a.openCatalog(catalog.ID)
	view := ui.NewTester(a.View, 1440, 900)
	view.Frame()
	if !view.HasText("First account feed") {
		t.Fatalf("initial catalog: %q", view.Texts())
	}

	oldRun := a.run
	var pending []func()
	a.run = func(fn func()) { pending = append(pending, fn) }
	a.retryFeed()
	a.run = oldRun
	a.saveCatalog(catalog, "second")
	for _, fn := range pending {
		fn()
	}
	view.Frame()
	if !view.HasText("Second account feed") || view.HasText("First account feed") ||
		a.settings.OPDS.BookView() != settings.BookViewGrid {
		t.Fatalf("saving credentials kept old books or reset the view: %q", view.Texts())
	}

	a.page = pageLibrary
	catalog.URL = server.URL + "/new"
	a.saveCatalog(catalog, "")
	if a.page != pageLibrary {
		t.Fatal("saving a catalog address took over the current library page")
	}
	a.openCatalog(catalog.ID)
	view.Frame()
	if !view.HasText("New address") || view.HasText("Second account feed") {
		t.Fatalf("edited catalog still has its old feed: %q", view.Texts())
	}
}
