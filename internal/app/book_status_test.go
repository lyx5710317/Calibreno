package app

import (
	"testing"

	"dalibre/internal/calibre"
)

func TestBookStatusRestoresSavedValueOnFailure(t *testing.T) {
	a := newTestApp(t)
	book := a.books[0]
	if err := a.lib.SetBookStatus(book, calibre.BookStatusRead); err != nil {
		t.Fatal(err)
	}
	a.reload(nil)
	book = a.byID[book.ID]
	readOnly, err := calibre.OpenReadOnly(a.lib.Root)
	if err != nil {
		t.Fatal(err)
	}
	a.lib.Close()
	a.lib = readOnly
	var save func()
	a.run = func(fn func()) { save = fn }
	a.setBookStatus(book, calibre.BookStatusArchived)
	if save == nil || a.bookStatus(book) != calibre.BookStatusArchived {
		t.Fatal("book status was not previewed while saving")
	}
	save()
	if got := a.bookStatus(book); got != calibre.BookStatusRead || len(a.toasts) != 1 || !a.toasts[0].error {
		t.Fatalf("after a failed write, book status = %q and toasts = %d", got, len(a.toasts))
	}
}
