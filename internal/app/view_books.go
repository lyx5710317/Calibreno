package app

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/calibre"
	"dalibre/internal/catalog"
	"dalibre/internal/settings"
)

// The grid is a wall of floating shelves (Figma "01b · Library — Shelf"):
// each cell is a slot of a shelf, its book standing on a thin board under
// which its title sits.
const (
	shelfBayH   = 228 // the tallest cover, lifted, with air above it
	shelfPlankH = 12  // a board: lit top, front face, bottom lip
	shelfLabelH = 56
	// shelfReach is how far a slot's board and shadows reach past its cell,
	// over the cell's border and half the gap, so the boards of a row join.
	shelfReach = 6
	gridCellH  = shelfBayH + shelfPlankH + shelfLabelH + 4 // + the cell's border

	coverMinH, coverMaxH = 160, 210

	compactCoverW = 96
	compactCoverH = 134
	compactGap    = theme.Space4
	compactCellW  = compactCoverW + 4 // space for GridView's selection border
	compactCellH  = compactCoverH + 4
)

// shelf holds the books' view state and actions for the library or a reader.
type shelf struct {
	grid      *ui.GridState
	table     *ui.ListState
	tableSort *ui.SortOrder
	chosen    *ui.Selection[int64]
	cur       *int
	query     *catalog.Query
	// sorted is told when the list's header changed the order.
	sorted func()
	menu   func(b *calibre.Book) func(m *ui.Menu)
	cover  func(b *calibre.Book, height int) *ui.Bitmap
	open   func(b *calibre.Book)
	rating func(c *ui.Context, b *calibre.Book)
	status func(c *ui.Context, b *calibre.Book)
	// reader is the reader the book is on, for its obi; nil on a reader's own
	// page.
	reader func(b *calibre.Book) string
	// layout is the column layout the table was last given.
	layout *ui.TableLayout
}

// libraryShelf is the library's books.
func (a *App) libraryShelf() shelf {
	return shelf{
		grid: &a.grid, table: &a.table, tableSort: &a.tableSort, layout: &a.tableLayout, chosen: &a.chosen, cur: &a.cur, query: &a.query,
		sorted: a.saveSettings, menu: a.bookMenu, cover: a.cover,
		reader: func(b *calibre.Book) string { return a.readerName(b.ID) },
		open:   func(b *calibre.Book) { a.openBook(b, "") },
		rating: a.ratingCell,
		status: a.bookStatusCell,
	}
}

func (a *App) bookView(c *ui.Context, s shelf, shown []*calibre.Book) {
	mode := a.settings.BookView()
	if mode == settings.BookViewList {
		a.listView(c, s, shown)
		return
	}
	a.gridView(c, s, shown, mode == settings.BookViewCover)
}

func (a *App) gridView(c *ui.Context, s shelf, shown []*calibre.Book, coversOnly bool) {
	s.grid.Key = func(i int) any { return shown[i].ID }
	s.grid.Selection = s.chosen
	s.grid.Selected = s.cur
	s.grid.Label = func(i int) string { return shown[i].Title }
	base := c.Theme()
	tt := *base
	width, height := float32(theme.CardW), float32(gridCellH)
	if coversOnly {
		width, height = compactCellW, compactCellH
		tt.Spacing = compactGap / 2 // GridView uses two spacing units between cells.
	} else {
		// On the shelf a chosen book is pulled out, so its cell stays clear.
		tt.Accent, tt.InactiveAccent, tt.SurfaceHover, tt.SurfacePressed, tt.Border = ui.Transparent, ui.Transparent, ui.Transparent, ui.Transparent, ui.Transparent
		tt.Radius = 0
	}
	var g ui.Element
	ui.Themed(c, &tt).Grow(1).MinHeight(0).Background(ui.Transparent).AlignItems(ui.Stretch).Children(func() {
		g = ui.GridView(c, s.grid, len(shown), width, height, func(i int) {
			b := shown[i]
			if coversOnly {
				compactCoverSlot(c, s, b)
			} else {
				a.shelfSlot(c, s, base, b, i == len(shown)-1)
			}
		}).Grow(1).Margin(theme.Space8, theme.Space32, 0, theme.Space32).Label(locales.BooksLabel())
		if coversOnly {
			padding := compactGridPadding(g.LayoutBounds().W)
			g.PaddingEnd(padding).Draw(func(_ *ui.Painter, r ui.Rect) {
				// The width can change without changing the number of columns.
				// Rebuild when the padding computed from the old width no longer fits.
				if compactGridPadding(r.W) != padding {
					c.Invalidate()
				}
			})
		}
	})
	a.gridBounds = g.Bounds()
	if g.Submitted() {
		if i := *s.cur; i >= 0 && i < len(shown) {
			s.open(shown[i])
		}
	}
}

