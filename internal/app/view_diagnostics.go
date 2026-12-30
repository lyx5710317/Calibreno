package app

import (
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/edition"
)

func (a *App) diagnosticsPane(c *ui.Context) {
	d := a.currentChecks()
	busy := d.cancel != nil
	pane(c.Key("diagnostics"), func() {
		if d.preview {
			ui.Row(c).Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
				heading(c, locales.DiagReport(), locales.DiagPrivacy())
				widgets.Button(c, widgets.Secondary, nil, locales.DiagBack()).Disabled(d.saving).OnClick(func() { d.preview = false; d.note = "" })
				widgets.Button(c, widgets.Primary, icons.Download, locales.DiagSave()).Disabled(d.saving).OnClick(a.saveDiagnostics)
			})
			serviceMessage(c, d.note, d.note == locales.DiagSaveError())
			ui.Column(c).Padding(theme.Space16).Background(pal().Subtle).Radius(theme.RadiusMD).AlignItems(ui.Stretch).Children(func() {
				ui.Text(c, d.report()).Selectable().FontSize(13).LineHeight(1.55)
			})
			return
		}
		ui.Row(c).Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
			heading(c, locales.DiagTitle(), locales.DiagHelp())
			if busy {
				ui.Spinner(c).Size(16, 16).Label(locales.DiagRun())
				widgets.Button(c, widgets.Secondary, nil, locales.CommonCancel()).OnClick(d.stop)
			} else {
				widgets.Button(c, widgets.Secondary, nil, locales.DiagReport()).Disabled(d.results[checkLibrary].at.IsZero() && d.results[checkAI].at.IsZero() && d.results[checkDAV].at.IsZero()).OnClick(func() { d.preview = true; d.note = "" })
				widgets.Button(c, widgets.Primary, icons.Refresh, locales.DiagRun()).OnClick(a.localChecks)
			}
		})
		diagnosticRows(c.Key("local"), d, checkLibrary, checkAI)
		widgets.Hairline(c)
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			heading(c, locales.DiagNetwork(), locales.DiagNetworkHelp())
			if !edition.Lite {
				widgets.Button(c, widgets.Secondary, nil, locales.DiagTestAi()).Disabled(busy || !d.ai.Enabled).OnClick(func() { a.networkCheck(sectionAI) })
			}
			widgets.Button(c, widgets.Secondary, nil, locales.DiagTestDav()).Disabled(busy || !d.dav.Enabled).OnClick(func() { a.networkCheck(sectionDAV) })
		})
		diagnosticRows(c.Key("network"), d, checkAI, checkCount)
	})
}

func diagnosticRows(c *ui.Context, d *diagnostics, start, end checkID) {
	ui.Column(c).Border(1, pal().BorderSubtle).Radius(theme.RadiusMD).Clip().AlignItems(ui.Stretch).Children(func() {
		shown := false
		for id := start; id < end; id++ {
			if !id.available() {
				continue
			}
			if shown {
				widgets.Hairline(c)
			}
			shown = true
			r := d.results[id]
			label, hint := r.describe(id)
			fg := pal().TextTertiary
			if r.state == passed {
				fg = pal().Success.FG
			} else if r.state != absent && r.state != unavailable && r.state != notChecked {
				fg = pal().Warning.FG
			}
			row := c.Key(int(id))
			ui.Row(row).AlignItems(ui.Center).Gap(theme.Space12).Padding(theme.Space8, theme.Space12).Children(func() {
				ui.Text(row, titleForCheck(id)).FontSize(13).FontWeight(500).Width(166)
				ui.Text(row, hint).FontSize(12).TextColor(pal().TextSecondary).Grow(1).MinWidth(0)
				if !r.at.IsZero() {
					ui.Text(row, r.at.Local().Format("15:04:05")).FontSize(11).TextColor(pal().TextTertiary).Font(theme.FontMono)
				}
				ui.Text(row, label).FontSize(12).FontWeight(500).TextColor(fg)
			})
		}
	})
}
