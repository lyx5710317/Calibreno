package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/widgets"
	"dalibre/internal/readingsync"
	"dalibre/internal/settings"
)

func (r *bookReader) syncPanel(c *ui.Context, conf settings.ReadingService) {
	t := &r.tools
	serviceSummary(c, conf.Endpoint, conf.Space)
	if t.cancel != nil {
		r.waitTool(c, r.stopSync)
		return
	}
	if reason := r.syncUnavailable(); reason != "" {
		if reason != t.message {
			serviceMessage(c, reason, true)
		}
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
