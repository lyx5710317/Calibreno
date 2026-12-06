package mcp

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dalibre/internal/calibre"
)

type failingImportRecorder struct{ *testHost }

func (h failingImportRecorder) ImportRecordWriter(*calibre.Library) func([]ImportRecordItem) error {
	return func([]ImportRecordItem) error {
		return errors.New("batch history unavailable")
	}
}

func TestAddBooksPreservesSuccessWhenHistoryCannotBeSaved(t *testing.T) {
	lib := testLibrary(t)
	client := connect(t, New(failingImportRecorder{&testHost{lib: lib}}, "test", true))
	path := filepath.Join(t.TempDir(), "Import history sample.txt")
	if err := os.WriteFile(path, []byte("sample"), 0o600); err != nil {
		t.Fatal(err)
	}
	var result addBooksOut
	if msg := call(t, client, "add_books", map[string]any{"paths": []string{path}}, &result); msg != "" {
		t.Fatal(msg)
	}
	if len(result.Added) != 1 || len(result.Failed) != 0 || len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "import history") {
		t.Fatalf("unexpected result: %+v", result)
	}
	if _, err := lib.Book(result.Added[0].ID); err != nil {
		t.Fatal(err)
	}
}
