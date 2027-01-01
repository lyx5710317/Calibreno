package calibre

import (
	"errors"
	"os"
	"slices"
	"testing"
)

func duplicateFixture(t *testing.T) (*Library, DuplicateReview) {
	t.Helper()
	l := newTestLibrary(t)
	input := writeTemp(t, "shared.epub", "shared book")
	books := map[int64]*Book{}
	first := addLibraryScanBook(t, l, "Primary", "Author", input)
	second := addLibraryScanBook(t, l, "Second", "Author", input)
	third := addLibraryScanBook(t, l, "Third", "Author", input)
	for _, v := range []struct {
		id         int64
		file, body string
	}{
		{first, "primary.txt", "primary"}, {second, "second.txt", "source"}, {second, "second.pdf", "pdf body"}, {third, "third.mobi", "mobi body"},
	} {
		mustTrash(t, l.AddFormat(v.id, writeTemp(t, v.file, v.body)))
	}
	for _, id := range []int64{first, second, third} {
		b, err := l.Book(id)
		mustTrash(t, err)
		books[id] = b
	}
	report, err := l.ScanDuplicates(t.Context(), nil)
	mustTrash(t, err)
	if len(report.Groups) != 1 {
		t.Fatal(report)
	}
	return l, DuplicateReview{report.Groups[0], first, books}
}

func TestMergeDuplicateFormats(t *testing.T) {
	l, r := duplicateFixture(t)
	copies, conflicts := r.MissingFormats()
	if len(conflicts) != 0 || len(copies) != 2 || copies[0].Format != "MOBI" || copies[1].Format != "PDF" {
		t.Fatal(copies, conflicts)
	}
	mustTrash(t, l.MergeDuplicateFormats(r))
	for _, id := range r.BookIDs {
		b, err := l.Book(id)
		mustTrash(t, err)
		if b.UUID != r.Books[id].UUID || b.Title != r.Books[id].Title {
			t.Fatal("metadata changed")
		}
		if id != r.Keep {
			if !slices.Equal(r.Books[id].Formats, b.Formats) {
				t.Fatal("donor changed")
			}
			continue
		}
		d, err := l.Details(b)
		mustTrash(t, err)
		want := map[string]string{"EPUB": "shared book", "TXT": "primary", "PDF": "pdf body", "MOBI": "mobi body"}
		if len(d.Files) != len(want) {
			t.Fatal(d.Files)
		}
		for _, f := range d.Files {
			body, err := os.ReadFile(f.Path)
			if err != nil || string(body) != want[f.Format] {
				t.Fatal(f, err)
			}
		}
	}
	if err := l.MergeDuplicateFormats(r); !errors.Is(err, ErrBookChanged) {
		t.Fatal("stale review accepted", err)
	}
	trashList(t, l, 0)
}

func TestMergeDuplicateFormatsConflictOrStale(t *testing.T) {
	l, r := duplicateFixture(t)
	third := r.Books[r.BookIDs[2]]
	third.Formats = append(third.Formats, "PDF")
	if _, conflicts := r.MissingFormats(); !slices.Equal(conflicts, []string{"PDF"}) {
		t.Fatal(conflicts)
	}
	if err := l.MergeDuplicateFormats(r); !errors.Is(err, ErrBookChanged) {
		t.Fatal(err)
	}
	third.Formats = third.Formats[:len(third.Formats)-1]
	d, err := l.Details(third)
	mustTrash(t, err)
	for _, f := range d.Files {
		if f.Format == "EPUB" {
			mustTrash(t, os.WriteFile(f.Path, []byte("changed"), 0600))
		}
	}
	if err := l.MergeDuplicateFormats(r); !errors.Is(err, ErrBookChanged) {
		t.Fatal(err)
	}
	keep, err := l.Book(r.Keep)
	mustTrash(t, err)
	if !slices.Equal(keep.Formats, []string{"EPUB", "TXT"}) {
		t.Fatal(keep.Formats)
	}
	r.BookIDs = r.BookIDs[:2]
	mustTrash(t, l.MergeDuplicateFormats(r))
	keep, err = l.Book(r.Keep)
	mustTrash(t, err)
	if !slices.Equal(keep.Formats, []string{"EPUB", "PDF", "TXT"}) {
		t.Fatal(keep.Formats)
	}
}

func TestMergeDuplicateFormatsExistingFileAbortsWholeGroup(t *testing.T) {
	l, r := duplicateFixture(t)
	tx, err := l.db.Begin()
	mustTrash(t, err)
	dst, _, tracked, targetErr := l.bookFormatTarget(tx, r.Keep, "PDF", true)
	mustTrash(t, tx.Rollback())
	if targetErr != nil || tracked {
		t.Fatal(targetErr, tracked)
	}
	mustTrash(t, os.WriteFile(dst, []byte("untracked original"), 0600))
	if err := l.MergeDuplicateFormats(r); !errors.Is(err, ErrBookChanged) {
		t.Fatal("existing destination was not protected", err)
	}
	body, err := os.ReadFile(dst)
	if err != nil || string(body) != "untracked original" {
		t.Fatal(string(body), err)
	}
	b, err := l.Book(r.Keep)
	if err != nil || !slices.Equal(b.Formats, []string{"EPUB", "TXT"}) {
		t.Fatal("partial merge", b, err)
	}
}
