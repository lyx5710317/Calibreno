//go:build !darwin

package app

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/internal/batch"
	"dalibre/internal/calibre"
	"dalibre/internal/catalog"
)

// Use the same 10k metadata rows for all measurements, without real files
// or network services. The fixture uses the non-macOS SQLite driver.
func benchmarkLibrary(b testing.TB) string {
	b.Helper()
	root := filepath.Join(b.TempDir(), "library")
	lib, err := calibre.Create(root)
	if err != nil {
		b.Fatal(err)
	}
	lib.Close()
	db, err := sql.Open("sqlite", filepath.Join(root, "metadata.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`BEGIN;
		WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<10000)
		INSERT INTO books(id,title,author_sort,path,timestamp,pubdate)
		SELECT i,printf('中国古典小说 Volume %05d', (i*2741)%10000),
		       printf('Writer %04d',i%1000),printf('Books/%d',i),
		       '2024-01-01 00:00:00+00:00','2020-01-01 00:00:00+00:00' FROM n;
		INSERT INTO authors(id,name) SELECT id,author_sort FROM books WHERE id<=1000;
		INSERT INTO books_authors_link(book,author) SELECT id,(id-1)%1000+1 FROM books;
		INSERT INTO tags(id,name) VALUES(1,'Fiction/History'),(2,'Literature/Classic');
		INSERT INTO books_tags_link(book,tag) SELECT id,id%2+1 FROM books;
		INSERT INTO data(book,format,uncompressed_size,name) SELECT id,'EPUB',123456,title FROM books;
		INSERT INTO identifiers(book,type,val) SELECT id,'isbn',printf('978%010d',id) FROM books WHERE id%2=0;
		COMMIT;`)
	if err != nil {
		b.Fatal(err)
	}
	return root
}

func benchmarkDesktop(b testing.TB, root string) *App {
	b.Helper()
	a := New("")
	a.run = func(fn func()) { fn() }
	a.openLibrary(root)
	if a.lib == nil || len(a.books) != 10000 {
		b.Fatalf("opened %d books", len(a.books))
	}
	return a
}

func closeBenchmarkDesktop(a *App) {
	a.lib.Close()
	a.ShutdownReader()
	a.batchStore.Close()
	a.taskHistory.Close()
	a.ShutdownAIMemory()
}

func BenchmarkDesktop(b *testing.B) {
	root := benchmarkLibrary(b)
	b.Run("OpenToFirstFrame", func(b *testing.B) {
		for b.Loop() {
			a := benchmarkDesktop(b, root)
			ui.NewTester(a.View, 1280, 840).Frame()
			closeBenchmarkDesktop(a)
		}
	})
	a := benchmarkDesktop(b, root)
	defer closeBenchmarkDesktop(a)
	b.Run("Search", func(b *testing.B) {
		a.query.Search = "volume 017"
		a.visible()
		for b.Loop() {
			if a.query.Search == "volume 017" {
				a.query.Search = "小说 028"
			} else {
				a.query.Search = "volume 017"
			}
			if len(a.visible()) == 0 {
				b.Fatal("empty search")
			}
		}
	})
	b.Run("Filter", func(b *testing.B) {
		a.query = catalog.Query{Sort: catalog.SortTitle}
		for b.Loop() {
			if a.query.Filter.Value == "Fiction/History" {
				a.query.Filter = catalog.Filter{Kind: catalog.ByTag, Value: "Literature/Classic"}
			} else {
				a.query.Filter = catalog.Filter{Kind: catalog.ByTag, Value: "Fiction/History"}
			}
			if len(a.visible()) != 5000 {
				b.Fatal("unexpected matches")
			}
		}
	})
	a.query = catalog.Query{}
	a.visible()
	b.Run("Scroll", func(b *testing.B) {
		view := ui.NewTester(a.View, 1280, 840)
		view.Frame()
		step := 0
		for b.Loop() {
			dy := float32(240)
			if step%40 >= 20 {
				dy = -dy
			}
			view.Scroll(650, 430, 0, dy)
			step++
		}
	})
	b.Run("MultiSelectFrame", func(b *testing.B) {
		for _, book := range a.books[:1000] {
			a.chosen.Add(book.ID)
		}
		defer a.clearLibrarySelection()
		view := ui.NewTester(a.View, 1280, 840)
		view.Frame()
		for b.Loop() {
			view.Frame()
		}
	})
	b.Run("BatchISBN", func(b *testing.B) {
		items := make([]batch.Item, 1000)
		for i := range items {
			items[i] = batch.Item{Book: batch.Ref(a.books[i]), State: batch.Added}
		}
		active := &batch.Batch{Items: items}
		for b.Loop() {
			a.batch = batchView{active: active, filter: "isbn"}
			clear(a.details)
			clear(a.detailsReq)
			count := 0
			for i := range items {
				if a.showBatchMetadataItem(&items[i]) {
					count++
				}
			}
			if count != 500 {
				b.Fatalf("missing ISBN: %d", count)
			}
		}
	})
}
