package app

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
)

const (
	readerSidebarWidth = 360
	readerSidebarMin   = 320
	readerSidebarMax   = 640
	readerPageMin      = 300
)

// Keep the reading pane and footer in the same column. A temporary
// constraint (such as snapping the window) never changes the preference.
func clampSidebarWidth(width, window float32) float32 {
	return min(window, max(readerSidebarMin, min(width, readerSidebarMax, window-readerPageMin)))
}

func (r *bookReader) sidebarWidth(window float32) float32 {
	if r.sidebarDrag != 0 {
		return clampSidebarWidth(r.sidebarDrag, window)
	}
	w := r.a.settings.ReaderSidebarWidth
	if w < readerSidebarMin || w > readerSidebarMax {
		w = readerSidebarWidth
	}
	return clampSidebarWidth(float32(w), window)
}

func (r *bookReader) rememberSidebarWidth(width int) {
	if width == readerSidebarWidth {
		width = 0
	}
	if r.a.settings.ReaderSidebarWidth == width {
		return
	}
	r.a.settings.ReaderSidebarWidth = width
	_ = r.a.settings.Save()
}

// The WebView owns the pixels on the book side. Keep the entire hit
// target inside the sidebar and draw just its leading edge.
func (r *bookReader) sidebarDivider(c *ui.Context, width, window float32) {
	label := locales.ReadingResizeSidebar()
	grip := ui.Row(c.Key("sidebar-divider")).Absolute().Left(0).Top(0).Bottom(0).Width(8).
		Cursor(ui.CursorResizeEW).Label(label).Tooltip(label).AlignItems(ui.Stretch)
	dx, _, held := grip.Dragged()
	switch {
	case grip.PressCanceled():
		r.sidebarDrag = 0
	case grip.DoubleClicked():
		r.sidebarDrag = 0
		r.rememberSidebarWidth(readerSidebarWidth)
	case held:
		if dx != 0 {
			if next := clampSidebarWidth(width-dx, window); next != width {
				r.sidebarDrag = next
			}
		}
	case r.sidebarDrag != 0:
		r.sidebarDrag = 0
		r.rememberSidebarWidth(int(math.Round(float64(width))))
	}
	grip.Children(func() {
		if held || grip.Hovered() {
			ui.Box(c).Width(2).Background(pal().Focus)
		} else {
			ui.Box(c).Width(1).Background(pal().BorderSubtle)
		}
	})
}

func (r *bookReader) toolsPanel(c *ui.Context) {
	t := &r.tools
	kind := t.panel
	window, _ := c.Size()
	width := r.sidebarWidth(window)
	panel := ui.Column(c.Key("tools")).Width(width).Shrink(0).AlignItems(ui.Stretch).Background(pal().Chrome)
	if kind == sectionDAV {
		panel.Width(min(window, 336)).Background(pal().BgSidebar).BorderWidth(0, 0, 0, 1).BorderColor(pal().BorderSubtle)
		if window < 336+480 {
			panel.Absolute().Top(0).Right(0).Bottom(0)
		}
	}
	panel.Children(func() {
		if isReadingTab(kind) {
			r.sidebarTabs(c)
			widgets.Hairline(c)
			switch kind {
			case sectionAI:
				r.assistantPanel(c, r.a.connection(sectionAI))
			case sectionNotes:
				r.notesPanel(c)
			case sectionBookmarks:
				r.bookmarksPanel(c)
			}
			r.sidebarDivider(c, width, window)
			return
		}
		title := serviceTitle(kind)
		ui.Row(c).Padding(theme.Space10, theme.Space16).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(14).FontWeight(600).Grow(1)
			widgets.IconButton(c.Key("close-tools"), icons.X, locales.ReadingClosePanel(), false).OnClick(r.hideTools)
		})
		widgets.Hairline(c)
		conf := r.a.connection(kind)
		ui.Scroll(c.Key(title)).Grow(1).MinHeight(0).Padding(theme.Space16).Gap(theme.Space12).AlignItems(ui.Stretch).Children(func() {
			switch {
			case !conf.Enabled:
				serviceMessage(c, locales.ReadingDisabled(), false)
				widgets.Button(c, widgets.Secondary, icons.Settings, locales.ReadingConnect()).OnClick(r.openToolSettings)
			case kind == sectionDAV:
				r.syncPanel(c, conf)
			}
			serviceMessage(c, t.message, t.bad)
		})
	})
}

func (r *bookReader) waitTool(c *ui.Context, stop func()) {
	ui.Row(c).Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
		ui.Progress(c, -1).Grow(1).Height(3).Label(serviceTitle(r.tools.panel))
		widgets.ButtonSized(c, widgets.Secondary, nil, locales.ReadingStop(), theme.ControlS).OnClick(stop)
	})
}

func readerCard(c *ui.Context, body func()) {
	ui.Column(c).Gap(theme.Space8).Padding(theme.Space16).Radius(theme.RadiusMD).Border(1, pal().BorderSubtle).Background(pal().Surface).AlignItems(ui.Stretch).Children(body)
}