// compactGridPadding keeps the cells at a fixed pitch and clears the overlay scrollbar.
func compactGridPadding(viewportWidth float32) float32 {
	available := viewportWidth - theme.Space8
	cols := max(1, int((available+compactGap)/(compactCellW+compactGap)))
	used := float32(cols)*compactCellW + float32(cols-1)*compactGap
	return max(0, viewportWidth-used)
}

func compactCoverSlot(c *ui.Context, s shelf, b *calibre.Book) {
	ui.Column(c).Fill().Center().Tooltip(b.Title).ContextMenu(s.menu(b)).Children(func() {
		bmp := s.cover(b, compactCoverH*2)
		w, h := float32(compactCoverW), float32(compactCoverH)
		if bmp != nil {
			bw, bh := bmp.Size()
			if bw > 0 && bh > 0 {
				scale := min(w/float32(bw), h/float32(bh))
				w, h = float32(bw)*scale, float32(bh)*scale
			}
		}
		coverOf(c, b, bmp, w, h, false)
	})
}

// shelfSlot builds a book standing on its board, with its title below; the
// last one's board runs on to the end of the shelf.
func (a *App) shelfSlot(c *ui.Context, s shelf, base *ui.Theme, b *calibre.Book, last bool) {
	p := pal()
	ink := ui.RGBA(26, 23, 18, 1)
	if p.Dark {
		ink = ui.RGBA(0, 0, 0, 1)
	}
	chosen := s.chosen.Has(b.ID)
	// The menu takes the theme current where ContextMenu is called, so it
	// goes on an element built inside the base theme, not the grid's
	// (whose clear Accent would wash out the highlighted item).
	slot := ui.Themed(c, base).Fill().Background(ui.Transparent).AlignItems(ui.Stretch)
	// Where the slot stands in its row, from where it and the grid stood
	// in the last frame: the shelf's ends fade its shadow out.
	var ends shelfEnds
	ends.right = -shelfReach
	if r, g := slot.Bounds(), a.gridBounds; g.W > 0 && r.W > 0 {
		ends.first = r.X-g.X < theme.CardW/2
		ends.last = last || g.X+g.W-r.X-r.W < theme.CardW/2
		if last {
			// The board runs on to the end of the shelf: the grid's
			// right edge.
			ends.right = min(ends.right, -(g.X + g.W - r.X - r.W))
		}
		ends.width = r.W + shelfReach - ends.right
	}
	slot.Children(func() {
		a.shelfSlotBody(c, s, b, chosen, ends, ink)
	})
}

// shelfEnds is where a slot stands on its shelf: whether it begins or
// ends the row, how far its board reaches past it on the right, and the
// board's width (0 while unknown).
type shelfEnds struct {
	first, last  bool
	right, width float32
}

// shelfShadowFade is how far in from a shelf's ends its shadow fades in.
const shelfShadowFade = 28

