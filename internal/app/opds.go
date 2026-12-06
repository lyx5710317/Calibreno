package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/calibre"
	"dalibre/internal/opds"
	"dalibre/internal/plugin"
	"dalibre/internal/settings"
)

// OPDS (Figma "08 · OPDS & Settings"): catalogs the user adds
// show in the sidebar, where each opens a page browsing its feeds; ones
// that can search are Get books sources too. They are book sources written
// in Go (plugin.NewNative), so they reach the network through the same
// sandboxed client as plugins, and their books download like any source's.
// And the open library can be shared on the network as a catalog.

// catalogPrefix starts the plugin id of a catalog; plugin ids can't hold
// a colon, so the two never clash.
const catalogPrefix = "opds:"

const catalogRequestTimeout = 30 * time.Second

// secretStore keeps passwords; the system's credential store in the app,
// a map in tests.
type secretStore interface {
	Get(key string) (string, error)
	Set(key, value string) error
	Delete(key string) error
}

type systemSecrets struct{}

func (systemSecrets) Get(key string) (string, error) {
	b, err := mygo.Secrets.Get(key)
	return string(b), err
}
func (systemSecrets) Set(key, value string) error { return mygo.Secrets.Set(key, []byte(value)) }
func (systemSecrets) Delete(key string) error     { return mygo.Secrets.Delete(key) }

type memorySecrets map[string]string

func (m memorySecrets) Get(key string) (string, error) {
	v, ok := m[key]
	if !ok {
		return "", errors.New("not found")
	}
	return v, nil
}
func (m memorySecrets) Set(key, value string) error { m[key] = value; return nil }
func (m memorySecrets) Delete(key string) error     { delete(m, key); return nil }

func catalogSecret(id string) string { return "opds-catalog-" + id }

const shareSecret = "opds-share"

// catalogStatus is what checking a catalog found.
type catalogStatus struct {
	checking   bool
	err        error
	title      string // the root feed's title
	searchable bool
}

// statusText says how a catalog is, as its row shows it.
func (s *catalogStatus) text() (string, string) {
	switch {
	case s == nil || s.checking:
		return locales.OpdsChecking(), "muted"
	case s.err == nil:
		return locales.OpdsConnected(), "success"
	case errKind(s.err) == plugin.KindAuth:
		return locales.OpdsNeedsSignIn(), "warning"
	}
	return locales.OpdsCantReach(), "danger"
}

func errKind(err error) plugin.ErrorKind {
	var pe *plugin.Error
	if errors.As(err, &pe) {
		return pe.Kind
	}
	return ""
}

func catalogErrorText(err error) string {
	switch {
	case errors.Is(err, errCatalogAddress):
		return locales.OpdsAddressError()
	case errors.Is(err, opds.ErrNotOPDS):
		return locales.ErrorNotOPDS()
	case errors.Is(err, context.DeadlineExceeded):
		return locales.ErrorTimeout()
	case errors.Is(err, context.Canceled):
		return locales.ErrorCancelled()
	}
	switch errKind(err) {
	case plugin.KindTimeout:
		return locales.ErrorTimeout()
	case plugin.KindUnavailable:
		return locales.ErrorUnavailable()
	case plugin.KindRateLimited:
		return locales.ErrorRateLimit()
	case plugin.KindNotFound:
		return locales.ErrorMissing()
	case plugin.KindInvalid:
		return locales.ErrorInvalid()
	case plugin.KindPermission:
		return locales.ErrorPermission()
	}
	var networkErr net.Error
	if errors.As(err, &networkErr) {
		if networkErr.Timeout() {
			return locales.ErrorTimeout()
		}
		return locales.ErrorUnavailable()
	}
	return errText(err)
}

