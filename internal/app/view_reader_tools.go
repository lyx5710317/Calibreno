package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/readingsync"
	"dalibre/internal/settings"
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
			widgets.IconButton(c.Key("close-tools"), icons.X, locales.ReadingClosePanel(), false).OnClick(r.closeTools)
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

func (r *bookReader) waitTool(c *ui.Context) {
	ui.Row(c).Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
		ui.Progress(c, -1).Grow(1).Height(3).Label(serviceTitle(r.tools.panel))
		widgets.ButtonSized(c, widgets.Secondary, nil, locales.ReadingStop(), theme.ControlS).OnClick(func() {
			r.stopTool()
			r.tools.preview = nil
			r.tools.streaming, r.tools.progress = "", ""
		})
	})
}

func (r *bookReader) syncPanel(c *ui.Context, conf settings.ReadingService) {
	t := &r.tools
	serviceSummary(c, conf.Endpoint, conf.Space)
	if t.cancel != nil {
		r.waitTool(c)
		return
	}
	p := t.plan
	if p == nil {
		serviceMessage(c, locales.ReadingSyncInfo(), false)
		widgets.Button(c, widgets.Primary, icons.Refresh, locales.ReadingSyncNow()).OnClick(func() { r.syncPosition(syncCompare) })
		return
	}
	title := locales.ReadingConfirmJump()
	if p.Action == readingsync.Conflict {
		title = locales.ReadingConflict()
	}
	ui.Text(c, title).FontWeight(600).FontSize(13)
	if local := p.LocalPosition(); local != nil {
		serviceSummary(c, fmt.Sprintf("%s  %.2f%%", locales.ReadingThisDevice(), local.Fraction*100), t.locations[0].label())
	}
	if remote := p.Remote; remote != nil {
		serviceSummary(c, fmt.Sprintf("%s  %.2f%%  ·  %s", locales.ReadingRemote(), remote.Position.Fraction*100, remote.Updated.Local().Format("01-02 15:04")), t.locations[1].label())
	}
	if p.LocalPosition() != nil && p.Action == readingsync.Conflict {
		widgets.Button(c, widgets.Secondary, icons.Upload, locales.ReadingUseLocal()).OnClick(func() { r.syncPosition(syncLocal) })
	}
	if p.Remote != nil {
		widgets.Button(c, widgets.Secondary, icons.Download, locales.ReadingUseCloud()).OnClick(func() { r.syncPosition(syncRemote) })
	}
	widgets.Button(c, widgets.Ghost, nil, locales.ReadingLater()).OnClick(r.closeTools)
}