func (a *App) shelfSlotBody(c *ui.Context, s shelf, b *calibre.Book, chosen bool, ends shelfEnds, ink ui.Color) {
	right := ends.right
	p := pal()
	slot := ui.Column(c).Grow(1).ContextMenu(s.menu(b))
	var lift float32
	switch {
	case chosen:
		lift = theme.Space12
	case slot.Hovered():
		lift = theme.Space4
	}
	slot.Children(func() {
		ui.Column(c).Height(shelfBayH).Justify(ui.End).AlignItems(ui.Center).Padding(0, 0, lift, 0).Children(func() {
			bmp := s.cover(b, theme.CoverH*2)
			cov := coverObi(c, b, bmp, theme.CoverW, shelfCoverH(bmp), false, s.readerOf(b))
			if lift > 0 {
				cov.Shadow(0, 14, 22, -6, ink.Alpha(0.26))
			}
		})
		ui.Box(c).Height(shelfPlankH).Children(func() {
			ui.Column(c).Absolute().Top(0).Bottom(0).Left(-shelfReach).Right(right).PassThrough().Children(func() {
				ui.Box(c).Height(3).Background(p.PlankTop)
				ui.Box(c).Grow(1).Background(p.PlankFace)
				ui.Box(c).Height(2).Background(p.PlankEdge)
			})
			if chosen {
				ui.Row(c).Absolute().Top(5).Left(0).Right(0).Justify(ui.Center).PassThrough().Children(func() {
					ui.Box(c).Size(24, 2).Radius(1).Background(p.Accent)
				})
			}
		})
		ui.Column(c).Grow(1).Padding(theme.Space16, 0, 0, 0).AlignItems(ui.Center).Children(func() {
			// The soft shadow the board casts on the wall below it, faded
			// out at the shelf's ends rather than cut off in a line.
			shadow := ui.Box(c).Absolute().Top(0).Height(18).Left(-shelfReach).Right(right).PassThrough().LinearGradient(ui.LinearGradient{
				Angle: 180, Stops: []ui.GradientStop{{Color: ink.Alpha(0.10), At: 0}, {Color: ink.Alpha(0.03), At: 0.4}, {Color: ink.Alpha(0), At: 1}},
			})
			if ends.width > 0 && (ends.first || ends.last) {
				f := min(shelfShadowFade/ends.width, 0.5)
				black := ui.RGB(0, 0, 0)
				stops := []ui.GradientStop{{Color: black, At: 0}, {Color: black, At: 1}}
				if ends.first {
					stops = append([]ui.GradientStop{{Color: ui.Transparent, At: 0}, {Color: black, At: f}}, stops[1:]...)
				}
				if ends.last {
					stops = append(stops[:len(stops)-1], ui.GradientStop{Color: black, At: 1 - f}, ui.GradientStop{Color: ui.Transparent, At: 1})
				}
				shadow.MaskLinearGradient(ui.LinearGradient{Angle: 90, Stops: stops})
			}
			// As wide as the cover, under it.
			ui.Column(c).Width(theme.CoverW).Gap(theme.Space2).AlignItems(ui.Stretch).Children(func() {
				ui.Row(c).Height(18).Gap(theme.Space4).AlignItems(ui.Center).Children(func() {
					title := ui.Text(c, b.Title).FontWeight(500).FontSize(13).FixedLineHeight(18).
						MinWidth(0).Shrink(1).SingleLine().Tooltip(b.Title)
					if chosen {
						title.TextColor(p.TextAccent)
					}
					if s.status != nil && !a.settings.HideGridBookStatus {
						if status := a.bookStatus(b); status != "" {
							bookStatusBadge(c, status)
						}
					}
				})
				ui.Text(c, strings.Join(b.Authors, ", ")).FontSize(12).TextColor(p.TextTertiary).SingleLine()
			})
		})
	})
}

// shelfCoverH is how high a cover stands at the shelf's width: as its
// image is, within bounds, so books differ in height as real ones do.
func shelfCoverH(bmp *ui.Bitmap) float32 {
	if bmp == nil {
		return theme.CoverH
	}
	w, h := bmp.Size()
	if w <= 0 {
		return theme.CoverH
	}
	return min(max(theme.CoverW*float32(h)/float32(w), coverMinH), coverMaxH)
}

