package app

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/calibre"
	"dalibre/internal/readingstate"
	"github.com/egoist/mygo/ui"
)

type readingShelf struct {
	rows              []readingstate.RecentBook
	revision          uint64
	expanded, confirm bool
}

func (a *App) readingLibrary() string {
	if a.lib == nil {
		return ""
	}
	if a.batchKey != "" {
		return a.batchKey
	}
	return a.lib.Root
}

func (r *bookReader) recordOpen() {
	key, store, now := r.positionKey(), r.a.readers.store, time.Now()
	if store == nil || key.BookID == 0 {
		return
	}
	r.a.run(func() {
		err := store.RecordOpen(context.Background(), key, now)
		r.a.post(func() {
			if key.Library != r.a.readingLibrary() {
				return
			}
			if err != nil {
				r.a.toast("%s", locales.ReadingStorageError())
				return
			}
			r.a.loadReadingShelf()
		})
	})
}

func (a *App) loadReadingShelf() {
	lib, library, store := a.lib, a.readingLibrary(), a.readers.store
	if store == nil || library == "" {
		return
	}
	a.readers.recent.revision++
	rev := a.readers.recent.revision
	a.run(func() {
		rows, err := store.Recent(context.Background(), library)
		a.post(func() {
			if a.lib != lib || rev != a.readers.recent.revision || err != nil {
				return
			}
			a.readers.recent.rows = rows
		})
	})
}

func (a *App) clearReadingShelf() {
	lib, library, store := a.lib, a.readingLibrary(), a.readers.store
	if store == nil || library == "" {
		return
	}
	a.run(func() {
		err := store.ClearRecent(context.Background(), library)
		a.post(func() {
			if lib != a.lib {
				return
			}
			if err != nil {
				a.toast("%s", locales.ReadingStorageError())
				return
			}
			a.readers.recent.expanded = false
			a.loadReadingShelf()
		})
	})
}

func (a *App) recentBooks(c *ui.Context) {
	s := &a.readers.recent
	if len(s.rows) == 0 {
		return
	}
	var visible []readingstate.RecentBook
	for _, v := range s.rows {
		b := a.byID[v.BookID]
		if b == nil || v.Library != a.readingLibrary() || !isReaderFormat(v.Format) || !slices.Contains(b.Formats, v.Format) {
			continue
		}
		if r := a.readers.windows[readerKey{v.Library, v.BookID, v.Format}]; r != nil && r.state.Progress != nil {
			v.Fraction = *r.state.Progress
		}
		visible = append(visible, v)
		if len(visible) == 10 {
			break
		}
	}
	if len(visible) == 0 {
		return
	}
	ui.Row(c.Key("resume")).Gap(2).AlignItems(ui.Center).Children(func() {
		first := visible[0]
		b := a.byID[first.BookID]
		if s.expanded {
			ui.Text(c, locales.ReaderRecent()).Grow(1).Margin(0, 8).FontSize(13).FontWeight(600)
		} else {
			btn := ui.ButtonBase(c.Key("open")).Grow(1).MinWidth(0).Height(44).Padding(0, 8).Radius(theme.RadiusSM).Label(locales.ReaderResume()).Tooltip(b.Title)
			if btn.Hovered() {
				btn.Background(pal().Hover)
			}
			btn.OnClick(func() { a.openBook(b, first.Format) }).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, fmt.Sprintf("%s · %.0f%%", locales.ReaderResume(), first.Fraction*100)).FontSize(12).TextColor(pal().TextAccent)
					ui.Text(c, b.Title).FontSize(13).SingleLine()
				})
			})
		}
		widgets.IconButton(c.Key("recent-books"), icons.Clock, locales.ReaderRecent(), s.expanded).OnClick(func() { s.expanded = !s.expanded })
	})
	if !s.expanded {
		return
	}
	ui.Column(c.Key("reading-history")).AlignItems(ui.Stretch).Gap(2).Children(func() {

		for _, v := range visible {
			b := a.byID[v.BookID]
			info := fmt.Sprintf("%s · %s · %s", b.Title, v.Format, time.Unix(0, v.Opened).Format("2006-01-02 15:04"))
			row := ui.ButtonBase(c.Key(fmt.Sprint(v.BookID))).Height(30).Padding(0, 8).Gap(4).AlignItems(ui.Center).Radius(theme.RadiusSM).Label(info).Tooltip(info)
			if row.Hovered() {
				row.Background(pal().Hover)
			}
			row.OnClick(func() { a.openBook(b, v.Format) }).Children(func() {
				ui.Text(c, b.Title).Grow(1).MinWidth(0).SingleLine().FontSize(13)
				ui.Text(c, fmt.Sprintf("%d%%", int(math.Round(v.Fraction*100)))).FontSize(12).TextColor(pal().TextSecondary)
			})
		}
		widgets.ButtonSized(c, widgets.Ghost, nil, locales.ReaderClearRecent(), theme.ControlS).OnClick(func() { s.confirm = true })
	})
}

// Finishing a book is an explicit metadata edit. Recheck the current
// library and resolve the book again after catalog refreshes.
func (r *bookReader) finishBookButton(c *ui.Context) {
	a := r.a
	if r.key.library != a.readingLibrary() || r.state.Progress == nil || *r.state.Progress < 0.99 || r.find.active || r.state.CanReturn {
		return
	}
	b := a.byID[r.key.bookID]
	if b == nil || a.bookStatus(b) == calibre.BookStatusRead {
		return
	}
	widgets.ButtonSized(c.Key("finish"), widgets.Secondary, nil, locales.ReaderMarkRead(), theme.ControlS).Disabled(a.loading).OnClick(func() {
		if b == a.byID[r.key.bookID] && r.key.library == a.readingLibrary() {
			a.setBookStatus(b, calibre.BookStatusRead)
		}
	})
}
