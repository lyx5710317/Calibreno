package app

import (
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
)

func (r *bookReader) toolsPanel(c *ui.Context) {
	t := &r.tools
	kind := t.panel
	title := serviceTitle(kind)
	conf := r.a.connection(kind)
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
