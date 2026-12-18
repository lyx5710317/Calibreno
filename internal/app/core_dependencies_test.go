package app

import (
	"go/parser"
	"go/token"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// Guard the complete build graph of the neutral packages. The full app still
// wires optional providers, so check its shared files at their import boundary.
func TestCoreImportBoundaries(t *testing.T) {
	check := func(from, path string) {
		t.Helper()
		for _, blocked := range []string{
			"dalibre/internal/readingai", "dalibre/internal/pdfai", "dalibre/internal/aimemory",
			"dalibre/internal/mcp", "github.com/modelcontextprotocol/go-sdk",
		} {
			if path == blocked || strings.HasPrefix(path, blocked+"/") {
				t.Errorf("%s depends on %s", from, path)
			}
		}
	}
	cmd := exec.CommandContext(t.Context(), "go", "list", "-deps",
		"../readingtext", "../readerengine", "../readerhost", "../readingstate",
		"../readingservice", "../readingsync", "../webdav", "../plugin")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("list core dependencies: %v\n%s", err, out)
	}
	for _, path := range strings.Fields(string(out)) {
		check("core", path)
	}
	for _, name := range []string{
		"reader_notes.go", "view_reader_notes.go",
		"main_thread.go", "reader_tools.go", "reader_dav.go", "view_reader_tools.go", "view_reader_dav.go",
		"reading_services.go", "activity_history.go", "view_plugins.go", "conversion.go", "diagnostics.go",
	} {
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range f.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			check(name, path)
		}
	}
}