// newCatalogSource makes the book source of a catalog.
func newCatalogSource(cat *settings.Catalog, password string, transport http.RoundTripper) *plugin.Plugin {
	host := ""
	if u, err := url.Parse(cat.URL); err == nil {
		host = u.Host
	}
	m := &plugin.Manifest{
		ID: catalogPrefix + cat.ID, Name: cat.Name, Version: "1.0.0", API: plugin.APIVersion,
		Description:  locales.OpdsCatalogDescription(host),
		Capabilities: plugin.Capabilities{BookSource: &plugin.BookSource{}},
		// A catalog's files and covers may be anywhere it links to; it
		// reaches the local network only when the user said it is there.
		Permissions: plugin.Permissions{Hosts: []string{"*"}, LocalNetwork: cat.LocalNetwork},
	}
	user := cat.Username
	return plugin.NewNative(m, &opds.Source{Root: cat.URL}, plugin.Options{
		Transport: transport,
		Authorize: func(req *http.Request) {
			if !strings.EqualFold(req.URL.Host, host) {
				return
			}
			if lang := i18n.Locale(); lang != "" {
				req.Header.Set("Accept-Language", lang)
			}
			if user != "" {
				req.SetBasicAuth(user, password)
			}
		},
	})
}

// loadCatalogs makes the catalogs' sources from the settings, reading
// their passwords in the background, and checks each.
func (a *App) loadCatalogs() {
	a.catalogLoadGeneration++
	generation := a.catalogLoadGeneration
	cats := make([]settings.Catalog, 0, len(a.settings.OPDS.Catalogs))
	for _, c := range a.settings.OPDS.Catalogs {
		cats = append(cats, *c)
	}
	secrets, transport := a.secrets, a.pluginTransport
	a.run(func() {
		var out []*plugin.Plugin
		for i := range cats {
			pw := ""
			if cats[i].Username != "" && secrets != nil {
				pw, _ = secrets.Get(catalogSecret(cats[i].ID))
			}
			out = append(out, newCatalogSource(&cats[i], pw, transport))
		}
		a.post(func() {
			if a.catalogLoadGeneration != generation {
				return
			}
			a.catalogs = out
			if a.catalogStatus == nil {
				a.catalogStatus = map[string]*catalogStatus{}
			}
			for _, p := range out {
				a.checkCatalog(p)
			}
			id, visible := a.cp.id, a.page == pageCatalog
			reload := a.dirtyCatalogs[id]
			clear(a.dirtyCatalogs)
			if visible && a.catalogByID(id) == nil {
				a.page = pageLibrary
			}
			// Get books keeps no results of the old sources.
			a.setPlugins(a.plugins)
			if reload {
				// Replacing the feed map also discards late replies from the old source.
				a.cp = catalogPage{searchID: a.cp.searchID}
				if a.page == pageCatalog {
					a.openCatalog(id)
				}
			}
		})
	})
}

// checkCatalog reads a catalog's root feed: whether it answers, its
// title, and whether it can search.
func (a *App) checkCatalog(p *plugin.Plugin) {
	id := strings.TrimPrefix(p.Manifest.ID, catalogPrefix)
	st := &catalogStatus{checking: true}
	a.catalogStatus[id] = st
	src := p.Native().(*opds.Source)
	a.run(func() {
		ctx, cancel := context.WithTimeout(context.Background(), catalogRequestTimeout)
		defer cancel()
		f, err := opds.Fetch(ctx, p.Fetcher(), src.Root)
		searchable := false
		if err == nil {
			t, _ := src.SearchTemplate(ctx, p.Fetcher())
			searchable = t != ""
		}
		a.post(func() {
			if a.catalogStatus[id] != st {
				return
			}
			st.checking, st.err, st.searchable = false, err, searchable
			if f != nil {
				st.title = f.Title
			}
			// A newly detected search template makes this catalog available
			// to the current search, even if its check finished after the view opened.
			if searchable && !a.settings.OPDS.NotInGetBooks && a.page == pageGetBooks {
				a.openGetBooks()
			}
		})
	})
}

// catalogByID is the source of catalog id (its settings id).
func (a *App) catalogByID(id string) *plugin.Plugin {
	for _, p := range a.catalogs {
		if p.Manifest.ID == catalogPrefix+id {
			return p
		}
	}
	return nil
}

