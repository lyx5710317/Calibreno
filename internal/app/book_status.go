package app

import "dalibre/internal/calibre"

func (a *App) bookStatus(book *calibre.Book) calibre.BookStatus {
	return a.statusChanges.value(book, book.Status)
}

func (a *App) setBookStatus(book *calibre.Book, status calibre.BookStatus) {
	setBookField(a, &a.statusChanges, book, status, func(b *calibre.Book) calibre.BookStatus { return b.Status }, (*calibre.Library).SetBookStatus)
}
