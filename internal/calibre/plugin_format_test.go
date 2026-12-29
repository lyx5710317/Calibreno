package calibre

import (
	"errors"
	"os"
	"slices"
	"testing"
)

func TestPluginFormatTransactions(t *testing.T) {
	lib := newTestLibrary(t)
	id, err := lib.AddBook(NewBook{File: writeTemp(t, "original.epub", "first"), Metadata: Metadata{Title: "First"}})
	if err != nil {
		t.Fatal(err)
	}
	current := func() *Book {
		t.Helper()
		b, err := lib.Book(id)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	check := func(want map[string]string) {
		t.Helper()
		d, err := lib.Details(current())
		if err != nil || len(d.Files) != len(want) {
			t.Fatalf("unexpected formats: %+v, %v", d, err)
		}
		for _, f := range d.Files {
			data, err := os.ReadFile(f.Path)
			if err != nil || string(data) != want[f.Format] {
				t.Fatalf("%s = %q, %v", f.Format, data, err)
			}
		}
	}
	output := writeTemp(t, "output.dat", "second")
	before := current()
	// Simulate failure on the second format row. The first must not be replaced.
	_, err = lib.db.Exec(`CREATE TRIGGER fail_original BEFORE INSERT ON data WHEN NEW.format='ORIGINAL_EPUB'
		BEGIN SELECT RAISE(ABORT,'test failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lib.InstallPluginFormat(before, "EPUB", output, t.TempDir(), true); err == nil {
		t.Fatal("expected transaction failure")
	}
	check(map[string]string{"EPUB": "first"})
	if _, err := lib.db.Exec("DROP TRIGGER fail_original"); err != nil {
		t.Fatal(err)
	}
	// Existing ORIGINAL_ files belong to the user and must survive both directions.
	if err := lib.AddFormat(id, writeTemp(t, "kept.original_epub", "kept")); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.InstallPluginFormat(before, "EPUB", output, t.TempDir(), true); !errors.Is(err, ErrBookChanged) {
		t.Fatalf("stale book accepted: %v", err)
	}
	undo, err := lib.InstallPluginFormat(current(), "EPUB", output, t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	check(map[string]string{"EPUB": "second", "ORIGINAL_EPUB": "kept"})
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	check(map[string]string{"EPUB": "first", "ORIGINAL_EPUB": "kept"})
	undo, err = lib.InstallPluginFormat(current(), "PDF", output, t.TempDir(), true)
	if err != nil || !slices.Contains(current().Formats, "PDF") {
		t.Fatal("plugin could not add format", err)
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	check(map[string]string{"EPUB": "first", "ORIGINAL_EPUB": "kept"})
}
