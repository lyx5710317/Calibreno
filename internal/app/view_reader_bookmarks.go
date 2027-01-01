package app

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/readingstate"
)

func (r *bookReader) bookmarkNotice(c *ui.Context) {
	b := &r.bookmarks
	if b.invalid != "" {
		for _, item := range b.items {
			if item.Locator != b.invalid {
				continue
			}
			ui.Column(c.Key("invalid")).Padding(12).Gap(6).Background(pal().SurfaceRaised).AlignItems(ui.Stretch).Children(func() {
				serviceMessage(c, locales.ReadingBookmarkInvalid(), true)
				ui.Row(c).Gap(8).Children(func() {
					widgets.Button(c, widgets.Secondary, nil, locales.CommonCancel()).OnClick(r.clearBookmarkError)
					widgets.Button(c, widgets.Primary, nil, locales.ReadingApproximate()).OnClick(func() { r.visitBookmark(item, true) })
				})
			})
			return
		}
	}
	if !b.failed && b.undo == nil {
		return
	}
	ui.Row(c.Key("undo-bookmark")).Padding(6, 16).Gap(8).AlignItems(ui.Center).Background(pal().SurfaceRaised).Children(func() {
		if b.failed {
			ui.Text(c, locales.ReadingStorageError()).FontSize(12).Grow(1).TextColor(pal().Warning.FG)
		} else {
			ui.Text(c, locales.ReadingBookmarkRemoved()).FontSize(13).Grow(1)
			widgets.ButtonSized(c, widgets.Ghost, nil, locales.CommonUndo(), theme.ControlS).Disabled(b.busy).OnClick(func() {
				if b.undo != nil {
					r.changeBookmark(*b.undo, false)
				}
			})
		}
		widgets.IconButton(c, icons.X, locales.ReadingClosePanel(), false).OnClick(func() { b.undo = nil; b.failed = false })
	})
}

func (b *readerBookmarks) results() []readingstate.Bookmark {
	q := strings.ToLower(strings.TrimSpace(b.query))
	items := slices.DeleteFunc(slices.Clone(b.items), func(item readingstate.Bookmark) bool {
		return q != "" && !strings.Contains(strings.ToLower(item.Chapter+" "+item.Excerpt+" "+progressLabel(item.Fraction)), q)
	})
	if b.order == orderNewest || b.order == orderOldest {
		slices.SortStableFunc(items, func(a, other readingstate.Bookmark) int {
			if b.order == orderOldest {
				return cmp.Compare(a.Created, other.Created)
			}
			return cmp.Compare(other.Created, a.Created)
		})
	}
	return items
}

func (r *bookReader) bookmarksPanel(c *ui.Context) {
	b := &r.bookmarks
	_, marked := r.currentBookmark()
	items := b.results()
	ui.Column(c).Padding(10, 16, 0, 16).Gap(6).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
			ui.Text(c, locales.ReadingBookmarks()+"  "+strconv.Itoa(len(items))).FontSize(14).FontWeight(600).Grow(1)
			readingSortButton(c.Key("sort"), b.order, orderPosition, len(b.items), func(order readerListOrder) {
				b.order = order
				b.scroll.Y = 0
			})
			r.readingExportButton(c.Key("export-bookmarks"), sectionBookmarks, len(items))
			if marked {
				widgets.IconButton(c.Key("marked"), icons.Check, locales.ReadingBookmarked(), true).Tooltip(locales.ReadingRemoveBookmark()).Disabled(b.busy).OnClick(r.toggleBookmark)
			} else {
				widgets.IconButton(c.Key("add"), icons.Plus, locales.ReadingAddBookmark(), false).Disabled(!r.canBookmark()).OnClick(r.toggleBookmark)
			}
		})
		if len(b.items) > 0 || b.query != "" {
			if ui.TextInput(c.Key("search-bookmarks"), &b.query).Placeholder(locales.ReadingBookmarkSearch()).Label(locales.ReadingBookmarkSearch()).Changed() {
				b.scroll.Y = 0
			}
		}
	})
	if t := &r.tools; t.message != "" {
		ui.Column(c).Padding(theme.Space6, theme.Space16).Children(func() { serviceMessage(c, t.message, t.bad) })
	}
	r.bookmarkNotice(c)
	if len(items) == 0 && !b.busy {
		ui.Column(c).Grow(1).Center().Gap(10).Padding(16).Children(func() {
			ui.Icon(c, icons.Bookmark).FontSize(28).TextColor(pal().IconMuted)
			if b.query != "" {
				ui.Text(c, locales.ReadingNoResults()).FontSize(14)
				widgets.Button(c, widgets.Secondary, nil, locales.MainClearFilters()).OnClick(func() { b.query = ""; b.scroll.Y = 0 })
			} else {
				ui.Text(c, locales.ReadingNoBookmarks()).FontWeight(600).FontSize(15)
				ui.Text(c, locales.ReadingBookmarkHint()).FontSize(13).TextColor(pal().TextSecondary)
			}
		})
		return
	}
	ui.Scroll(c.Key("bookmark-list")).TrackScroll(&b.scroll).Grow(1).MinHeight(0).Padding(12, 16).Gap(5).AlignItems(ui.Stretch).Children(func() {
		for _, item := range items {
			ctx := c.Key(item.Locator)
			current := item.Locator == r.state.Locator
			title := item.Chapter
			if title == "" {
				title = locales.ReadingPromptProgress()
			}
			tag := title + " · " + progressLabel(item.Fraction)
			row := ui.Row(ctx).Padding(7, 8).Gap(6).AlignItems(ui.Start).Radius(7)
			fg := pal().Text
			if current {
				row.Background(pal().Selected)
				fg = pal().TextAccent
			} else if row.Hovered() {
				row.Background(pal().Hover)
			}
			row.Children(func() {
				ui.ButtonBase(ctx.Key("jump")).Column().Grow(1).MinWidth(0).AlignItems(ui.Stretch).Gap(4).Label(tag).Tooltip(tag).OnClick(func() { r.visitBookmark(item, false) }).Children(func() {
					ui.Row(ctx).Height(28).Gap(7).AlignItems(ui.Center).Children(func() {
						ui.Icon(ctx, icons.Bookmark).FontSize(15).TextColor(fg)
						ui.Text(ctx, title).FontSize(14).FontWeight(500).TextColor(fg).Grow(1).MinWidth(0).SingleLine()
						ui.Text(ctx, progressLabel(item.Fraction)).FontSize(12).TextColor(pal().TextSecondary)
					})
					if item.Excerpt != "" {
						ui.Text(ctx, item.Excerpt).FontSize(13).MaxLines(2).TextColor(pal().TextSecondary)
					}
				})
				b.menu.show(ctx, item.Locator, tag, true, func(closeMenu func()) {
					if item.Excerpt != "" {
						widgets.Button(ctx, widgets.Ghost, icons.Copy, locales.ReadingCopySelected()).Justify(ui.Start).OnClick(func() { closeMenu(); copyText(item.Excerpt) })
					}
					widgets.Button(ctx, widgets.Ghost, icons.Trash, locales.ReadingRemoveBookmark()).Justify(ui.Start).Disabled(b.busy).OnClick(func() { closeMenu(); r.changeBookmark(item, true) })
				})
			})
		}
	})
}