// tableColumns are the columns the list view shows by default, titled in
// the current language; the action dialogs show these.
func tableColumns() []ui.TableColumn {
	return []ui.TableColumn{
		{ID: "cover", Width: 44, Fixed: true},
		{ID: "title", Title: locales.CommonTitle(), Sortable: true, MinWidth: 160, RowHeader: true},
		{ID: "author", Title: locales.CommonAuthor(), Width: 130, Sortable: true},
		{ID: "series", Title: locales.CommonSeries(), Width: 110, Sortable: true},
		{ID: "rating", Title: locales.CommonRating(), Width: 90, MinWidth: 90, Sortable: true},
		{ID: "formats", Title: locales.BooksColFormats(), Width: 140},
		{ID: "size", Title: locales.BooksColSize(), Width: 76, Align: ui.End, Sortable: true},
		{ID: "added", Title: locales.BooksColAdded(), Width: 96, Align: ui.End, Sortable: true},
	}
}

// moreColumns are the list view's columns it hides until the user shows
// them from its header's menu.
func moreColumns() []ui.TableColumn {
	return []ui.TableColumn{
		{ID: "publisher", Title: locales.CommonPublisher(), Width: 140},
		{ID: "tags", Title: locales.CommonTags(), Width: 160},
		{ID: "language", Title: locales.CommonLanguage(), Width: 90},
		{ID: "published", Title: locales.CommonPublished(), Width: 96, Align: ui.End, Sortable: true},
		{ID: "modified", Title: locales.MainSortModified(), Width: 96, Align: ui.End, Sortable: true},
	}
}

var columnSort = map[string]catalog.SortKey{
	"title": catalog.SortTitle, "author": catalog.SortAuthor, "series": catalog.SortSeries, "rating": catalog.SortRating,
	"size": catalog.SortSize, "added": catalog.SortDateAdded, "published": catalog.SortPublished, "modified": catalog.SortModified,
}

// columnShown reports whether the list shows the column: as the user
// chose, else as it does by default. Title always shows.
func (a *App) columnShown(col ui.TableColumn, byDefault bool) bool {
	if col.Fixed || col.RowHeader {
		return true
	}
	if on, ok := a.settings.ListColumns.Show[col.ID]; ok {
		return on
	}
	return byDefault
}

// listColumns are the columns the list shows.
func (a *App) listColumns(defaults []ui.TableColumn) []ui.TableColumn {
	count := len(defaults)
	var cols []ui.TableColumn
	for i, col := range append(defaults, moreColumns()...) {
		if a.columnShown(col, i < count) {
			cols = append(cols, col)
		}
	}
	return cols
}

// columnsMenu is the list header's menu: a column to show or hide each,
// and Reset columns.
func (a *App) columnsMenu(m *ui.Menu, defaults []ui.TableColumn) {
	count := len(defaults)
	for i, col := range append(defaults, moreColumns()...) {
		if col.Fixed {
			continue
		}
		if i == count {
			m.Separator()
		}
		on := a.columnShown(col, i < count)
		it := m.Item(col.Title).Checked(on)
		if col.RowHeader {
			it.Disabled(true)
			continue
		}
		if it.Chosen() {
			lc := &a.settings.ListColumns
			if lc.Show == nil {
				lc.Show = map[string]bool{}
			}
			lc.Show[col.ID] = !on
			a.saveSettings()
		}
	}
	m.Separator()
	if m.Item(locales.BooksMenuResetColumns()).Icon(icons.Menu(icons.Refresh)).Chosen() {
		a.settings.ListColumns = settings.ListColumns{}
		a.saveSettings()
	}
}

// keepHidden is the order the table gave the columns it shows, with each
// column hidden in old after the one it followed there, so a column shown
// again comes back to its place.
func keepHidden(old, shown []string) []string {
	out := slices.Clone(shown)
	for i, id := range old {
		if slices.Contains(shown, id) {
			continue
		}
		at := 0
		if i > 0 {
			at = slices.Index(out, old[i-1]) + 1
		}
		out = slices.Insert(out, at, id)
	}
	return out
}

