package readerhost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"dalibre/internal/readingstate"

	"github.com/egoist/mygo"
)

func TestSessionServesBookAssetsAndPersistsPosition(t *testing.T) {
	path := filepath.Join(t.TempDir(), "story.epub")
	if err := os.WriteFile(path, []byte("book bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	assets := fstest.MapFS{
		"index.html":        {Data: []byte("<!doctype html>")},
		"assets/reader.js":  {Data: []byte("export const reader = true")},
		"assets/secret.txt": {Data: []byte("asset that should not be served")},
	}
	positions := readingstate.NewStore(t.TempDir())
	t.Cleanup(func() { _ = positions.Close() })
	source := Source{
		Path: path, Format: "EPUB", Library: "library", BookID: 42,
		FontSize: 110, PageMode: "double", WritingMode: "vertical",
	}
	open := func() *Session {
		t.Helper()
		session, err := Open(t.Context(), source, assets, positions)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = session.Close() })
		return session
	}
	session := open()

	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/book.epub", nil)
	request.Header.Set("Range", "bytes=5-9")
	session.serve(response, request)
	if response.Code != http.StatusPartialContent || response.Body.String() != "bytes" {
		t.Fatalf("book range = %d %q", response.Code, response.Body.String())
	}

	response = call(t, session, http.MethodGet, "/assets/reader.js", "")
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Fatalf("reader module = %d %v", response.Code, response.Header())
	}
	if got := response.Header().Get("Content-Security-Policy"); !strings.Contains(got, "connect-src 'self'") {
		t.Fatalf("missing offline policy: %q", got)
	}
	response = call(t, session, http.MethodGet, "/assets/secret.txt", "")
	if response.Code != http.StatusNotFound {
		t.Fatalf("unrecognized asset type = %d", response.Code)
	}

	response = call(t, session, http.MethodPost, "/position", `{"locator":"epubcfi(/6/4)","fraction":0.4}`)
	if response.Code != http.StatusNoContent {
		t.Fatalf("save position = %d", response.Code)
	}
	response = call(t, open(), http.MethodGet, "/config.json", "")
	var config struct {
		Book        string
		Size        int64
		Position    readingstate.Position
		FontSize    int
		PageMode    string
		WritingMode string
	}
	if err := json.Unmarshal(response.Body.Bytes(), &config); err != nil {
		t.Fatal(err)
	}
	if config.Book != "book.epub" || config.Size != int64(len("book bytes")) || config.Position.Locator != "epubcfi(/6/4)" || config.Position.Fraction != 0.4 ||
		config.FontSize != 110 || config.PageMode != "double" || config.WritingMode != "vertical" {
		t.Fatalf("unexpected config: %+v", config)
	}
	for _, invalid := range []string{`null`, `{} {}`, `{"path":"C:/private"}`, strings.Repeat(" ", 33<<10)} {
		response = call(t, session, http.MethodPost, "/position", invalid)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("invalid position of length %d = %d", len(invalid), response.Code)
		}
	}
}

func TestRangesRefuseChangedBook(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large.epub")
	if err := os.WriteFile(path, []byte("first revision"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.Context(), Source{Path: path, Format: "EPUB"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	get := func() *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/book.epub", nil)
		req.Header.Set("Range", "bytes=0-4")
		s.serve(res, req)
		return res
	}
	if r := get(); r.Code != http.StatusPartialContent || r.Header().Get("Content-Range") != "bytes 0-4/14" || r.Body.String() != "first" {
		t.Fatal("wrong initial range", r.Code, r.Header(), r.Body.String())
	}
	if err := os.WriteFile(path, []byte("second revision"), 0600); err != nil {
		t.Fatal(err)
	}
	if r := get(); r.Code != http.StatusConflict || strings.Contains(r.Body.String(), "second") {
		t.Fatal("served a changed book", r.Code)
	}
}

func TestSessionRequiresOwningWebView(t *testing.T) {
	path := filepath.Join(t.TempDir(), "story.mobi")
	if err := os.WriteFile(path, []byte("book bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	session, err := Open(t.Context(), Source{Path: path, Format: "MOBI"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	startupURL, err := session.Attach(new(mygo.Page))
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, strings.Replace(startupURL, "/index.html", "/book.mobi", 1), nil)
	serve(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("request outside the owner WebView = %d", response.Code)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Attach(new(mygo.Page)); err == nil {
		t.Fatal("closed session reattached")
	}
}

func TestCanceledBookOpen(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if session, err := Open(ctx, Source{Path: "missing.epub", Format: "EPUB"}, nil, nil); session != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled open = %v, %v", session, err)
	}
}

func call(t *testing.T, session *Session, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	response := httptest.NewRecorder()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	session.serve(response, request)
	return response
}
