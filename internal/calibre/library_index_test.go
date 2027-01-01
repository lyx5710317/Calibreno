package calibre

import "testing"

func TestIndexedBooks(t *testing.T) {
	l := newTestLibrary(t)
	input := writeTemp(t, "shared.epub", "sample content")
	for i, title := range []string{"One", "Two", "Three", "Four"} {
		id := addLibraryScanBook(t, l, title, "Writer", input)
		date := []string{"2018-06-01", "2018-06-01", "0101-01-01", "2026-04-23"}[i]
		if _, err := l.db.Exec("UPDATE books SET pubdate=? WHERE id=?", date, id); err != nil {
			t.Fatal(err)
		}
	}
	books, index, err := l.BooksIndexed()
	if err != nil || len(books) != 4 || len(index) != 4 {
		t.Fatal(err, len(books), len(index))
	}
	for _, b := range books {
		fresh, err := l.Book(b.ID)
		if err != nil || index[b.ID] != b || !fresh.Pubdate.Equal(b.Pubdate) || len(b.Authors) != 1 || b.Authors[0] != "Writer" || len(b.Formats) != 1 || b.Formats[0] != "EPUB" {
			t.Fatal(b, fresh, err)
		}
	}
}