func (a *App) listView(c *ui.Context, s shelf, shown []*calibre.Book) {
	// The header shows the order the toolbar's menu chose, and sets it.
	*s.tableSort = ui.SortOrder{Descending: s.query.Descending}
	for id, k := range columnSort {
		if k == s.query.Sort {
			s.tableSort.Column = id
		}
	}
	before := *s.tableSort
	a.columnsLayout(s)
	defaults := tableColumns()
	if s.status != nil {
		afterRating := slices.IndexFunc(defaults, func(col ui.TableColumn) bool { return col.ID == "rating" }) + 1
		defaults = slices.Insert(defaults, afterRating, ui.TableColumn{
			ID: bookStatusColumn, Title: locales.CommonBookStatus(), Width: 136, MinWidth: 128,
		})
	}
	cols := a.listColumns(defaults)
	s.table.Key = func(i int) any { return shown[i].ID }
	s.table.Selection = s.chosen
	s.table.Selected = s.cur
	s.table.Sort = s.tableSort
	s.table.RoundRows = true
	s.table.Label = func(i int) string { return shown[i].Title }
	s.table.CellMenu = func(m *ui.Menu, row, col int) { s.menu(shown[row])(m) }
	s.table.HeaderMenu = func(m *ui.Menu, _ int) { a.columnsMenu(m, defaults) }
	// Chosen rows in the design's tint (bg/selected) with the usual text,
	// rather than the accent with white text, so every column stays legible.
	tt := *c.Theme()
	tt.Accent, tt.InactiveAccent, tt.AccentText = pal().Selected, pal().Selected, pal().Text
	var t ui.Element
	ui.Themed(c, &tt).Grow(1).MinHeight(0).Background(ui.Transparent).Margin(0, theme.Space24, theme.Space24, theme.Space24).AlignItems(ui.Stretch).Children(func() {
		t = ui.Table(c, s.table, cols, len(shown), func(row, col int) {
			s.bookCell(c, shown[row], cols[col].ID)
		}).Grow(1).Label(locales.BooksLabel())
	})
	if t.Submitted() {
		if i := *s.cur; i >= 0 && i < len(shown) {
			s.open(shown[i])
		}
	}
	if *s.tableSort != before {
		if k, ok := columnSort[s.tableSort.Column]; ok {
			s.query.Sort, s.query.Descending = k, s.tableSort.Descending
			if s.sorted != nil {
				s.sorted()
			}
		}
	}
	a.columnsLayout(s)
}

// columnsLayout gives the list the layout of its columns the settings
// keep, which the library and the readers share, after keeping in them
// what the user changed in the table since it was last given one.
func (a *App) columnsLayout(s shelf) {
	lc := &a.settings.ListColumns
	if l := s.table.Columns; !slices.Equal(l.Order, s.layout.Order) || !maps.Equal(l.Widths, s.layout.Widths) {
		if !slices.Equal(l.Order, s.layout.Order) {
			lc.Order = keepHidden(lc.Order, l.Order)
		}
		if !maps.Equal(l.Widths, s.layout.Widths) {
			lc.Widths = l.Widths
		}
		a.saveSettingsSoon()
	}
	if s.status != nil && !slices.Contains(lc.Order, bookStatusColumn) {
		if rating := slices.Index(lc.Order, "rating"); rating >= 0 {
			lc.Order = slices.Insert(slices.Clone(lc.Order), rating+1, bookStatusColumn)
			a.saveSettingsSoon()
		}
	}
	s.table.Columns = ui.TableLayout{Order: lc.Order, Widths: lc.Widths}
	*s.layout = s.table.Columns
}