// newCatalogID makes an id for a new catalog.
func newCatalogID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// saveCatalog adds or changes a catalog, keeping its password in the
// credential store.
func (a *App) saveCatalog(cat settings.Catalog, password string) {
	if cat.ID == "" {
		cat.ID = newCatalogID()
		a.settings.OPDS.Catalogs = append(a.settings.OPDS.Catalogs, &cat)
	} else if old := a.settings.OPDS.Catalog(cat.ID); old != nil {
		*old = cat
	}
	a.saveSettings()
	secrets, id := a.secrets, cat.ID
	a.run(func() {
		var err error
		if secrets != nil {
			if cat.Username != "" && password != "" {
				err = secrets.Set(catalogSecret(id), password)
			} else if cat.Username == "" {
				secrets.Delete(catalogSecret(id))
			}
		}
		a.post(func() {
			if err != nil {
				a.toastError(errors.New(locales.OpdsKeychainError(presentError(err))))
			}
			if a.dirtyCatalogs == nil {
				a.dirtyCatalogs = make(map[string]bool)
			}
			a.dirtyCatalogs[id] = true
			a.loadCatalogs()
		})
	})
}

// removeCatalog forgets catalog id and its password.
func (a *App) removeCatalog(id string) {
	cats := a.settings.OPDS.Catalogs
	for i, c := range cats {
		if c.ID == id {
			a.settings.OPDS.Catalogs = append(cats[:i:i], cats[i+1:]...)
		}
	}
	a.saveSettings()
	if a.secrets != nil {
		secrets := a.secrets
		a.run(func() { secrets.Delete(catalogSecret(id)) })
	}
	delete(a.catalogStatus, id)
	a.loadCatalogs()
}

// ---- Probing an address before adding it

// catalogProbe is what checking an address in the Add catalog sheet
// found.
type catalogProbe struct {
	url        string
	checking   bool
	err        error
	title      string
	entries    int
	searchable bool
	local      bool
}

var errCatalogAddress = errors.New("invalid catalog address")

// probeCatalog reads the feed at rawURL as a catalog would, with the
// account given, to say what it is before it is added.
func (a *App) probeCatalog(rawURL, user, password string) *catalogProbe {
	pr := &catalogProbe{url: rawURL, checking: true}
	transport := a.pluginTransport
	a.run(func() {
		ctx, cancel := context.WithTimeout(context.Background(), catalogRequestTimeout)
		defer cancel()
		u, err := url.Parse(rawURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https" || u.Host == "") {
			err = errCatalogAddress
		}
		var f *opds.Feed
		local, searchable := false, false
		if err == nil {
			local = plugin.IsLocalHost(ctx, u.Hostname())
			p := newCatalogSource(&settings.Catalog{ID: "probe", Name: "probe", URL: rawURL, Username: user, LocalNetwork: local}, password, transport)
			f, err = opds.Fetch(ctx, p.Fetcher(), rawURL)
			if err == nil {
				searchable = opds.SearchTemplate(ctx, p.Fetcher(), f) != ""
			}
		}
		a.post(func() {
			pr.checking, pr.err, pr.local, pr.searchable = false, err, local, searchable
			if f != nil {
				pr.title, pr.entries = f.Title, len(f.Entries)
				if f.Total > 0 {
					pr.entries = f.Total
				}
			}
		})
	})
	return pr
}

// ---- The catalog page

// catalogPage is the page browsing a catalog: the feeds opened from its
// root, as a path the breadcrumb shows.
type catalogPage struct {
	id       string
	path     []crumb
	feeds    map[string]*feedState
	text     string // the search box
	locale   string // the language requested for the cached feeds
	native   bool
	searchID uint64
}

type crumb struct {
	title, url string
	nativeID   string
	query      string
}

// feedState is a feed being read, with the pages after its first.
type feedState struct {
	layout               catalogLayout
	loading, loadingMore bool
	err, moreErr         error
	feed                 *opds.Feed
	items                []catalogItem
	hasBooks             bool
	unsupported          bool
	next                 string
}

type catalogItem struct {
	entry  opds.Entry
	result plugin.Result
	nav    *opds.Link
}

