package app

import (
	"github.com/egoist/mygo/ui"

	"dalibre/internal/app/widgets"
	"dalibre/internal/calibre"
)

func (a *App) ratingCell(c *ui.Context, book *calibre.Book) {
	rating := a.bookRating(book)
	if a.loading {
		widgets.Stars(c, rating, 12)
		return
	}
	widgets.RatingStars(c, rating, func(value int) { a.rateBook(book, value) })
}

func (a *App) bookRating(book *calibre.Book) int {
	return a.ratingChanges.value(book, book.Rating)
}

func (a *App) rateBook(book *calibre.Book, rating int) {
	setBookField(a, &a.ratingChanges, book, rating, func(b *calibre.Book) int { return b.Rating }, (*calibre.Library).SetRating)
}
