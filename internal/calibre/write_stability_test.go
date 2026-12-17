package calibre

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestFailedBatchFormatRollbackKeepsDisplacedFile(t *testing.T) {
	dir := t.TempDir()
	backup := filepath.Join(dir, "displaced.epub")
	if err := os.WriteFile(backup, []byte("displaced format"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "book.epub")
	if err := os.Mkdir(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := restoreBatchFormatBackup(backup, dst); !errors.Is(err, ErrBatchFormatRollback) {
		t.Fatalf("rollback error = %v", err)
	}
	if content, err := os.ReadFile(backup); err != nil || string(content) != "displaced format" {
		t.Fatalf("displaced copy = %q, %v", content, err)
	}
}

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

func TestUncheckedMetadataEditRenamesTheCurrentBookFolder(t *testing.T) {
	lib := newTestLibrary(t)
	id, err := lib.AddBook(NewBook{
		File: writeTemp(t, "book.epub", "original"), Metadata: Metadata{Title: "Original"},
	})
	if err != nil {
		t.Fatal(err)
	}
	stale, err := lib.Book(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := lib.UpdateMetadata(id, Metadata{Title: "First rename"}); err != nil {
		t.Fatal(err)
	}
	if err := lib.updateMetadata(stale, Metadata{Title: "Second rename"}, false, nil, ""); err != nil {
		t.Fatal(err)
	}
	current, err := lib.Book(id)
	if err != nil {
		t.Fatal(err)
	}
	details, err := lib.Details(current)
	if err != nil || len(details.Files) != 1 {
		t.Fatalf("book format: %+v, %v", details, err)
	}
	contents, err := os.ReadFile(details.Files[0].Path)
	if err != nil || string(contents) != "original" || current.Title != "Second rename" {
		t.Fatalf("book after rename: %s, %q, %v", current.Title, contents, err)
	}
}

func TestConcurrentCreateRetainsTheLibrary(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Library")
	const callers = 8
	results := make(chan error, callers)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for range callers {
		workers.Go(func() {
			<-start
			lib, err := Create(root)
			if err == nil {
				err = lib.Close()
			}
			results <- err
		})
	}
	close(start)
	workers.Wait()
	close(results)
	created := 0
	for err := range results {
		switch {
		case err == nil:
			created++
		case !errors.Is(err, os.ErrExist):
			t.Fatalf("unexpected create error: %v", err)
		}
	}
	if created != 1 {
		t.Fatalf("created %d libraries", created)
	}
	lib, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	if lib.UUID() == "" {
		t.Fatal("the created library has no UUID")
	}
}

func TestZeroBookIDDoesNotSelectTheFirstBook(t *testing.T) {
	lib := newTestLibrary(t)
	if _, err := lib.AddBook(NewBook{File: writeTemp(t, "book.epub", "book")}); err != nil {
		t.Fatal(err)
	}
	if book, err := lib.Book(0); book != nil || !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("Book(0) = %+v, %v", book, err)
	}
}

func TestFormatChangesKeepTheOriginalWhenCommitFails(t *testing.T) {
	lib := newTestLibrary(t)
	id, err := lib.AddBook(NewBook{File: writeTemp(t, "old.epub", "original")})
	if err != nil {
		t.Fatal(err)
	}
	book, err := lib.Book(id)
	if err != nil {
		t.Fatal(err)
	}
	details, err := lib.Details(book)
	if err != nil {
		t.Fatal(err)
	}
	path := details.Files[0].Path
	if _, err := lib.db.Exec("PRAGMA busy_timeout = 1"); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenReadOnly(lib.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	conn, err := reader.db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(t.Context(), "BEGIN"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := conn.QueryRowContext(t.Context(), "SELECT count(*) FROM data").Scan(&count); err != nil {
		t.Fatal(err)
	}

	if err := lib.AddFormat(id, writeTemp(t, "replacement.epub", "replacement data")); err == nil {
		t.Fatal("replacement committed while a reader held the database")
	}
	if content, err := os.ReadFile(path); err != nil || string(content) != "original" {
		t.Fatalf("replacement lost the original format: %q, %v", content, err)
	}
	if err := lib.RemoveFormat(id, "EPUB"); err == nil {
		t.Fatal("removal committed while a reader held the database")
	}
	if content, err := os.ReadFile(path); err != nil || string(content) != "original" {
		t.Fatalf("removal lost the original format: %q, %v", content, err)
	}
	if _, err := conn.ExecContext(t.Context(), "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	after, err := lib.Details(book)
	if err != nil || len(after.Files) != 1 || after.Files[0].Size != int64(len("original")) {
		t.Fatalf("database format changed: %+v, %v", after, err)
	}
	if err := lib.RemoveFormat(id, "epub"); err != nil {
		t.Fatal(err)
	}
	after, err = lib.Details(book)
	if err != nil || len(after.Files) != 0 {
		t.Fatalf("database still holds the removed format: %+v, %v", after, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed format is still at %s: %v", path, err)
	}
}

func TestBlockedFormatRemovalLeavesDatabaseEntry(t *testing.T) {
	lib := newTestLibrary(t)
	id, err := lib.AddBook(NewBook{File: writeTemp(t, "book.epub", "original")})
	if err != nil {
		t.Fatal(err)
	}
	book, err := lib.Book(id)
	if err != nil {
		t.Fatal(err)
	}
	details, err := lib.Details(book)
	if err != nil {
		t.Fatal(err)
	}
	path := details.Files[0].Path
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "keep"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := lib.RemoveFormat(id, "epub"); err == nil {
		t.Fatal("expected a filesystem error")
	}
	after, err := lib.Details(book)
	if err != nil || len(after.Files) != 1 {
		t.Fatalf("database format lost: %+v, %v", after, err)
	}
}

func TestRemoveBooksRollsBackPreviouslyMovedFolders(t *testing.T) {
	lib := newTestLibrary(t)
	first, err := lib.AddBook(NewBook{File: writeTemp(t, "first.epub", "first")})
	if err != nil {
		t.Fatal(err)
	}
	second, err := lib.AddBook(NewBook{File: writeTemp(t, "second.epub", "second")})
	if err != nil {
		t.Fatal(err)
	}
	book, err := lib.Book(first)
	if err != nil {
		t.Fatal(err)
	}
	details, err := lib.Details(book)
	if err != nil {
		t.Fatal(err)
	}
	// The second path exists but cannot be moved as a book folder.
	const blocked = "blocked-book-folder"
	if err := os.WriteFile(filepath.Join(lib.Root, blocked), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.db.Exec(`UPDATE books SET path = ? WHERE id = ?`, blocked, second); err != nil {
		t.Fatal(err)
	}
	if err := lib.RemoveBooks([]int64{first, second}, nil); err == nil {
		t.Fatal("expected the folder move to fail")
	}
	if contents, err := os.ReadFile(details.Files[0].Path); err != nil || string(contents) != "first" {
		t.Fatalf("first book was not restored: %q, %v", contents, err)
	}
	if books, err := lib.Books(); err != nil || len(books) != 2 {
		t.Fatalf("library records changed: %+v, %v", books, err)
	}
	if entries, err := os.ReadDir(filepath.Join(lib.Root, TrashDir)); err != nil || len(entries) != 0 {
		t.Fatalf("partially moved books left in library trash: %v, %v", entries, err)
	}
}

func TestRemoveBooksKeepsRecoverableCopyWhenSystemTrashFails(t *testing.T) {
	lib := newTestLibrary(t)
	id, err := lib.AddBook(NewBook{File: writeTemp(t, "book.epub", "original")})
	if err != nil {
		t.Fatal(err)
	}
	book, err := lib.Book(id)
	if err != nil {
		t.Fatal(err)
	}
	details, err := lib.Details(book)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lib.db.Exec(`INSERT INTO book_storage(book, format, user_type, user, timestamp) VALUES (?, 'EPUB', 'viewer', 'test', 0)`, id); err != nil {
		t.Fatal(err)
	}
	var staged string
	if err := lib.RemoveBooks([]int64{id}, func(path string) error {
		staged = path
		return errors.New("system trash unavailable")
	}); err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(staged) != filepath.Join(lib.Root, TrashDir) {
		t.Fatalf("unexpected trash path: %q", staged)
	}
	if contents, err := os.ReadFile(filepath.Join(staged, filepath.Base(details.Files[0].Path))); err != nil || string(contents) != "original" {
		t.Fatalf("trash lost the book: %q, %v", contents, err)
	}
	if _, err := lib.Book(id); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleted book still in catalogue: %v", err)
	}
	var count int
	if err := lib.db.QueryRow(`SELECT count(*) FROM book_storage`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("stale Calibre book storage rows: %d, %v", count, err)
	}
}
