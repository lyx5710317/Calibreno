package app

import (
	"crypto/rand"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/egoist/mygo"
)

const bookScheme = "dalibre-book"

// WebView2 maps the custom scheme onto an HTTP origin. Allowing 'self'
// keeps relative book assets working on that origin as well as in WebKit.
const bookCSP = "default-src 'self' " + bookScheme + ": data:; script-src 'none'; object-src 'none'; style-src 'self' " + bookScheme + ": 'unsafe-inline'; img-src 'self' " + bookScheme + ": data:; font-src 'self' " + bookScheme + ": data:"

type bookResourceSource func(name string) (data []byte, media string, found bool)

var bookResources = struct {
	sync.RWMutex
	sources map[string]bookResourceSource
	once    sync.Once
}{sources: make(map[string]bookResourceSource)}

// registerBookScheme must run before creating any WebView that loads a book.
func registerBookScheme() {
	bookResources.once.Do(func() { _ = mygo.Protocol.HandleFunc(bookScheme, serveBookFile) })
}

// registerBookResources gives each window an address for its book's files.
func registerBookResources(source bookResourceSource) string {
	token := strings.ToLower(rand.Text())
	bookResources.Lock()
	bookResources.sources[token] = source
	bookResources.Unlock()
	return token
}

func unregisterBookResources(token string) {
	bookResources.Lock()
	delete(bookResources.sources, token)
	bookResources.Unlock()
}

func bookResourceURL(token, name string) string {
	segs := strings.Split(name, "/")
	for i, segment := range segs {
		segs[i] = url.PathEscape(segment)
	}
	return bookScheme + "://" + token + "/" + strings.Join(segs, "/")
}

func serveBookFile(w http.ResponseWriter, r *http.Request) {
	bookResources.RLock()
	source := bookResources.sources[r.URL.Host]
	bookResources.RUnlock()
	if source == nil {
		http.NotFound(w, r)
		return
	}
	data, media, found := source(strings.TrimPrefix(r.URL.Path, "/"))
	if !found {
		http.NotFound(w, r)
		return
	}
	if strings.HasPrefix(media, "text/") || strings.HasSuffix(media, "xml") {
		media += "; charset=utf-8"
	}
	w.Header().Set("Content-Type", media)
	w.Header().Set("Content-Security-Policy", bookCSP)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(data)
}