// openCatalog shows catalog id's root feed.
func (a *App) openCatalog(id string) {
	p := a.catalogByID(id)
	if p == nil {
		return
	}
	src := p.Native().(*opds.Source)
	a.page = pageCatalog
	if a.cp.id != id || len(a.cp.path) == 0 || a.cp.path[0].url != src.Root || a.cp.path[0].title != p.Manifest.Name {
		a.cp = catalogPage{
			id: id, feeds: map[string]*feedState{}, path: []crumb{{title: p.Manifest.Name, url: src.Root}},
			locale: i18n.Locale(), searchID: a.cp.searchID,
		}
	} else {
		a.cp.path = a.cp.path[:1]
	}
	a.resetCatalogSelection()
	a.cp.text = ""
	a.loadFeed(a.cp.path[0].url, false)
}

// openFeed opens a feed under the one shown.
func (a *App) openFeed(cr crumb) {
	a.resetCatalogSelection()
	a.cp.path = append(a.cp.path, cr)
	a.loadFeed(cr.url, false)
}

func (a *App) backToFeed(i int) {
	a.resetCatalogSelection()
	a.cp.path = a.cp.path[:i+1]
	a.cp.text = a.cp.path[i].query
	a.loadFeed(a.cp.path[i].url, false)
}

// replaceFeed shows another view of the feed shown, as a facet.
func (a *App) replaceFeed(u string) {
	if n := len(a.cp.path); n > 0 && a.cp.path[n-1].url != u {
		a.resetCatalogSelection()
		a.cp.path[n-1].url = u
		a.loadFeed(u, false)
	}
}

func (a *App) resetCatalogSelection() {
	a.gb.selected = nil
	a.cp.searchID++
}

// catalogSearch searches the catalog shown for what the box holds.
func (a *App) catalogSearch() {
	text := strings.TrimSpace(a.cp.text)
	p := a.catalogByID(a.cp.id)
	if text == "" || p == nil || len(a.cp.path) == 0 {
		return
	}
	a.resetCatalogSelection()
	searchID := a.cp.searchID
	src := p.Native().(*opds.Source)
	a.run(func() {
		ctx, cancel := context.WithTimeout(context.Background(), catalogRequestTimeout)
		defer cancel()
		t, err := src.SearchTemplate(ctx, p.Fetcher())
		a.post(func() {
			if a.page != pageCatalog || a.catalogByID(a.cp.id) != p || a.cp.searchID != searchID || strings.TrimSpace(a.cp.text) != text || len(a.cp.path) == 0 {
				return
			}
			if err != nil || t == "" {
				a.toast("%s", locales.OpdsCantSearch(p.Manifest.Name))
				return
			}
			a.gb.selected = nil
			a.cp.path = append(a.cp.path[:1], crumb{query: text, url: opds.FillTemplate(t, text)})
			a.loadFeed(a.cp.path[1].url, false)
		})
	})
}

// refreshCatalogLocale drops stale feed text after the app changes language.
// The current path and filters still point to the same directories and books.
func (a *App) refreshCatalogLocale() {
	lang := i18n.Locale()
	if len(a.cp.path) == 0 || a.cp.locale == lang {
		return
	}
	a.cp.locale = lang
	a.cp.feeds = make(map[string]*feedState)
	a.resetCatalogSelection()
	a.loadFeed(a.cp.path[len(a.cp.path)-1].url, false)
}

// curFeed is the feed the page shows.
func (a *App) curFeed() *feedState {
	if len(a.cp.path) == 0 {
		return nil
	}
	return a.cp.feeds[a.cp.path[len(a.cp.path)-1].url]
}

