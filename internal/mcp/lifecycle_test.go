package mcp

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCloseRemovesLastPluginTestOutput(t *testing.T) {
	h := &testHost{lib: testLibrary(t)}
	server := New(h, "test", true)
	t.Cleanup(server.Close)
	client := connect(t, server)
	dir := t.TempDir()
	const manifest = `{"id":"test.fileoutput","name":"File output","version":"1.0.0","api":1,"capabilities":{"fileType":{"title":"Test output"}}}`
	for name, contents := range map[string]string{"plugin.json": manifest, "main.js": `export function process(file) { return file.path }`} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if msg := call(t, client, "add_plugin", map[string]any{"path": dir}, nil); msg != "" {
		t.Fatal(msg)
	}
	p := h.added["test.fileoutput"]
	t.Cleanup(p.Close)
	src := filepath.Join(t.TempDir(), "fixture.epub")
	if err := os.WriteFile(src, []byte("book"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out struct {
		OK     bool          `json:"ok"`
		Result processedFile `json:"result"`
	}
	if msg := call(t, client, "test_plugin", map[string]any{"id": "test.fileoutput", "call": "process", "file": src}, &out); msg != "" || !out.OK {
		t.Fatalf("file processing: %+v, %s", out, msg)
	}
	if _, err := os.Stat(out.Result.File); err != nil {
		t.Fatalf("test output missing before shutdown: %v", err)
	}
	server.Close()
	if _, err := os.Stat(out.Result.File); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary test output remains after shutdown: %v", err)
	}
	server.SetAllowChanges(true)
	if server.allowsChanges() {
		t.Fatal("a closed server accepted changes again")
	}
}
