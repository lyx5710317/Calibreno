package calibre

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSetRatingPreservesMetadataAndPaths(t *testing.T) {
	lib := newTestLibrary(t)
	const content = "fake epub bytes"
	id, err := lib.AddBook(NewBook{
		File: writeTemp(t, "book.epub", content),
		Metadata: Metadata{
			Title: "三体", Authors: []string{"刘慈欣"}, Tags: []string{"科幻"},
			Publisher: "重庆出版社", Rating: 5, Comments: "<p>说明</p>",
			Identifiers: map[string]string{"isbn": "9787536692930"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lib.db.Exec(`UPDATE books SET last_modified = '2000-01-01 00:00:00+00:00' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.db.Exec(`DELETE FROM metadata_dirtied WHERE book = ?`, id); err != nil {
		t.Fatal(err)
	}
	before, err := lib.Book(id)
	if err != nil {
		t.Fatal(err)
	}
	details, err := lib.Details(before)
	if err != nil {
		t.Fatal(err)
	}
	opfPath := filepath.Join(lib.Dir(before), "metadata.opf")
	beforeOPF, err := os.ReadFile(opfPath)
	if err != nil {
		t.Fatal(err)
	}
	// A full metadata update would relocate this book after this change.
	lib.SetKeepNames(true)
	for _, rating := range []int{7, 10, 0} {
		if err := lib.SetRating(before, rating); err != nil {
			t.Fatal(err)
		}
		got, err := lib.Book(id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Rating != rating || !got.LastModified.After(before.LastModified) {
			t.Fatalf("rating = %d, want %d; modified = %v, was %v", got.Rating, rating, got.LastModified, before.LastModified)
		}
		got.Rating, got.LastModified = before.Rating, before.LastModified
		if !reflect.DeepEqual(got, before) {
			t.Fatalf("book changed from %+v to %+v", before, got)
		}
		gotDetails, err := lib.Details(got)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(gotDetails, details) {
			t.Fatalf("details changed from %+v to %+v", details, gotDetails)
		}
	}
	if gotOPF, err := os.ReadFile(opfPath); err != nil || !bytes.Equal(gotOPF, beforeOPF) {
		t.Fatalf("metadata.opf changed: %v", err)
	}
	if gotContent, err := os.ReadFile(details.Files[0].Path); err != nil || string(gotContent) != content {
		t.Fatalf("format file = %q, %v", gotContent, err)
	}
	var dirtied, ratingLinks int
	if err := lib.db.QueryRow(`SELECT count(*) FROM metadata_dirtied WHERE book = ?`, id).Scan(&dirtied); err != nil || dirtied != 1 {
		t.Fatalf("dirtied = %d, %v", dirtied, err)
	}
	if err := lib.db.QueryRow(`SELECT count(*) FROM books_ratings_link WHERE book = ?`, id).Scan(&ratingLinks); err != nil || ratingLinks != 0 {
		t.Fatalf("rating links = %d, %v", ratingLinks, err)
	}
}

func TestSetRatingRejectsInvalidOrReplacedBook(t *testing.T) {
	lib := newTestLibrary(t)
	id, err := lib.AddBook(NewBook{
		File: writeTemp(t, "book.epub", "fake epub bytes"), Metadata: Metadata{Title: "Book", Rating: 4},
	})
	if err != nil {
		t.Fatal(err)
	}
	book, err := lib.Book(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []int{-1, 11} {
		if err := lib.SetRating(book, invalid); err == nil {
			t.Errorf("accepted invalid rating %d", invalid)
		}
	}
	stale := *book
	stale.UUID = "replaced-book"
	if err := lib.SetRating(&stale, 10); !errors.Is(err, ErrBookChanged) {
		t.Errorf("replaced book error = %v, want %v", err, ErrBookChanged)
	}
	readOnly, err := OpenReadOnly(lib.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer readOnly.Close()
	if err := readOnly.SetRating(book, 10); err == nil {
		t.Error("read-only library accepted a rating update")
	}
	got, err := lib.Book(id)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, book) {
		t.Fatalf("book changed from %+v to %+v", book, got)
	}
}
