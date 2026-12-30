//go:build !lite

package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"dalibre/internal/bookconvert"
	"dalibre/internal/calibre"
	"dalibre/internal/mcp"
)

func TestMCPConversionOptionsCheckInstalledRuntime(t *testing.T) {
	dir := t.TempDir()
	a := &App{conversionHome: t.TempDir(), conversionEngine: bookconvert.Engine{Directory: dir}}
	h := mcpHost{a}
	options, err := h.ConversionOptions(t.Context())
	if err != nil || options.Available || options.Reason == "" {
		t.Fatalf("no runtime: %+v, %v", options, err)
	}
	if !bookconvert.Supported() {
		return
	}
	for _, pair := range []struct{ folder, name string }{{"electron", "electron.exe"}, {"engine", "main.js"}} {
		if err := os.Mkdir(filepath.Join(dir, pair.folder), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, pair.folder, pair.name), []byte{1}, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	options, err = h.ConversionOptions(t.Context())
	if err != nil || !options.Available || !slices.Equal(options.Routes["EPUB"], []string{"PDF", "TXT"}) ||
		len(options.Routes["PDF"]) != 0 || len(options.Routes["MOBI"]) != 0 {
		t.Fatalf("partial runtime: %+v, %v", options, err)
	}
}

func TestMCPConversionPreservesSourceAndExistingFormat(t *testing.T) {
	engine := conversionTestEngine(t)
	a := newTestApp(t)
	a.conversionHome, a.conversionEngine = t.TempDir(), engine
	h := mcpHost{a}
	file := filepath.Join(t.TempDir(), "source.txt")
	input := []byte("Calibreno native conversion. This source should remain unchanged.")
	if err := os.WriteFile(file, input, 0o600); err != nil {
		t.Fatal(err)
	}
	id, err := a.lib.AddBook(calibre.NewBook{File: file, Metadata: calibre.Metadata{Title: "MCP source"}})
	if err != nil {
		t.Fatal(err)
	}
	req := mcp.ConversionRequest{LibraryID: "previous-library", BookID: id, From: "TXT", To: "EPUB"}
	if _, err := h.ConvertBook(t.Context(), req, nil); err == nil || !strings.Contains(err.Error(), "library changed") {
		t.Fatalf("wrong library: %v", err)
	}
	req.LibraryID = a.libID
	a.settings.MCP.ReadOnly = true
	if _, err := h.ConvertBook(t.Context(), req, nil); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("read-only: %v", err)
	}
	a.settings.MCP.ReadOnly = false
	if _, err := h.ConvertBook(t.Context(), req, nil); err != nil {
		t.Fatal(err)
	}
	b := a.byID[id]
	if b == nil || !slices.Contains(b.Formats, "EPUB") || !slices.Contains(b.Formats, "TXT") || a.busy != "" || a.conversion != nil {
		t.Fatalf("loaded converted book: %+v, busy %q", b, a.busy)
	}
	d, err := a.lib.Details(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range d.Files {
		initial, err := os.ReadFile(f.Path)
		if err != nil || len(initial) == 0 || f.Format == "TXT" && !slices.Equal(initial, input) {
			t.Fatalf("%s bytes after conversion: %q, %v", f.Format, initial, err)
		}
		if _, err := h.ConvertBook(t.Context(), req, nil); err == nil || !strings.Contains(err.Error(), "already has EPUB") {
			t.Fatalf("existing target: %v", err)
		}
		after, err := os.ReadFile(f.Path)
		if err != nil || !slices.Equal(initial, after) {
			t.Fatalf("rejected conversion changed %s, %v", f.Format, err)
		}
	}
}

func TestMCPConversionPDFPreviewAndResume(t *testing.T) {
	engine := conversionTestEngine(t)
	a := newTestApp(t)
	a.conversionHome, a.conversionEngine = t.TempDir(), engine
	h := mcpHost{a}
	file := samplePDF(t, t.TempDir(), "mcp", "Calibreno PDF preview text")
	id, err := a.lib.AddBook(calibre.NewBook{File: file, Metadata: calibre.Metadata{Title: "MCP PDF"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	server := mcp.New(h, "test", true)
	defer server.SetAllowChanges(false)
	st, ct := sdk.NewInMemoryTransports()
	if _, err := server.MCP().Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	client, err := sdk.NewClient(&sdk.Implementation{Name: "test-agent"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	type job struct {
		ID     string             `json:"job_id"`
		State  string             `json:"state"`
		Result bookconvert.Result `json:"result"`
		Error  string             `json:"error"`
	}
	call := func(name string, args any) job {
		t.Helper()
		res, err := client.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("%s: %+v, %v", name, res, err)
		}
		data, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var state job
		if err := json.Unmarshal(data, &state); err != nil {
			t.Fatal(err)
		}
		return state
	}
	convert := func(req mcp.ConversionRequest) bookconvert.Result {
		t.Helper()
		state := call("convert_book", req)
		if state.ID == "" {
			t.Fatal("conversion did not return a job ID")
		}
		for {
			state = call("get_conversion_job", map[string]string{"job_id": state.ID})
			switch state.State {
			case "succeeded":
				return state.Result
			case "queued", "running":
				time.Sleep(20 * time.Millisecond)
			default:
				t.Fatalf("conversion: %+v", state)
			}
		}
	}
	req := mcp.ConversionRequest{LibraryID: a.libID, BookID: id, From: "PDF", To: "EPUB", Pages: []int{1}}
	pages := convert(req)
	if !slices.Equal(pages.Saved, []int{1}) {
		t.Fatalf("PDF preview: %+v", pages)
	}
	book, err := a.lib.Book(id)
	if err != nil || slices.Contains(book.Formats, "EPUB") {
		t.Fatalf("preview unexpectedly added an EPUB: %+v, %v", book, err)
	}
	req.Pages = nil
	convert(req)
	if b := a.byID[id]; b == nil || !slices.Contains(b.Formats, "EPUB") || !slices.Contains(b.Formats, "PDF") {
		t.Fatalf("the finished preview wasn't used to add an EPUB: %+v", b)
	}
}
