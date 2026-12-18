package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
)

func (r *bookReader) toolsPanel(c *ui.Context) {
	t := &r.tools
	kind := t.panel
	title := locales.ReadingNotes()
	if kind != sectionNotes {
		title = serviceTitle(kind)
	}
	width := float32(336)
	if kind == sectionAI {
		width = 360
	}
	ui.Column(c.Key("tools")).Width(width).Shrink(0).AlignItems(ui.Stretch).
		Background(pal().BgSidebar).BorderWidth(0, 0, 0, 1).BorderColor(pal().BorderSubtle).Children(func() {
		ui.Row(c).Padding(theme.Space10, theme.Space16).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(14).FontWeight(600).Grow(1)
			label := locales.ReadingClosePanel()
			if kind == sectionAI {
				label = locales.ReadingHide()
			}
			widgets.IconButton(c.Key("close-tools"), icons.X, label, false).OnClick(r.hideTools)
		})
		widgets.Hairline(c)
		if kind == sectionNotes {
			r.notesPanel(c)
			return
		}
		conf := r.a.connection(kind)
		if kind == sectionAI {
			r.assistantPanel(c, conf)
			return
		}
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
