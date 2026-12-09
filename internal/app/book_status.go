package app

import (
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/calibre"
)

const bookStatusColumn = "book_status"

var bookStatusChoices = [...]struct {
	value calibre.BookStatus
	label func() string
}{
	{calibre.BookStatusWantToRead, locales.BookStatusWantToRead},
	{calibre.BookStatusReading, locales.BookStatusReading},
	{calibre.BookStatusRead, locales.BookStatusRead},
	{calibre.BookStatusDropped, locales.BookStatusDropped},
	{calibre.BookStatusArchived, locales.BookStatusArchived},
}

func (a *App) bookStatus(book *calibre.Book) calibre.BookStatus {
	return a.statusChanges.value(book, book.Status)
}

func (a *App) setBookStatus(book *calibre.Book, status calibre.BookStatus) {
	setBookField(a, &a.statusChanges, book, status, func(b *calibre.Book) calibre.BookStatus { return b.Status }, (*calibre.Library).SetBookStatus)
}

func (a *App) bookStatusCell(c *ui.Context, book *calibre.Book) {
	bookStatusPicker(c, a.bookStatus(book), "—", func(value calibre.BookStatus) {
		a.setBookStatus(book, value)
	}).Disabled(a.loading)
}

func bookStatusAppearance(value calibre.BookStatus, placeholder string) (string, theme.Pair) {
	label := placeholder
	for _, option := range bookStatusChoices {
		if option.value == value {
			label = option.label()
			break
		}
	}
	p := pal()
	tone := theme.Pair{FG: p.TextSecondary, BG: p.Subtle}
	switch value {
	case calibre.BookStatusWantToRead:
		tone = theme.Pair{FG: p.TextAccent, BG: p.AccentSubtle}
	case calibre.BookStatusReading:
		tone = p.Danger
	case calibre.BookStatusRead:
		tone = p.Success
	case calibre.BookStatusArchived:
		tone = p.Archive
	}
	return label, tone
}

func bookStatusBadge(c *ui.Context, value calibre.BookStatus) {
	label, tone := bookStatusAppearance(value, "")
	ui.Row(c).Height(18).Shrink(0).Padding(0, theme.Space4).Radius(theme.RadiusXS).
		AlignItems(ui.Center).Background(tone.BG).Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(500).TextColor(tone.FG).SingleLine()
	})
}

func bookStatusPicker(c *ui.Context, value calibre.BookStatus, placeholder string, pick func(calibre.BookStatus)) ui.Element {
	label, tone := bookStatusAppearance(value, placeholder)
	button := widgets.MenuButton(c, widgets.Ghost, nil, label).Height(theme.ControlS).
		Padding(0, theme.Space8).Cursor(ui.CursorPointer).
		Label(locales.GetBooksLabelValue(locales.CommonBookStatus(), label)).TextColor(tone.FG)
	bg := tone.BG
	if button.Hovered() {
		bg = bg.Mix(tone.FG, 0.08)
	}
	return button.Background(bg).PopoverMenuButton(func(m *ui.Menu) {
		for _, option := range bookStatusChoices {
			if m.Item(option.label()).ID(string(option.value)).Radio(option.value == value).Chosen() {
				pick(option.value)
			}
		}
	})
}
