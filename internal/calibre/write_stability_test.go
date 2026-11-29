package calibre

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFailedMetadataRenameKeepsOriginalBookFolder(t *testing.T) {
	lib, err := Create(filepath.Join(t.TempDir(), "Library"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lib.Close() })
	in := filepath.Join(t.TempDir(), "source.epub")
	content := "original book bytes"
	if err := os.WriteFile(in, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	id, err := lib.AddBook(NewBook{
		File: in, Metadata: Metadata{Title: "Old title", Authors: []string{"Old author"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	before, err := lib.Book(id)
	if err != nil {
		t.Fatal(err)
	}
	details, err := lib.Details(before)
	if err != nil || len(details.Files) != 1 {
		t.Fatalf("book file: %+v, %v", details, err)
	}
	newTitle, newAuthor := "New title", "New author"
	// The author folder can move, but the new format name conflicts with
	// an existing directory inside that book folder.
	blockedName := BookFileName(newTitle, newAuthor, false) + ".epub"
	if err := os.Mkdir(filepath.Join(lib.Dir(before), blockedName), 0o700); err != nil {
		t.Fatal(err)
	}
	m := before.Metadata(details)
	m.Title, m.Authors, m.AuthorSort = newTitle, []string{newAuthor}, ""
	if err := lib.UpdateMetadata(id, m); err == nil {
		t.Fatal("expected the format rename to fail")
	}
	after, err := lib.Book(id)
	if err != nil || after.Path != before.Path || after.Title != before.Title {
		t.Fatalf("book metadata changed despite the failed rename: %+v, %v", after, err)
	}
	result, err := os.ReadFile(details.Files[0].Path)
	if err != nil || string(result) != content {
		t.Fatalf("original format missing or changed: %q, %v", result, err)
	}
}
