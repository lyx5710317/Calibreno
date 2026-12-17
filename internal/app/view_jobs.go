package app

import (
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/taskhistory"
)

const (
	taskTabTransfers = iota
	taskTabOPDS
	taskTabConversions
	taskTabImports
)

// jobsButton uses the existing task popover across library and local work.
func (a *App) jobsButton(c *ui.Context) {
	downloading := false
	for _, d := range a.downloads {
		if !d.finished {
			downloading = true
			break
		}
	}
	b := ui.ButtonBase(c).Padding(theme.Space6, theme.Space8).Gap(theme.Space10).
		Radius(theme.RadiusSM).AlignItems(ui.Center).Label(locales.TaskHistoryTitle()).Disabled(a.loading)
	if b.Hovered() || a.jobsOpen {
		b.Background(pal().Hover)
	}
	b.OnClick(func() {
		a.jobsOpen = !a.jobsOpen
		if a.jobsOpen {
			a.refreshTaskHistory()
		}
	})
	b.Children(func() {
		if downloading {
			ui.Spinner(c).Size(16, 16)
		} else {
			ui.Icon(c, icons.Clock).FontSize(16).TextColor(pal().IconMuted)
		}
		ui.Text(c, locales.TaskHistoryTitle()).FontSize(12).FontWeight(500).Grow(1).SingleLine()
		ui.Icon(c, icons.ChevronRight).FontSize(14).TextColor(pal().IconMuted)
	})
	ui.PopoverBase(c, b, &a.jobsOpen, func(panel ui.Element) {
		panel.Width(430).Padding(theme.Space8).Gap(theme.Space8).Radius(theme.RadiusLG).Background(pal().SurfaceRaised).Border(1, pal().Border).
			Shadow(0, 2, 6, 0, ui.RGBA(26, 23, 18, 0.08)).Shadow(0, 24, 48, -8, ui.RGBA(26, 23, 18, 0.18)).AlignItems(ui.Stretch).Children(func() {
			ui.Text(c, locales.TaskHistoryTitle()).Padding(theme.Space4, theme.Space6).FontSize(14).FontWeight(600)
			v := &a.taskHistoryView
			if a.lib == nil {
				a.taskActivityHistory(c, taskhistory.KindConversion)
				return
			}
			prior := v.tab
			ui.Segmented(c, &v.tab, locales.TaskHistoryTransfers(), locales.TaskHistoryOPDS(), locales.TaskHistoryConversions(), locales.TaskHistoryImports()).Label(locales.TaskHistoryTitle())
			if prior != v.tab {
				v.state, v.expanded = "", ""
			}
			switch v.tab {
			case taskTabOPDS:
				a.taskActivityHistory(c, taskhistory.KindOPDS)
			case taskTabConversions:
				a.taskActivityHistory(c, taskhistory.KindConversion)
			case taskTabImports:
				a.taskImportHistory(c)
			default:
				a.taskTransferHistory(c)
			}
		})
	})
}
