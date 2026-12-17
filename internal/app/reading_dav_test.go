package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingstate"
	"dalibre/internal/settings"
)

func readingDavServer(t *testing.T, mu *sync.Mutex, files map[string]string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		name := req.URL.Path
		user, pw, _ := req.BasicAuth()
		if !strings.HasPrefix(name, "/books/calibreno/") || user != "user" || pw != "secret" {
			w.WriteHeader(401)
			return
		}
		body, found := files[name]
		tag := fmt.Sprintf("\"%x\"", sha256.Sum256([]byte(body)))
		switch req.Method {
		case "MKCOL":
			w.WriteHeader(405)
		case "PROPFIND":
			w.WriteHeader(207)
			fmt.Fprintf(w, `<multistatus xmlns="DAV:"><response><href>%s</href><propstat><prop><resourcetype><collection/></resourcetype></prop><status>HTTP/1.1 200 OK</status></propstat></response></multistatus>`, name)
		case "GET":
			if !found {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("ETag", tag)
			io.WriteString(w, body)
		case "PUT":
			if found && req.Header.Get("If-Match") != tag || !found && req.Header.Get("If-None-Match") != "*" {
				w.WriteHeader(412)
				return
			}
			data, _ := io.ReadAll(req.Body)
			files[name] = string(data)
			w.WriteHeader(201)
		case "MOVE":
			dst, _ := url.Parse(req.Header.Get("Destination"))
			if _, exists := files[dst.Path]; exists || req.Header.Get("Overwrite") != "F" {
				w.WriteHeader(412)
				return
			}
			files[dst.Path] = body
			delete(files, name)
			w.WriteHeader(201)
		case "DELETE":
			delete(files, name)
			w.WriteHeader(204)
		default:
			t.Error(req.Method)
		}
	}))
}

func TestReadingDavFlow(t *testing.T) {
	var mu sync.Mutex
	files := map[string]string{}
	server := readingDavServer(t, &mu, files)
	defer server.Close()
	a := newTestApp(t)
	r := serviceReader(t, a)
	eval := r.evaluate
	r.evaluate = func(ctx context.Context, script string) (any, error) {
		if strings.Contains(script, ".locations(") {
			return `[{"title":"第五章 旅途","section":5},{"section":8}]`, nil
		}
		if strings.Contains(script, ".syncPosition(") {
			r.commands <- script
			return true, nil
		}
		return eval(ctx, script)
	}
	e := &a.readers.dav
	e.draft = settings.ReadingService{Endpoint: server.URL + "/books/", Account: "user", Local: true, Space: "个人书库"}
	e.password = "secret"
	a.openSettings(sectionDAV)
	tt := ui.NewTester(a.View, 1260, 810)
	tt.SetLocale("zh-Hans")
	tt.SetDark(true)
	tt.SetScale(1.25)
	tt.Frame()
	shot(t, tt, "webdav-settings")
	clickBatch(t, tt, locales.ReadingTest())
	if !e.verified {
		t.Fatal(e.message, tt.Texts())
	}
	clickBatch(t, tt, locales.ReadingEnable())
	if !a.connection(sectionDAV).Enabled || a.settings.WebDAV.Enabled {
		t.Fatal("expected session-only access")
	}
	key := r.session.PositionKey()
	local := readingstate.Position{Locator: "epubcfi(/6/4)", Fraction: 0.32}
	if err := a.readers.store.Save(key, local); err != nil {
		t.Fatal(err)
	}
	view := ui.NewTester(r.view, 850, 650)
	view.SetLocale("zh-Hans")
	view.SetDark(true)
	view.Frame()
	clickBatch(t, view, locales.ReadingDav())
	clickBatch(t, view, locales.ReadingSyncNow())
	if !view.HasText(locales.ReadingSynced()) {
		t.Fatal(view.Texts())
	}
	mu.Lock()
	for k, v := range files {
		if !strings.HasSuffix(k, ".json") || strings.Contains(v, "阅读样书") || strings.Contains(v, "book-uuid") {
			t.Error("unexpected object")
		}
		files[k] = strings.ReplaceAll(strings.ReplaceAll(v, "0.32", "0.71"), "epubcfi(/6/4)", "epubcfi(/6/8)")
		start := strings.Index(v, `"revision":"`) + len(`"revision":"`)
		files[k] = strings.Replace(files[k], v[start:start+32], strings.Repeat("b", 32), 1)
	}
	mu.Unlock()
	local.Fraction = 0.49
	r.state.Progress = &local.Fraction
	if err := a.readers.store.Save(key, local); err != nil {
		t.Fatal(err)
	}
	clickBatch(t, view, locales.ReadingSyncNow())
	if !view.HasText(locales.ReadingConflict()) {
		t.Fatal(view.Texts())
	}
	shot(t, view, "webdav-conflict")
	clickBatch(t, view, locales.ReadingLater())
	if p, _, _ := a.readers.store.Load(key); p != local {
		t.Fatal("deferral changed position")
	}
	clickBatch(t, view, locales.ReadingDav())
	clickBatch(t, view, locales.ReadingSyncNow())
	clickBatch(t, view, locales.ReadingUseCloud())
	if p, _, _ := a.readers.store.Load(key); p.Fraction != 0.71 {
		t.Fatal(view.Texts(), p)
	}
	select {
	case cmd := <-r.commands:
		if !strings.Contains(cmd, "epubcfi(/6/8)") {
			t.Fatal(cmd)
		}
	default:
		t.Fatal("no navigation")
	}
}
