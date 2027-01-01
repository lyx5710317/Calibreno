//go:build !darwin

package app

import (
	"bytes"
	"database/sql"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// This opt-in fixture creates 20,000 real files under a private temporary
// root. Never point the benchmark at the user's library or existing books.
func TestPhysicalLibraryStress(t *testing.T) {
	if os.Getenv("CALIBRENO_TEST_PHYSICAL_LIBRARY") != "1" {
		t.Skip("opt-in physical 10k library")
	}
	start := time.Now()
	root := benchmarkLibrary(t)
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 160, 240)), nil); err != nil {
		t.Fatal(err)
	}
	epub, err := os.ReadFile(filepath.Join("..", "..", "marketplace", "test", "books", "a.epub"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "metadata.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("UPDATE data SET uncompressed_size=?", len(epub)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE books SET has_cover=1"); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query("SELECT b.path,d.name FROM books b JOIN data d ON b.id=d.book")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var count int
	for rows.Next() {
		var dir, name string
		if err = rows.Scan(&dir, &name); err != nil {
			t.Fatal(err)
		}
		dir = filepath.Join(root, dir)
		if err = os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, name+".epub"), epub, 0644); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, "cover.jpg"), jpg.Bytes(), 0644); err != nil {
			t.Fatal(err)
		}
		count++
	}
	if rows.Err() != nil || count != 10000 {
		t.Fatal(count, rows.Err())
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	t.Logf("fixture %d books, %d files, %d bytes each pair, setup %s", count, count*2, len(epub)+jpg.Len(), time.Since(start))
	start = time.Now()
	a := benchmarkDesktop(t, root)
	defer closeBenchmarkDesktop(a)
	a.covers.thumbs = nil
	tt := ui.NewTester(a.View, 1280, 840)
	tt.Frame()
	t.Logf("first frame %s", time.Since(start))
	start = time.Now()
	report, err := a.lib.ScanHealth(t.Context(), nil)
	if err != nil || report.BooksScanned != count || report.FilesScanned != count || len(report.Issues) != 0 || len(report.Duplicates) != 1 || len(report.Duplicates[0].BookIDs) != count {
		t.Fatalf("incomplete check: %v, books=%d files=%d issues=%d groups=%d", err, report.BooksScanned, report.FilesScanned, len(report.Issues), len(report.Duplicates))
	}
	t.Logf("health scan %s", time.Since(start))
	start = time.Now()
	for i := 0; i < count; i += 25 {
		for _, book := range a.books[i : i+25] {
			a.cover(book, 200)
			if a.cover(book, 200) == nil {
				t.Fatal(fmt.Sprintf("decode %d", book.ID))
			}
		}
		a.covers.sweep(time.Now())
		var total int64
		for _, e := range a.covers.bitmaps {
			total += e.bytes()
		}
		if total > coverBudget {
			t.Fatal("cache over budget", total)
		}
	}
	t.Logf("cover traversal %s; retained %d", time.Since(start), len(a.covers.bitmaps))
}
