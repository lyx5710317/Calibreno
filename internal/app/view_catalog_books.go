package app

import (
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/calibre"
	"dalibre/internal/plugin"
	"dalibre/internal/settings"
)

type catalogLayout struct {
	list    ui.ListState
	columns int
	rows    []catalogRow
}

// A row is either a navigation entry or a run of consecutive books.
type catalogRow struct {
	first, end int
}

func catalogCardMetrics(mode settings.BookView) (width, gap float32) {
	if mode == settings.BookViewCover {
		return compactCellW, compactGap
	}
	return theme.CardW, theme.Space12
}

func catalogColumns(mode settings.BookView, width float32) int {
	if mode == settings.BookViewList {
		return 1
	}
	cardWidth, gap := catalogCardMetrics(mode)
	available := width - 2*theme.Space24 - theme.Space8
	return max(1, int((available+gap)/(cardWidth+gap)))
}

func (l *catalogLayout) arrange(items []catalogItem, columns int) {
	if len(l.rows) > 0 && l.columns == columns && l.rows[len(l.rows)-1].end == len(items) {
		return
	}
	anchor := -1
	if l.columns != columns && len(l.rows) > 0 {
		first, last := l.list.Visible()
		if first <= last && first < len(l.rows) {
			anchor = l.rows[first].first
		}
	}
	l.columns = columns
	l.rows = l.rows[:0]
	for first := 0; first < len(items); {
		end := first + 1
		if items[first].nav == nil {
			for end < min(len(items), first+columns) && items[end].nav == nil {
				end++
			}
		}
		l.rows = append(l.rows, catalogRow{first, end})
		first = end
	}
	if anchor >= 0 && anchor < len(items) {
		row := sort.Search(len(l.rows), func(i int) bool { return l.rows[i].end > anchor })
		l.list.ScrollTo(row, ui.Start)
	}
}

// A single scrollable list keeps mixed navigation and book entries in
// server order.
func (a *App) catalogResults(c *ui.Context, p *plugin.Plugin, fs *feedState) {
	mode := a.settings.OPDS.BookView()
	pane := ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).AlignItems(ui.Stretch)
	width := pane.LayoutBounds().W
	if width == 0 {
		width, _ = c.Size()
		width -= theme.SidebarWidth
		if a.detailShown() {
			width -= theme.DetailWidth
		}
	}
	columns := catalogColumns(mode, width)
	if mode != settings.BookViewList {
		pane.Draw(func(_ *ui.Painter, r ui.Rect) {
			if catalogColumns(mode, r.W) != columns {
				c.Invalidate()
			}
		})
	}
	layout := &fs.layout
	firstVisible, lastVisible := layout.list.Visible()
	if layout.columns != columns {
		// The previous viewport refers to a different grouping of books.
		// Prime only the first row while the list gets its first measurement.
		if layout.columns == 0 {
			firstVisible, lastVisible = 0, 0
		} else {
			lastVisible = -1
			c.Invalidate()
		}
	}
	layout.arrange(fs.items, columns)
	rows := layout.rows
	source := p.Manifest.ID
	count := len(rows)
	if fs.next != "" {
		count++
	}
	layout.list.Key = func(i int) any {
		if i < len(rows) {
			return rows[i].first
		}
		return len(fs.items)
	}
	pane.Children(func() {
		ui.List(c, &layout.list, count, func(i int) {
			if i == len(rows) {
				a.catalogNextPage(c, fs)
				return
			}
			row := rows[i]
			item := fs.items[row.first]
			// The toolkit can build offscreen rows to measure them. Only the
			// laid-out viewport should initiate a remote artwork request.
			inView := firstVisible <= i && i <= lastVisible
			switch {
			case item.nav != nil:
				a.catalogEntry(c, item.entry, item.nav, a.cp.native)
			case mode == settings.BookViewList:
				bmp := a.catalogCover(source, item.result, inView)
				a.resultRowWithCover(c, p, item.result, bmp)
			default:
				_, gap := catalogCardMetrics(mode)
				ui.Row(c).Gap(gap).AlignItems(ui.Stretch).Children(func() {
					for j := row.first; j < row.end; j++ {
						book := fs.items[j].result
						a.catalogBookCard(c.Key(j), p, book, a.catalogCover(source, book, inView), mode)
					}
				})
			}
		}).Grow(1).MinHeight(0).Padding(0, theme.Space24, theme.Space24, theme.Space24).
			Gap(theme.Space4).AlignItems(ui.Stretch)
	})
}

