//go:build !lite

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"dalibre/internal/batch"
	"dalibre/internal/plugin"
	"dalibre/internal/settings"
	"dalibre/internal/taskhistory"
)

func TestOPDSActivityTracksDesktopAndMCP(t *testing.T) {
	a := newTestApp(t)
	setTestActivityStore(t, a)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/book.txt" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte("a local fixture"))
	}))
	defer server.Close()
	p := newCatalogSource(&settings.Catalog{ID: "test", Name: "Fixture", URL: server.URL + "/feed", LocalNetwork: true}, "", nil)
	a.catalogs = []*plugin.Plugin{p}
	book := plugin.Result{ID: server.URL + "/signed?token=private", Title: "OPDS desktop",
		Formats: []plugin.Format{{Format: "TXT", URL: server.URL + "/book.txt"}}}
	a.downloadBook(p, book, "TXT")
	if len(a.downloads) != 1 || a.downloads[0].err != nil || a.downloads[0].bookID == 0 {
		t.Fatalf("desktop download: %#v", a.downloads)
	}
	book.ID, book.Title = "urn:fixture:mcp", "OPDS MCP"
	var guardCalls int
	if id, err := (mcpHost{a: a}).Download(context.Background(), a.lib, p, book, "TXT", func() error {
		guardCalls++
		return nil
	}); id == 0 || err != nil || guardCalls == 0 {
		t.Fatalf("MCP download: id=%d guards=%d err=%v", id, guardCalls, err)
	}
	jobs, err := a.loadTaskHistory(a.lib, batch.LibraryKey(a.lib))
	if err != nil || len(jobs) != 2 || jobs[0].Origin != "mcp" || jobs[1].Origin != "desktop" {
		t.Fatalf("job history: %#v, %v", jobs, err)
	}
	for _, job := range jobs {
		item := job.Items[0]
		if item.State != taskhistory.Confirmed || item.Activity.Phase != "imported" || item.BookID == 0 ||
			item.BookUUID == "" || item.Fingerprint == "" || len(item.Activity.Key) != 64 {
			t.Fatalf("unverified or sensitive record: %#v %#v", item, item.Activity)
		}
	}
}
