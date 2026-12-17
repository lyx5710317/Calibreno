package calibre

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestScanLibraryHealthReportsFilesWithoutChangingLibrary(t *testing.T) {
	lib := newTestLibrary(t)
	shared := writeTemp(t, "shared.epub", "identical")
	a := addLibraryScanBook(t, lib, "Exact copy", "An Author", shared)
	b := addLibraryScanBook(t, lib, "Exact copy", "An Author", shared)
	missing := addLibraryScanBook(t, lib, "Missing", "An Author", shared)
	empty := addLibraryScanBook(t, lib, "Empty", "An Author", shared)
	directory := addLibraryScanBook(t, lib, "Directory", "An Author", shared)
	unsafe := addLibraryScanBook(t, lib, "Unsafe", "An Author", shared)
	possible := addLibraryScanBook(t, lib, "One Example", "A Writer", shared)
	another := addLibraryScanBook(t, lib, "one-example", "a writer", writeTemp(t, "example.pdf", "second edition"))
	metadata, err := lib.db.Exec("INSERT INTO books (title) VALUES ('Placeholder')")
	if err != nil {
		t.Fatal(err)
	}
	noFile, err := metadata.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}

	path := func(id int64) string {
		t.Helper()
		book, err := lib.Book(id)
		if err != nil {
			t.Fatal(err)
		}
		details, err := lib.Details(book)
		if err != nil || len(details.Files) != 1 {
			t.Fatalf("book %d details = %+v, %v", id, details, err)
		}
		return details.Files[0].Path
	}
	if err := os.Remove(path(missing)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path(empty), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	folderPath := path(directory)
	if err := os.Remove(folderPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(folderPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.db.Exec("UPDATE data SET uncompressed_size = 99 WHERE book = ?", a); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.db.Exec("UPDATE books SET path = '../outside' WHERE id = ?", unsafe); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.db.Exec("UPDATE books SET has_cover = 1 WHERE id = ?", a); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(lib.Root, "metadata.db")
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	beforeDB, beforeBook := read(dbPath), read(path(b))
	reader, err := OpenReadOnly(lib.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var progress [][2]int
	report, err := reader.ScanHealth(t.Context(), func(done, total int) {
		progress = append(progress, [2]int{done, total})
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.BooksScanned != 9 || report.FilesScanned != 8 {
		t.Fatalf("report counted %+v", report)
	}
	if len(progress) != 18 || progress[0] != [2]int{0, 17} || progress[len(progress)-1] != [2]int{17, 17} {
		t.Fatalf("unexpected progress %v", progress)
	}
	for _, want := range []struct {
		id   int64
		kind LibraryHealthKind
	}{
		{missing, LibraryHealthMissing},
		{empty, LibraryHealthEmpty},
		{empty, LibraryHealthSizeMismatch},
		{directory, LibraryHealthNonRegular},
		{unsafe, LibraryHealthUnsafePath},
		{a, LibraryHealthMissingCover},
		{noFile, LibraryHealthNoFormats},
		{noFile, LibraryHealthMissingAuthor},
	} {
		if !slices.ContainsFunc(report.Issues, func(issue LibraryHealthIssue) bool {
			return issue.BookID == want.id && issue.Kind == want.kind
		}) {
			t.Errorf("book %d misses %q in %+v", want.id, want.kind, report.Issues)
		}
	}
	if !slices.ContainsFunc(report.Issues, func(issue LibraryHealthIssue) bool {
		return issue.BookID == a && issue.Kind == LibraryHealthSizeMismatch &&
			issue.ExpectedSize == 99 && issue.ActualSize == 9 && issue.Format == "EPUB"
	}) {
		t.Fatalf("format size mismatch lost its data: %+v", report.Issues)
	}
	if want := []LibraryDuplicateGroup{{BookIDs: []int64{a, b, possible}, Format: "EPUB", Digest: sha256.Sum256([]byte("identical"))}}; !reflect.DeepEqual(report.Duplicates, want) {
		t.Fatalf("exact matches = %+v, want %+v", report.Duplicates, want)
	}
	if want := []LibraryPossibleDuplicateGroup{{BookIDs: []int64{possible, another}, Match: LibraryHealthMatchTitleAuthor}}; !reflect.DeepEqual(report.PossibleDuplicates, want) {
		t.Fatalf("possible matches = %+v, want %+v", report.PossibleDuplicates, want)
	}
	if !bytes.Equal(beforeDB, read(dbPath)) || !bytes.Equal(beforeBook, read(path(b))) {
		t.Fatal("read-only scan changed the database or the book")
	}
}

func TestScanLibraryHealthDiscardsCancelledReport(t *testing.T) {
	lib := newTestLibrary(t)
	addLibraryScanBook(t, lib, "Example", "An Author", writeTemp(t, "example.epub", "text"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	report, err := lib.ScanHealth(ctx, func(done, _ int) {
		if done == 1 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || report.BooksScanned != 0 || len(report.Issues) != 0 {
		t.Fatalf("cancelled scan returned report %+v, error %v", report, err)
	}
}

func TestLibraryHealthGroupsSameISBNSeparately(t *testing.T) {
	books := []libraryScanBook{
		{id: 1, title: "One", author: "A", isbn: "978-0-7653-8203-0"},
		{id: 2, title: "Another", author: "B", isbn: "9780765382030"},
		{id: 3, title: "Unrelated", author: "C", isbn: "12"},
		{id: 4, title: "Other unrelated", author: "D", isbn: "12"},
	}
	want := []LibraryPossibleDuplicateGroup{{BookIDs: []int64{1, 2}, Match: LibraryHealthMatchISBN}}
	if got := possibleLibraryDuplicates(books, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("groups = %+v, want %+v", got, want)
	}
}

func TestScanLibraryHealthMarksFileRemovedAfterInspectionStarted(t *testing.T) {
	lib := newTestLibrary(t)
	source := writeTemp(t, "example.epub", "test content")
	addLibraryScanBook(t, lib, "First", "An Author", source)
	second := addLibraryScanBook(t, lib, "Second", "An Author", source)
	book, err := lib.Book(second)
	if err != nil {
		t.Fatal(err)
	}
	details, err := lib.Details(book)
	if err != nil {
		t.Fatal(err)
	}
	report, err := lib.ScanHealth(t.Context(), func(done, _ int) {
		if done == 1 {
			if err := os.Remove(details.Files[0].Path); err != nil {
				t.Fatal(err)
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(report.Issues, func(issue LibraryHealthIssue) bool {
		return issue.BookID == second && issue.Kind == LibraryHealthChanged
	}) {
		t.Fatalf("format removed during inspection was not reported as changed: %+v", report.Issues)
	}
}