func (a *App) catalogCover(source string, r plugin.Result, inView bool) *ui.Bitmap {
	if inView {
		return a.resultCover(source, r)
	}
	if cached := a.gb.covers[r.Cover]; cached != nil {
		return cached.bmp
	}
	return nil
}

func (a *App) catalogBookCard(c *ui.Context, p *plugin.Plugin, r plugin.Result, bmp *ui.Bitmap, mode settings.BookView) {
	source := p.Manifest.ID
	selected := a.gb.selected != nil && a.gb.selected.source == source && a.gb.selected.result.ID == r.ID
	coversOnly := mode == settings.BookViewCover
	width, _ := catalogCardMetrics(mode)
	card := ui.ButtonBase(c).Width(width).Shrink(0).Radius(theme.RadiusSM).
		Justify(ui.Center).AlignItems(ui.Center).Label(r.Title).Tooltip(r.Title).AccessSelected(selected)
	if coversOnly {
		card.Height(compactCellH)
	} else {
		card.Padding(theme.Space8, theme.Space8).Radius(theme.RadiusMD)
	}
	switch {
	case selected:
		card.Background(pal().Selected).Border(1, pal().BorderSelected)
	case card.Hovered():
		card.Background(pal().Hover)
	}
	card.OnClick(func() { a.gbSelect(source, r) }).ContextMenu(func(m *ui.Menu) {
		a.catalogBookMenu(m, p, a.gbFull(source, r))
	}).Children(func() {
		w, h := float32(theme.CoverW), float32(theme.CoverH)
		if coversOnly {
			w, h = compactCoverW, compactCoverH
		}
		ui.Column(c).Gap(theme.Space6).AlignItems(ui.Stretch).Children(func() {
			ui.Box(c).Size(w, h).Center().Children(func() {
				cw, ch := w, h
				if bmp != nil {
					bw, bh := bmp.Size()
					if bw > 0 && bh > 0 {
						scale := min(w/float32(bw), h/float32(bh))
						cw, ch = float32(bw)*scale, float32(bh)*scale
					}
				}
				coverOf(c, &calibre.Book{Title: r.Title, Authors: r.Authors}, bmp, cw, ch, false)
			})
			if !coversOnly {
				ui.Column(c).Width(w).Gap(theme.Space2).AlignItems(ui.Stretch).Children(func() {
					ui.Row(c).Height(18).Gap(theme.Space4).AlignItems(ui.Center).Children(func() {
						title := ui.Text(c, r.Title).MinWidth(0).Shrink(1).SingleLine().FontSize(13).FontWeight(500)
						if selected {
							title.TextColor(pal().TextAccent)
						}
						if r.BookStatus != "" {
							bookStatusBadge(c, calibre.BookStatus(r.BookStatus))
						}
					})
					ui.Text(c, strings.Join(r.Authors, ", ")).Height(16).FontSize(12).TextColor(pal().TextTertiary).SingleLine()
				})
			}
		})
	})
}

func (a *App) catalogBookMenu(m *ui.Menu, p *plugin.Plugin, r plugin.Result) {
	if id := a.inLibrary(r); id != 0 {
		if m.Item(locales.GetBooksInLibraryShowButton()).Icon(icons.Menu(icons.CheckCircle)).Chosen() {
			a.showInLibrary(id)
		}
		return
	}
	if d := a.downloadOf(p.Manifest.ID, r); d != nil && !d.finished {
		m.Item(locales.GetBooksDownloading(d.progressText())).Disabled(true)
		if m.Item(locales.CommonCancel()).Chosen() {
			d.cancel()
		}
		return
	}
	for _, f := range r.Formats {
		if m.Item(locales.GetBooksGetFormat(f.Format)).ID(f.Format).Icon(icons.Menu(icons.Download)).Chosen() {
			a.getBook(p, r, f.Format)
		}
	}
}
