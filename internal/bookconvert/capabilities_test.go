package bookconvert

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"dalibre/internal/edition"
)

func TestConversionCapabilities(t *testing.T) {
	e := Engine{Directory: t.TempDir()}
	if c := e.Capabilities(); c.Available() || len(c.Sources()) != 0 {
		t.Fatal("routes without any tools")
	}
	e.KindleCache = t.TempDir()
	if !Supported() {
		if e.Capabilities().Available() {
			t.Fatal("unsupported platform advertised conversion")
		}
		return
	}
	put := func(file, data string) string {
		t.Helper()
		path := filepath.Join(e.Directory, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	put("electron/electron.exe", "x")
	put("engine/main.js", "")
	c := e.Capabilities()
	if !slices.Equal(c.Sources(), []string{"EPUB"}) || !slices.Equal(c.OutputFormats("EPUB"), []string{"AZW3"}) {
		t.Fatal("standalone Kindle")
	}
	if entries, err := os.ReadDir(e.KindleCache); err != nil || len(entries) != 0 {
		t.Fatal("probe modified tool cache")
	}
	put("engine/main.js", "x")
	put("pdf-ocr/pdf-ocr.exe", "x")
	if edition.Lite {
		put("pdf-ocr/_internal/lib", "x")
		put("kindle-runtime/mobitool.exe", "x")
		c = e.Capabilities()
		if !slices.Equal(c.Sources(), []string{"EPUB"}) || !slices.Equal(c.OutputFormats("EPUB"), []string{"AZW3"}) || c.OCRInstalled() || c.Supports("PDF", "") {
			t.Fatal("leftover full runtime enabled in Lite")
		}
		req := Request{Input: "in.pdf", Output: "out.epub", PDFAI: &PDFAIConfig{Endpoint: "https://example.invalid/v1/chat/completions", Model: "fixture"}}
		if req.validate() == nil {
			t.Fatal("accepted PDF service in Lite")
		}
		e.KindleCache = ""
		if e.Capabilities().Available() {
			t.Fatal("worker advertised without Kindle tool")
		}
	} else {
		e.KindleCache = ""
		c = e.Capabilities()
		if !slices.Equal(c.Sources(), []string{"EPUB", "TXT", "FB2"}) || !slices.Equal(c.OutputFormats("EPUB"), []string{"PDF", "TXT", "EPUB"}) || c.Supports("PDF", "") {
			t.Fatal("incomplete worker dependencies")
		}
		put("pdf-ocr/_internal/lib", "x")
		put("kindle-runtime/mobitool.exe", "x")
		c = e.Capabilities()
		if !c.Supports("PDF", "") || !c.Supports("PDF", "MD") || !c.Supports("AZW3", "EPUB") || !c.Supports("MOBI", "EPUB") || c.Supports("MOBI", "") || c.Supports("TXT", "PDF") || c.Supports("EPUB", "AZW3") {
			t.Fatal("unexpected route matrix")
		}
		put("engine/main.js", "")
		if !c.Supports("TXT", "EPUB") || e.Capabilities().Available() {
			t.Fatal("snapshot mutated or not refreshed")
		}
	}
	input := put("source.txt", "text")
	output := filepath.Join(t.TempDir(), "book.epub")
	_, err := e.Convert(t.Context(), Request{Input: input, Output: output}, nil)
	if err == nil || !strings.Contains(err.Error(), "runtime is unavailable") {
		t.Fatalf("missing worker reached execution: %v", err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("unexpected output")
	}
}
