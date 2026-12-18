package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"dalibre/internal/plugin"
)

// The Get books page searches the OPDS catalogs the user added and
// imports their books into the library.

// allSources is the source picker's "All sources".
const allSources = "*"

// allPreview is how many results each source shows in All sources.
const allPreview = 3

type page int

const (
	pageLibrary page = iota
	pageGetBooks
	pageCatalog // an OPDS catalog's feeds
	pageDevice  // a reader plugged in: its library (devices.go)
	pageBatch   // import work and its durable review queue
)

type getBooksState struct {
	source   string // an OPDS source id, or allSources
	text     string // the search box
	query    string // the last submitted search
	lists    map[listKey]*resultList
	selected *resultRef
	format   map[resultKey]string // the format chosen in the detail panel
	covers   map[string]*remoteCover
	focus    ui.Handle
}

type listKey struct{ source, text string }

type resultList struct {
	items   []plugin.Result
	page    int
	cursor  string
	hasMore bool
	loading bool
	err     error
}

type resultKey struct{ source, id string }

type resultRef struct {
	source string
	result plugin.Result
}

type remoteCover struct {
	loading bool
	bmp     *ui.Bitmap
	// data and size are the image file and its pixels, kept by Fetch
	// metadata, which may save it as the book's cover.
	data []byte
	size image.Point
}

func newGetBooks() getBooksState {
	return getBooksState{
		lists:  map[listKey]*resultList{},
		format: map[resultKey]string{},
		covers: map[string]*remoteCover{},
	}
}

// pluginByID is the loaded plugin with id.
func (a *App) pluginByID(id string) *plugin.Plugin {
	for _, p := range a.plugins {
		if p.Manifest.ID == id {
			return p
		}
	}
	for _, p := range a.catalogs {
		if p.Manifest.ID == id {
			return p
		}
	}
	return nil
}

// openGetBooks shows the Get books page, on the source used last.
func (a *App) openGetBooks() {
	g := &a.gb
	if a.page != pageGetBooks || g.source != allSources && a.gbSource(g.source) == nil {
		g.selected = nil
	}
	a.page = pageGetBooks
	if g.source != allSources && a.gbSource(g.source) == nil {
		g.source = a.settings.GetBooksSource
		if g.source != allSources && a.gbSource(g.source) == nil {
			g.source = ""
			if s := a.sources(); len(s) > 0 {
				g.source = s[0].Manifest.ID
			}
		}
	}
	a.gbRefresh()
}

// gbSetSource picks the source to search.
func (a *App) gbSetSource(id string) {
	g := &a.gb
	g.source, g.selected = id, nil
	a.settings.GetBooksSource = id
	a.saveSettings()
	a.gbRefresh()
}

// gbSearch searches the source picked for what the search box holds.
func (a *App) gbSearch() {
	g := &a.gb
	g.query, g.selected = strings.TrimSpace(g.text), nil
	a.gbRefresh()
}

func (a *App) gbRefresh() {
	if a.gb.query != "" {
		for _, p := range a.gbSources() {
			a.gbLoad(p, false)
		}
	}
}

// gbSources are the sources the page shows: the one picked, or all.
func (a *App) gbSources() []*plugin.Plugin {
	if a.gb.source == allSources {
		return a.sources()
	}
	if p := a.gbSource(a.gb.source); p != nil {
		return []*plugin.Plugin{p}
	}
	return nil
}

// gbSource looks up a catalog currently available to Get books.
func (a *App) gbSource(id string) *plugin.Plugin {
	for _, p := range a.sources() {
		if p.Manifest.ID == id {
			return p
		}
	}
	return nil
}

func (a *App) gbKey(p *plugin.Plugin) listKey {
	return listKey{source: p.Manifest.ID, text: a.gb.query}
}

func (a *App) gbList(p *plugin.Plugin) *resultList {
	return a.gb.lists[a.gbKey(p)]
}