// loadFeed reads the feed at u, unless it is read; more reads its next
// page.
func (a *App) loadFeed(u string, more bool) {
	p := a.catalogByID(a.cp.id)
	if p == nil {
		return
	}
	fs := a.cp.feeds[u]
	if fs == nil {
		fs = &feedState{}
		a.cp.feeds[u] = fs
	}
	target := u
	switch {
	case more:
		if fs.loadingMore || fs.next == "" {
			return
		}
		fs.loadingMore, target = true, fs.next
		fs.moreErr = nil
	case fs.loading || fs.feed != nil:
		return
	default:
		fs.loading, fs.err = true, nil
	}
	a.run(func() {
		ctx, cancel := context.WithTimeout(context.Background(), catalogRequestTimeout)
		defer cancel()
		f, err := opds.Fetch(ctx, p.Fetcher(), target)
		a.post(func() {
			if a.cp.feeds[u] != fs {
				return
			}
			fs.loading, fs.loadingMore = false, false
			if err != nil {
				if more {
					fs.moreErr = err
				} else {
					fs.err = err
				}
				return
			}
			if fs.feed == nil {
				fs.feed = f
				if u == p.Native().(*opds.Source).Root {
					a.cp.native = f.ID == "urn:dalibre:root"
				}
			}
			for _, entry := range f.Entries {
				if result, ok := opds.EntryResult(entry); ok {
					fs.items = append(fs.items, catalogItem{result: result})
					fs.hasBooks = true
				} else if nav := entry.Navigation(); nav != nil {
					fs.items = append(fs.items, catalogItem{entry: entry, nav: nav})
				} else {
					fs.unsupported = true
				}
			}
			fs.next = f.Next()
		})
	})
}

// retryFeed reads the feed shown again.
func (a *App) retryFeed() {
	if len(a.cp.path) == 0 {
		return
	}
	u := a.cp.path[len(a.cp.path)-1].url
	a.resetCatalogSelection()
	delete(a.cp.feeds, u)
	a.loadFeed(u, false)
}

// ---- Sharing the library

// shareState is the server sharing the library, while it runs.
type shareState struct {
	server   *http.Server
	opds     *opds.Server
	settings settings.Share
	ready    chan func() // stop function once startup has finished, or nil
	err      error
}

// applyShare starts, stops or restarts sharing to match the settings.
func (a *App) applyShare() {
	if cur := a.share; cur != nil && cur.settings == a.settings.OPDS.Share && cur.err == nil {
		return
	}
	a.restartShare()
}

func (a *App) restartShare() {
	sh, previous := a.settings.OPDS.Share, a.share
	if !sh.On && previous == nil {
		return
	}
	st := &shareState{settings: sh, ready: make(chan func(), 1)}
	a.share = st
	secrets := a.secrets
	a.run(func() {
		if previous != nil {
			if stop := <-previous.ready; stop != nil {
				stop()
			}
		}
		if !sh.On {
			st.ready <- nil
			return
		}
		port := sh.SharePort()
		user := ""
		if sh.Password {
			user = sh.Username
		}
		pw := ""
		if user != "" && secrets != nil {
			pw, _ = secrets.Get(shareSecret)
		}
		o := &opds.Server{Library: a.sharedLibrary, Title: Name, Username: user, Password: pw, Locale: i18n.Locale}
		if user != "" && pw == "" {
			// A username with no password would let anyone in; refuse all.
			o.Password = newCatalogID() + newCatalogID()
		}
		ln, err := net.Listen("tcp", ":"+strconv.Itoa(port))
		srv := &http.Server{Handler: o, ReadHeaderTimeout: 10 * time.Second}
		var stop func()
		if err == nil {
			go srv.Serve(ln)
			stop = func() {
				// Serve may not have registered the listener yet.
				ln.Close()
				srv.Close()
			}
		}
		st.ready <- stop
		a.post(func() {
			if a.share != st {
				return
			}
			if err != nil {
				st.err = errors.New(locales.OpdsSharePortError(strconv.Itoa(port), presentError(err)))
				return
			}
			st.server, st.opds = srv, o
		})
	})
}

// sharedLibrary is the library the server shares; it may run on any
// goroutine.
func (a *App) sharedLibrary() *calibre.Library { return a.libShared.Load() }

// shareAddress is the address readers add, on this computer's network.
func (a *App) shareAddress() string {
	if a.share == nil || a.share.server == nil {
		return ""
	}
	return fmt.Sprintf("http://%s:%d/opds", lanAddress(), a.share.settings.SharePort())
}

// lanAddress is this computer's address on the local network.
func lanAddress() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "localhost"
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, ad := range addrs {
			if ipn, ok := ad.(*net.IPNet); ok {
				if ip := ipn.IP.To4(); ip != nil && ip.IsPrivate() {
					return ip.String()
				}
			}
		}
	}
	return "localhost"
}