func readerPager(c *ui.Context, label string, index, total int, change func(int)) {
	if total < 2 {
		return
	}
	ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
		prev, next := locales.ReadingPrevPart(), locales.ReadingNextPart()
		widgets.IconButton(c.Key("prev"), icons.ChevronLeft, prev, false).Disabled(index == 0).OnClick(func() { change(index - 1) })
		ui.Text(c, fmt.Sprintf("%s %d / %d", label, index+1, total)).Grow(1).TextAlign(ui.Center).FontSize(12)
		widgets.IconButton(c.Key("next"), icons.ChevronRight, next, false).Disabled(index+1 >= total).OnClick(func() { change(index + 1) })
	})
}

// A tab identity is separate from the single shared AI panel.
const bookTab settingsSection = -32

func (r *bookReader) sidebarTabs(c *ui.Context) {
	tabs := []struct {
		id    settingsSection
		title string
		icon  *ui.SVG
	}{
		{bookTab, locales.ReadingBookNav(), nil},
		{sectionAI, locales.ReadingPlainNav(), nil},
		{sectionNotes, locales.ReadingNotes(), icons.Pencil},
		{sectionBookmarks, locales.ReadingBookmarks(), icons.Bookmark},
	}
	full := isReadingTab(sectionAI)
	if !full {
		tabs = tabs[2:]
	}
	current := r.tools.panel
	if current == sectionAI && r.bookTabActive() {
		current = bookTab
	}
	activate := func(id settingsSection) {
		if id == bookTab || id == sectionAI {
			r.selectDialogTab(id == bookTab)
			return
		}
		r.selectTab(id)
	}
	ui.Row(c.Key("tabs")).Height(54).Shrink(0).Padding(0, 12).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).Padding(3).Gap(2).Radius(8).Background(pal().Subtle).Children(func() {
			for i, tab := range tabs {
				selected := current == tab.id
				b := ui.ButtonBase(c.Key(tab.id)).Height(32).Grow(1).MinWidth(0).Padding(0, 4).Gap(4).Center().Radius(6).Label(tab.title).Selected(selected)
				if full {
					if tab.id == bookTab || tab.id == sectionAI {
						b.MinWidth(80)
					}
				}
				fg := pal().TextSecondary
				if selected {
					b.Background(pal().SurfaceRaised).Border(1, pal().BorderSubtle)
					fg = pal().TextAccent
				} else if b.Hovered() {
					b.Background(pal().Hover)
				}
				if tab.id == bookTab && !r.canOpenBookTab() {
					b.Disabled(true).Tooltip(locales.ReadingConnectModel())
					fg = pal().TextDisabled
				}
				unread := r.unreadReply && (tab.id == bookTab && r.bookTabActive() || tab.id == sectionAI && !r.bookTabActive())
				if unread {
					b.Tooltip(locales.ReadingReadReply())
				}
				if r.tabFocus == tab.id {
					b.Focus()
					r.tabFocus = 0
				}
				move := func(offset int) {
					dest := (i + offset + len(tabs)) % len(tabs)
					if tabs[dest].id == bookTab && !r.canOpenBookTab() {
						dest = (dest + offset + len(tabs)) % len(tabs)
					}
					activate(tabs[dest].id)
					r.tabFocus = tabs[dest].id
					if r.tools.panel == sectionAI {
						r.tools.focusQuestion = false
					}
				}
				b.OnShortcut(0, ui.KeyLeft, func() { move(-1) }).OnShortcut(0, ui.KeyRight, func() { move(1) })
				b.OnClick(func() { activate(tab.id) }).Children(func() {
					if !full {
						ui.Icon(c, tab.icon).FontSize(16).TextColor(fg)
					}
					label := ui.Text(c, tab.title).SingleLine().MinWidth(0).Shrink(1).FontSize(13).TextColor(fg)
					if selected {
						label.FontWeight(600)
					}
					if unread {
						ui.Box(c).Size(5, 5).Radius(3).Background(pal().Accent)
					}
				})
			}
		})
	})
}

func (r *bookReader) selectTab(tab settingsSection) {
	if tab == r.tools.panel {
		return
	}
	r.toggleTools(tab)
	if tab == sectionNotes && r.tools.panel == tab {
		r.notes.fromAssistant, r.notes.direct = false, false
		r.refreshNotes()
	}
}

func (r *bookReader) backInSidebar() {
	t := &r.tools
	switch {
	case t.panel == sectionNotes && r.notes.older:
		if r.notes.oldOpen != nil {
			r.notes.oldOpen = nil
		} else {
			r.notes.older = false
		}
	case r.backInAssistant():
		return
	case t.panel == sectionNotes && r.notes.opened != nil && !r.notes.editing():
		if r.notes.direct && r.notes.fromAssistant {
			r.leaveNotes()
		} else {
			r.notes.opened = nil
		}
	case t.panel == sectionNotes && r.notes.removing != "":
		r.notes.removing = ""
	default:
		r.hideTools()
	}
}
