package calibre

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadingFile(t *testing.T) {
	l := newTestLibrary(t)
	id := addLibraryScanBook(t, l, "Example", "Writer", writeTemp(t, "test.pdf", "%PDF-1.7"))
	mustTrash(t, l.AddFormat(id, writeTemp(t, "extra.epub", "another format")))
	b, err := l.Book(id)
	mustTrash(t, err)
	details, err := l.Details(b)
	mustTrash(t, err)
	for _, want := range details.Files {
		got, err := l.ReadingFile(b, strings.ToLower(want.Format))
		if err != nil || got != want {
			t.Fatal(got, want, err)
		}
	}
	if _, err = l.ReadingFile(b, "mobi"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	b.UUID = "stale"
	if _, err = l.ReadingFile(b, "PDF"); !errors.Is(err, ErrBookChanged) {
		t.Fatal(err)
	}
	b, err = l.Book(id)
	mustTrash(t, err)
	_, err = l.db.Exec("UPDATE data SET name='../outside' WHERE book=? AND format='PDF'", id)
	mustTrash(t, err)
	if _, err = l.ReadingFile(b, "PDF"); !errors.Is(err, ErrLibraryFileOutside) {
		t.Fatal(err)
	}
}

// Measure just the part controlled by Calibreno, never launch the system viewer.
func BenchmarkPDFLookup(b *testing.B) {
	root := b.TempDir()
	l, err := Create(filepath.Join(root, "library"))
	if err != nil {
		b.Fatal(err)
	}
	defer l.Close()
	path := filepath.Join(root, "sample.pdf")
	if err = os.WriteFile(path, []byte("%PDF-1.7"), 0600); err != nil {
		b.Fatal(err)
	}
	id, err := l.AddBook(NewBook{File: path, Metadata: Metadata{Title: "Example", Authors: []string{"Writer"}, Comments: strings.Repeat("Synopsis ", 1024), Identifiers: map[string]string{"isbn": "9781000000001"}}})
	if err != nil {
		b.Fatal(err)
	}
	book, err := l.Book(id)
	if err != nil {
		b.Fatal(err)
	}
	d, err := l.Details(book)
	if err != nil || len(d.Files) != 1 {
		b.Fatal(err)
	}
	if err = os.Truncate(d.Files[0].Path, 256<<20); err != nil {
		b.Fatal(err)
	}
	if _, err = l.db.Exec("UPDATE data SET uncompressed_size=? WHERE book=?", 256<<20, id); err != nil {
		b.Fatal(err)
	}
	b.Run("Details", func(b *testing.B) {
		for b.Loop() {
			detail, e := l.Details(book)
			if e != nil || detail.Files[0].Size != 256<<20 {
				b.Fatal(e)
			}
		}
	})
	b.Run("ReadingFile", func(b *testing.B) {
		for b.Loop() {
			f, e := l.ReadingFile(book, "PDF")
			if e != nil || f.Size != 256<<20 {
				b.Fatal(e)
			}
		}
	})
}