// bookCell is the cell of the list's column id for b.
func (s shelf) bookCell(c *ui.Context, b *calibre.Book, id string) {
	switch id {
	case "cover":
		ui.Box(c).Padding(theme.Space6, 0).Children(func() { coverOf(c, b, s.cover(b, 80), 28, 40, true) })
	case "title":
		ui.Column(c).Gap(theme.Space2).MinWidth(0).Children(func() {
			ui.Text(c, b.Title).FontWeight(500).SingleLine()
			sub := ""
			if !b.Pubdate.IsZero() {
				sub = fmt.Sprint(b.Pubdate.Year())
			}
			if b.Publisher != "" {
				sub = strings.TrimPrefix(sub+" · "+b.Publisher, " · ")
			}
			if sub != "" {
				ui.Text(c, sub).FontSize(12).TextColor(pal().TextTertiary).SingleLine()
			}
		})
	case "author":
		ui.Text(c, strings.Join(b.Authors, ", ")).SingleLine()
	case "series":
		if b.Series != "" {
			ui.Text(c, locales.BooksSeriesIndex(b.Series, seriesIndex(b.SeriesIndex))).TextColor(pal().TextSecondary).SingleLine()
		} else {
			dash(c)
		}
	case "rating":
		if s.rating != nil {
			s.rating(c, b)
		} else {
			widgets.Stars(c, b.Rating, 12)
		}
	case bookStatusColumn:
		s.status(c, b)
	case "formats":
		ui.Row(c).Gap(theme.Space4).Children(func() {
			for _, f := range b.Formats {
				widgets.FormatBadge(c.Key(f), f, false)
			}
			if r := s.readerOf(b); r != "" {
				widgets.ReaderTag(c.Key("reader"), r)
			}
		})
	case "size":
		monoCell(c, humanSize(b.Size))
	case "added":
		monoCell(c, isoDate(b.Timestamp))
	case "publisher":
		secondaryCell(c, b.Publisher)
	case "tags":
		if len(b.Tags) == 0 {
			dash(c)
			return
		}
		// The first tag, as the Tag component shows it, then how many more.
		ui.Row(c).Gap(theme.Space4).MinWidth(0).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Height(24).Shrink(1).MinWidth(0).Radius(theme.RadiusFull).AlignItems(ui.Center).Padding(0, theme.Space8).Background(pal().Subtle).Children(func() {
				ui.Text(c, b.Tags[0]).FontSize(12).FontWeight(500).TextColor(pal().TextSecondary).SingleLine().Shrink(1).MinWidth(0)
			})
			if n := len(b.Tags) - 1; n > 0 {
				ui.Text(c, fmt.Sprintf("+%d", n)).FontSize(12).TextColor(pal().TextTertiary).NoWrap()
			}
		})
	case "language":
		langs := make([]string, len(b.Languages))
		for i, l := range b.Languages {
			langs[i] = languageName(l)
		}
		secondaryCell(c, strings.Join(langs, ", "))
	case "published":
		// A publication date is a day, not an instant: shown as stored.
		if b.Pubdate.IsZero() {
			monoCell(c, "—")
		} else {
			monoCell(c, b.Pubdate.Format("2006-01-02"))
		}
	case "modified":
		monoCell(c, isoDate(b.LastModified))
	}
}

func dash(c *ui.Context) { ui.Text(c, "—").TextColor(pal().TextTertiary) }

func secondaryCell(c *ui.Context, s string) {
	if s == "" {
		dash(c)
		return
	}
	ui.Text(c, s).TextColor(pal().TextSecondary).SingleLine()
}

func monoCell(c *ui.Context, s string) {
	ui.Text(c, s).Font(theme.FontMono).FontSize(12).TextColor(pal().TextSecondary).NoWrap()
}

