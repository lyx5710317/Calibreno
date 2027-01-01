package calibre

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func healthFinding(t *testing.T, l *Library, id int64, kind LibraryHealthKind) LibraryHealthIssue {
	t.Helper()
	report, err := l.ScanHealth(t.Context(), nil)
	mustTrash(t, err)
	for _, issue := range report.Issues {
		if issue.BookID == id && issue.Kind == kind {
			return issue
		}
	}
	t.Fatalf("missing %s: %v", kind, report.Issues)
	return LibraryHealthIssue{}
}

func TestRelinkMissingFormatSafety(t *testing.T) {
	l := newTestLibrary(t)
	input := writeTemp(t, "old.txt", "old")
	id := addLibraryScanBook(t, l, "Title", "Author", input)
	b, err := l.Book(id)
	mustTrash(t, err)
	d, err := l.Details(b)
	mustTrash(t, err)
	original := d.Files[0].Path
	mustTrash(t, os.Remove(original))
	issue := healthFinding(t, l, id, LibraryHealthMissing)
	if issue.ExpectedSize != 3 {
		t.Fatalf("wrong size %d", issue.ExpectedSize)
	}
	file := writeTemp(t, "new.TXT", "restored bytes")
	hash, size, err := FileFingerprint(file)
	mustTrash(t, err)
	if err = l.RelinkMissingFormat(b, issue, writeTemp(t, "wrong.pdf", "restored bytes"), hash, size); !errors.Is(err, ErrRepairFile) {
		t.Fatal(err)
	}
	if err = l.RelinkMissingFormat(b, issue, file, "wrong", size); !errors.Is(err, ErrBookChanged) {
		t.Fatal(err)
	}
	tampered := issue
	tampered.Path = filepath.Join(filepath.Dir(issue.Path), "other.txt")
	if err = l.RelinkMissingFormat(b, tampered, file, hash, size); !errors.Is(err, ErrBookChanged) {
		t.Fatal(err)
	}
	mustTrash(t, os.WriteFile(original, []byte("unrelated"), 0600))
	if err = l.RelinkMissingFormat(b, issue, file, hash, size); !errors.Is(err, ErrBookChanged) {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(original); err != nil || string(content) != "unrelated" {
		t.Fatal(string(content), err)
	}
	mustTrash(t, os.Remove(original))
	mustTrash(t, l.RelinkMissingFormat(b, issue, file, hash, size))
	fresh, err := l.Book(id)
	if err != nil || fresh.UUID != b.UUID || fresh.Path != b.Path || fresh.Size != size || !slices.Equal(fresh.Formats, b.Formats) {
		t.Fatal(fresh, err)
	}
	for _, path := range []string{file, original} {
		got, _, err := FileFingerprint(path)
		if err != nil || got != hash {
			t.Fatal(path, err)
		}
	}
	report, err := l.ScanHealth(t.Context(), nil)
	if err != nil || slices.ContainsFunc(report.Issues, func(f LibraryHealthIssue) bool { return f.Format != "" }) {
		t.Fatal(report, err)
	}
}

func TestHealthCoverInspectAndRegister(t *testing.T) {
	l := newTestLibrary(t)
	id := addLibraryScanBook(t, l, "Book", "Writer", writeTemp(t, "book.epub", "content"))
	b, err := l.Book(id)
	mustTrash(t, err)
	path := l.CoverPath(b)
	healthFinding(t, l, id, LibraryHealthMissingCover)
	var buf bytes.Buffer
	mustTrash(t, jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 200, 300)), nil))
	data := buf.Bytes()
	mustTrash(t, os.WriteFile(path, data[:len(data)/2], 0600))
	issue := healthFinding(t, l, id, LibraryHealthInvalidCover)
	if issue.CoverSHA == "" {
		t.Fatal("missing digest")
	}
	if _, err := ReadReplacementCover(path); !errors.Is(err, ErrRepairFile) {
		t.Fatal("truncated image accepted", err)
	}
	mustTrash(t, os.WriteFile(path, data, 0600))
	issue = healthFinding(t, l, id, LibraryHealthUnregisteredCover)
	mustTrash(t, os.WriteFile(path, []byte("changed"), 0600))
	if err = l.RegisterHealthCover(b, issue); !errors.Is(err, ErrBookChanged) {
		t.Fatal(err)
	}
	mustTrash(t, os.WriteFile(path, data, 0600))
	mustTrash(t, l.RegisterHealthCover(b, issue))
	fresh, err := l.Book(id)
	if err != nil || !fresh.HasCover {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, data) {
		t.Fatal("registration changed image", err)
	}
	report, err := l.ScanHealth(t.Context(), nil)
	if err != nil || len(report.Issues) != 0 {
		t.Fatal(report, err)
	}
	mustTrash(t, os.Remove(path))
	healthFinding(t, l, id, LibraryHealthMissingCover)
}

func TestRejectDisguisedBookFiles(t *testing.T) {
	for _, ext := range []string{"PDF", "EPUB"} {
		_, _, err := InspectRelinkFile(writeTemp(t, "fake."+ext, "plain text"), ext)
		if !errors.Is(err, ErrRepairFile) {
			t.Fatal("unrecognized content", ext, err)
		}
	}
	file := writeTemp(t, "sample.pdf", "%PDF-1.7\n")
	got, n, err := InspectRelinkFile(file, "PDF")
	want, size, hashErr := FileFingerprint(file)
	if err != nil || hashErr != nil || got != want || n != size {
		t.Fatal(got, n, err)
	}
}