func (a *App) gbLoad(p *plugin.Plugin, more bool) {
	k := a.gbKey(p)
	l := a.gb.lists[k]
	if l == nil {
		l = &resultList{}
		a.gb.lists[k] = l
	}
	switch {
	case l.loading:
		return
	case more && !l.hasMore:
		return
	case !more && (l.page > 0 || l.err != nil):
		return // loaded, or failed: gbRetry asks again
	}
	l.loading, l.err = true, nil
	q := plugin.Query{Text: k.text, Page: l.page + 1, Cursor: l.cursor}
	a.run(func() {
		ctx, cancel := context.WithTimeout(context.Background(), catalogRequestTimeout)
		defer cancel()
		pg, err := p.Search(ctx, q)
		a.post(func() {
			l.loading = false
			if err != nil {
				l.err = err
				return
			}
			l.page = q.Page
			// A source paging by number may return books already shown.
			seen := map[string]bool{}
			for _, r := range l.items {
				seen[r.ID] = true
			}
			for _, r := range pg.Items {
				if !seen[r.ID] {
					seen[r.ID] = true
					l.items = append(l.items, r)
				}
			}
			l.cursor, l.hasMore = pg.Cursor, pg.HasMore
		})
	})
}

// gbRetry retries the failed page, keeping results already shown.
func (a *App) gbRetry(p *plugin.Plugin) {
	if l := a.gbList(p); l != nil {
		if l.loading {
			return
		}
		if l.page > 0 {
			a.gbLoad(p, true)
			return
		}
		delete(a.gb.lists, a.gbKey(p))
	}
	a.gbLoad(p, false)
}

// OPDS entries contain their own details and acquisition links. Keep the
// selected entry with its page instead of caching it by book ID across feeds.
func (a *App) gbSelect(source string, r plugin.Result) {
	a.gb.selected = &resultRef{source: source, result: r}
}

// currentResult resolves actions against the visible feed or submitted
// search. A menu callback can outlive the page that created it.
func (a *App) currentResult(p *plugin.Plugin, id string) (plugin.Result, bool) {
	switch a.page {
	case pageCatalog:
		if fs := a.curFeed(); fs != nil && a.catalogByID(a.cp.id) == p {
			for _, item := range fs.items {
				if item.nav == nil && item.result.ID == id {
					return item.result, true
				}
			}
		}
	case pageGetBooks:
		if a.gb.query == "" || a.gbSource(p.Manifest.ID) != p || (a.gb.source != allSources && a.gb.source != p.Manifest.ID) {
			break
		}
		if l := a.gbList(p); l != nil {
			items := l.items
			if a.gb.source == allSources {
				if l.err != nil {
					break
				}
				items = items[:min(len(items), allPreview)]
			}
			for _, item := range items {
				if item.ID == id {
					return item, true
				}
			}
		}
	}
	return plugin.Result{}, false
}

// inLibrary is the book in the library that r is, by identifier: the
// source's own id or an ISBN. 0 when none.
func (a *App) inLibrary(r plugin.Result) int64 {
	for k, v := range r.Identifiers {
		if id := a.idIndex[strings.ToLower(k)+":"+strings.ToLower(v)]; id != 0 && a.byID[id] != nil {
			return id
		}
	}
	return 0
}

// downloadOf is the download of r in progress or failed last, if any.
func (a *App) downloadOf(source string, r plugin.Result) *download {
	for i := len(a.downloads) - 1; i >= 0; i-- {
		d := a.downloads[i]
		if d.plugin.Manifest.ID == source && d.result.ID == r.ID {
			return d
		}
	}
	return nil
}

// resultCover is r's cover image, nil while it loads or when there is
// none. Covers come through the plugin, from its own hosts.
func (a *App) resultCover(source string, r plugin.Result) *ui.Bitmap {
	if r.Cover == "" {
		return nil
	}
	rc := a.gb.covers[r.Cover]
	if rc != nil {
		return rc.bmp
	}
	p := a.pluginByID(source)
	if p == nil {
		return nil
	}
	rc = &remoteCover{loading: true}
	a.gb.covers[r.Cover] = rc
	a.run(func() {
		coverSlots <- struct{}{}
		data, err := p.Cover(context.Background(), r)
		<-coverSlots
		var bmp *ui.Bitmap
		if err == nil && len(data) > 0 {
			if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
				bmp = ui.NewBitmap(img)
			}
		}
		a.post(func() { rc.loading, rc.bmp = false, bmp })
	})
	return nil
}

// coverSlots bounds the covers fetched at once, to be polite to sources.
var coverSlots = make(chan struct{}, 4)

// sourceState says whether p can be searched: "" when it can, else why
// not, as the error kind that decides what the page offers.
func sourceState(err error) plugin.ErrorKind {
	var pe *plugin.Error
	if errors.As(err, &pe) {
		return pe.Kind
	}
	if err != nil {
		return plugin.KindUnavailable
	}
	return ""
}

// openURL opens a web page in the user's browser.
func openURL(url string) {
	go mygo.Shell.OpenExternal(url)
}