// bookMenu is the context menu of a book, in the grid and the list.
func (a *App) bookMenu(b *calibre.Book) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		ids := a.selectedIDs()
		if !containsID(ids, b.ID) {
			ids = []int64{b.ID}
		}
		many := len(ids) > 1
		if !many {
			if m.Item(locales.CommonOpen()).Icon(icons.Menu(icons.BookOpen)).Trailing("Enter").Chosen() {
				a.openBook(b, "")
			}
			if isReaderFormat(preferredBookFormat(b.Formats)) && m.Item(locales.ReaderOpenExternal()).Icon(icons.Menu(icons.External)).Chosen() {
				a.openBookExternally(b, "")
			}
			if m.Item(locales.BooksMenuEditMetadata()).Icon(icons.Menu(icons.Pencil)).Trailing(shortcutLabel("⌘I", "Ctrl+I")).Chosen() {
				a.openEditor(b)
			}
			if editorFormat(b) != "" && m.Item(locales.EditorMenuEditBook()).Icon(icons.Menu(icons.File)).Trailing(shortcutLabel("⌘E", "Ctrl+E")).Chosen() {
				a.editBook(b, "")
			}
			a.conversionMenuItem(m, b, "")
		}
		if m.Item(locales.LibraryOrganize()).Icon(icons.Menu(icons.Pencil)).Disabled(!a.canOrganize()).Chosen() {
			a.organizeBooks(ids)
		}
		a.pluginActions(m, ids)
		if dev := a.connectedDevice(); dev != nil {
			info := dev.Info()
			if !isKOReader(info.App) {
				if m.Item(locales.WirelessSendTo(info.Name)).Icon(icons.Menu(icons.Wifi)).
					Disabled(a.device.sending > 0 || !a.libraryReady()).Chosen() {
					a.sendToDevice(dev, ids)
				}
			}
			if on := a.onDevice(ids); len(on) > 0 {
				item := m.Item(locales.WirelessRemoveFrom(info.Name)).Icon(icons.Menu(icons.Trash))
				if a.device.sending > 0 {
					item.Disabled(true)
				}
				if item.Chosen() {
					a.removeFromDevice(on)
				}
			}
		}
		a.readerMenuItems(m, ids)
		a.bookFileActions(m, ids)
		if !many {
			a.shareMenu(m, b)
			if m.Item(locales.CommonShowInFolder()).Icon(icons.Menu(icons.Folder)).Chosen() {
				a.revealBook(b)
			}
			if a.libID != "" && m.Item(locales.LinkCopyItem()).Icon(icons.Menu(icons.Link)).Chosen() {
				a.copyLink(b)
			}
		}
		m.Separator()
		del := locales.CommonRemoveFromLibrary()
		if many {
			del = locales.BooksMenuRemoveMany(len(ids))
		}
		if m.Item(del).Icon(icons.Menu(icons.Trash)).Danger().Trailing("Del").Chosen() {
			a.askDelete(ids)
		}
	}
}

// The context menu and detail panel operate on the same book files.
func (a *App) bookFileActions(m *ui.Menu, ids []int64) {
	a.readingTransferMenu(m, ids)
	if m.Item(locales.ExportMenu()).Icon(icons.Menu(icons.Download)).Disabled(!a.libraryReady()).Chosen() {
		a.openExport(ids)
	}
	if a.connection(sectionDAV).Enabled && m.Item(locales.CloudBackup()).Icon(icons.Menu(icons.Upload)).Disabled(!a.canOpenCloud(ids, false)).Chosen() {
		a.openCloud(ids, false)
	}
}

func containsID(ids []int64, id int64) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func seriesIndex(f float64) string {
	if f == float64(int64(f)) {
		return fmt.Sprint(int64(f))
	}
	return fmt.Sprintf("%.1f", f)
}

func humanSize(n int64) string {
	switch {
	case n <= 0:
		return "—"
	case n < 1<<20:
		return fmt.Sprintf("%d KB", (n+1023)/1024)
	case n < 1<<30:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
}

func isoDate(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.Local().Format("2006-01-02")
}

// readerOf is the reader b is on, for its obi; "" for none.
func (s shelf) readerOf(b *calibre.Book) string {
	if s.reader == nil {
		return ""
	}
	return s.reader(b)
}
