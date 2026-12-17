package calibre

import (
	"errors"
	"reflect"
	"slices"
	"testing"
)

func TestBookStatusPersistsSeparately(t *testing.T) {
	lib := newTestLibrary(t)
	book := bookForTypeTest(t, lib)
	const otherPlugin = "other.plugin_status"
	if _, err := lib.db.Exec(`INSERT INTO books_plugin_data(book, name, val) VALUES (?, ?, 'reading')`, book.ID, otherPlugin); err != nil {
		t.Fatal(err)
	}
	if err := lib.UpdateBookTypes(book, BookTypeEdit{IDs: []string{"fiction"}}); err != nil {
		t.Fatal(err)
	}
	book = loadTypeTestBook(t, lib, book.ID)
	if book.Status != "" {
		t.Fatalf("unassigned book inherited a plugin status: %q", book.Status)
	}
	for _, status := range []BookStatus{BookStatusWantToRead, BookStatusReading, BookStatusRead, BookStatusArchived, BookStatusDropped} {
		if err := lib.SetBookStatus(book, status); err != nil {
			t.Fatal(err)
		}
		if got := loadTypeTestBook(t, lib, book.ID).Status; got != status {
			t.Fatalf("single-book status = %q, want %q", got, status)
		}
	}
	reopened, err := OpenReadOnly(lib.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	books, err := reopened.Books()
	if err != nil || len(books) != 1 {
		t.Fatalf("reopened books = %v, %v", books, err)
	}
	if books[0].Status != BookStatusDropped {
		t.Fatalf("reopened status = %q, want dropped", books[0].Status)
	}
	if err := reopened.SetBookStatus(books[0], BookStatusRead); err == nil {
		t.Fatal("read-only library accepted a status update")
	}
	books[0].Status = ""
	if !reflect.DeepEqual(books[0], book) {
		t.Fatalf("status-only write changed other book fields from %+v to %+v", book, books[0])
	}
	var unrelated string
	if err := reopened.db.QueryRow(`SELECT val FROM books_plugin_data WHERE book = ? AND name = ?`, book.ID, otherPlugin).Scan(&unrelated); err != nil || unrelated != "reading" {
		t.Fatalf("unrelated plugin value = %q, %v", unrelated, err)
	}
}

func TestBookStatusRejectsInvalidOrReusedIdentity(t *testing.T) {
	lib := newTestLibrary(t)
	book := bookForTypeTest(t, lib)
	if err := lib.SetBookStatus(book, BookStatusReading); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []BookStatus{"", "working"} {
		if err := lib.SetBookStatus(book, invalid); !errors.Is(err, ErrInvalidBookStatus) {
			t.Fatalf("setting %q returned %v, want %v", invalid, err, ErrInvalidBookStatus)
		}
	}
	if got := loadTypeTestBook(t, lib, book.ID).Status; got != BookStatusReading {
		t.Fatalf("invalid write changed status to %q", got)
	}
	if _, err := lib.db.Exec(`UPDATE books SET uuid = ? WHERE id = ?`, newUUID(), book.ID); err != nil {
		t.Fatal(err)
	}
	if err := lib.SetBookStatus(book, BookStatusArchived); !errors.Is(err, ErrBookChanged) {
		t.Fatalf("stale-book status write = %v, want %v", err, ErrBookChanged)
	}
	if got := loadTypeTestBook(t, lib, book.ID).Status; got != "" {
		t.Fatalf("reused book ID inherited old status %q", got)
	}
	if _, err := lib.db.Exec(`UPDATE books_plugin_data SET val = 'malformed' WHERE book = ? AND name = ?`, book.ID, bookStatusData); err != nil {
		t.Fatal(err)
	}
	if got := loadTypeTestBook(t, lib, book.ID).Status; got != "" {
		t.Fatalf("malformed record yielded status %q", got)
	}
}

func TestBookStatusSavesAtomicallyWithMetadataAndTypes(t *testing.T) {
	lib := newTestLibrary(t)
	book := bookForTypeTest(t, lib)
	metadata := book.Metadata(nil)
	metadata.Title = "Renamed"
	edit := &BookTypeEdit{IDs: []string{"fiction"}}
	if err := lib.UpdateMetadataWithBookStatus(book, metadata, BookStatusRead, edit); err != nil {
		t.Fatal(err)
	}
	saved := loadTypeTestBook(t, lib, book.ID)
	if saved.Title != metadata.Title || saved.Status != BookStatusRead || !slices.Equal(saved.BookTypeIDs, edit.IDs) {
		t.Fatalf("joint update saved %+v", saved)
	}
	metadata.Title = "Ordinary edit"
	if err := lib.UpdateMetadata(saved.ID, metadata); err != nil {
		t.Fatal(err)
	}
	saved = loadTypeTestBook(t, lib, book.ID)
	if saved.Status != BookStatusRead {
		t.Fatalf("ordinary metadata save cleared status: %q", saved.Status)
	}
	if _, err := lib.db.Exec(`CREATE TRIGGER reject_status_test_title BEFORE UPDATE OF title ON books BEGIN SELECT RAISE(ABORT, 'forced failure'); END`); err != nil {
		t.Fatal(err)
	}
	metadata.Title = "Failed edit"
	edit = &BookTypeEdit{Before: saved.BookTypeIDs, IDs: []string{"mystery"}}
	if err := lib.UpdateMetadataWithBookStatus(saved, metadata, BookStatusArchived, edit); err == nil {
		t.Fatal("joint update ignored a metadata error")
	}
	if got := loadTypeTestBook(t, lib, book.ID); !reflect.DeepEqual(got, saved) {
		t.Fatalf("failed joint update changed %+v to %+v", saved, got)
	}
}
