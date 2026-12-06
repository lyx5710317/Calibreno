package app

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/batch"
)

func (a *App) batchRecoveryDialog(c *ui.Context) {
	v := &a.batchRecovery
	if !v.open || a.lib == nil {
		return
	}
	widgets.TallDialogFrame(c, &v.open, 730, 630, func() {
		ui.Icon(c, icons.Clock).FontSize(19).TextColor(pal().Icon)
		ui.Text(c, locales.BatchRecoveryTitle()).Grow(1).FontSize(16).FontWeight(600)
	}, func() {
		switch {
		case v.discard != "":
			ui.Column(c).Grow(1).Center().Padding(theme.Space24).Gap(theme.Space12).Children(func() {
				ui.Icon(c, icons.Alert).FontSize(24).TextColor(pal().Warning.FG)
				ui.Text(c, locales.BatchRecoveryReleaseBody()).TextAlign(ui.Center).MaxWidth(430)
			})
		case v.running:
			ui.Column(c).Grow(1).Center().Padding(theme.Space24).Gap(theme.Space12).Children(func() {
				ui.Spinner(c).Size(24, 24).Label(locales.BatchRecoveryWorking())
				ui.Text(c, locales.BatchRecoveryWorking()).FontWeight(500)
				if a.busyTotal > 0 {
					ui.Progress(c, float64(a.busyDone)/float64(a.busyTotal)).Width(220).Height(5)
				}
			})
		case v.loading:
			a.libraryHealthMessage(c, locales.CommonLoading(), false)
		case v.err != nil:
			a.libraryHealthMessage(c, presentError(v.err), true)
		case len(v.points) == 0:
			a.libraryHealthMessage(c, locales.BatchRecoveryEmpty(), false)
		default:
			a.batchRecoveryPoints(c, v)
		}
	}, func() {
		ui.Box(c).Grow(1)
		switch {
		case v.discard != "":
			if widgets.Button(c, widgets.Secondary, nil, locales.CommonCancel()).Clicked() {
				v.discard = ""
			}
			if widgets.Button(c, widgets.Danger, icons.Trash, locales.BatchRecoveryRelease()).Clicked() {
				a.discardBatchRecovery(v.discard)
			}
		case v.running:
			if widgets.Button(c, widgets.Secondary, nil, locales.CommonCancel()).Clicked() && v.cancel != nil {
				v.cancel()
			}
		default:
			if widgets.Button(c, widgets.Ghost, nil, locales.BatchRecoveryRefresh()).Disabled(v.loading).Clicked() {
				a.readBatchRecovery(false)
			}
			if v.showAttempts {
				return
			}
			count := selectedRecoveryCount(v)
			if count > 0 {
				ui.Text(c, locales.BatchRecoverySelected(groupDigits(count))).FontSize(12).TextColor(pal().TextSecondary)
			}
			if widgets.Button(c, widgets.Primary, nil, locales.BatchRecoveryApply()).Disabled(v.loading || a.busy != "" || count == 0).Clicked() {
				a.restoreSelectedBatchChanges()
			}
		}
	})
}

func selectedRecoveryCount(v *batchRecoveryView) int {
	count := 0
	for _, point := range v.points {
		for _, row := range point.rows {
			if row.Status == batch.RecoveryReady && v.selected[recoverySelection{point.entry.ID, row.Key}] {
				count++
			}
		}
	}
	return count
}

func (a *App) batchRecoveryPoints(c *ui.Context, v *batchRecoveryView) {
	ui.Column(c).Padding(theme.Space12, theme.Space24).Gap(theme.Space6).AlignItems(ui.Stretch).Children(func() {
		ui.Text(c, locales.BatchRecoveryIntro()).FontSize(13).TextColor(pal().TextSecondary)
		var storage int64
		for _, point := range v.points {
			if point.entry.State != batch.RecoveryDiscarded {
				storage += point.entry.OriginalSize + int64(len(point.entry.Payload))
			}
		}
		ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, locales.BatchRecoveryStorage(humanSize(storage))).Grow(1).FontSize(12).TextColor(pal().TextTertiary)
			if len(v.attempts) > 0 && widgets.ButtonSized(c, widgets.Ghost, icons.Clock, locales.BatchRecoveryHistory(), theme.ControlS).Clicked() {
				v.showAttempts = !v.showAttempts
			}
		})
		if v.summary != nil {
			ui.Text(c, locales.BatchRecoverySummary(groupDigits(v.summary.restored), groupDigits(v.summary.skipped), groupDigits(v.summary.failed))).
				FontSize(12).FontWeight(500)
		}
	})
	ui.Scroll(c).Grow(1).MinHeight(0).Padding(0, theme.Space24, theme.Space16, theme.Space24).Gap(theme.Space10).
		AlignItems(ui.Stretch).Children(func() {
		if v.showAttempts {
			for _, attempt := range v.attempts {
				batchRecoveryAttempt(c.Key(attempt.ID), attempt)
			}
			return
		}
		for _, point := range v.points {
			a.batchRecoveryPoint(c.Key(point.entry.ID), point)
		}
	})
}

func (a *App) batchRecoveryPoint(c *ui.Context, point recoveryPointView) {
	entry := point.entry
	batchCard(c, func() {
		ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
				title := entry.Title
				if entry.Kind == batch.RecoveryFormat {
					title += " · " + entry.Format
				}
				ui.Text(c, title).FontSize(14).FontWeight(600).SingleLine().Tooltip(title)
				when := i18n.FormatDate(i18n.Locale(), entry.Created, i18n.DateOptions{Skeleton: "MMMdjm"})
				ui.Text(c, when).FontSize(11).TextColor(pal().TextTertiary).SingleLine()
			})
			if entry.State != batch.RecoveryDiscarded && entry.State != batch.RecoveryPrepared {
				if widgets.IconButton(c, icons.Trash, locales.BatchRecoveryRelease(), false).Disabled(a.busy != "").Clicked() {
					a.batchRecovery.discard = entry.ID
				}
			}
		})
		if entry.State == batch.RecoveryDiscarded {
			ui.Text(c, locales.BatchRecoveryDiscarded()).FontSize(12).TextColor(pal().TextTertiary)
			return
		}
		if point.err != nil {
			ui.Text(c, presentError(point.err)).FontSize(12).TextColor(pal().Danger.FG).MaxLines(3)
			return
		}
		for _, row := range point.rows {
			a.batchRecoveryRow(c.Key(row.Key), entry, row)
		}
	})
}

func (a *App) batchRecoveryRow(c *ui.Context, entry batch.RecoveryEntry, row metadataRecoveryRow) {
	label := batchFieldName(row.Key)
	if row.Key == "format" {
		label = locales.BatchRecoveryRestoreFormat()
	}
	key := recoverySelection{entry.ID, row.Key}
	chosen := a.batchRecovery.selected[key] && row.Status == batch.RecoveryReady
	ui.Column(c).Gap(theme.Space2).Padding(theme.Space4, 0).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			ui.Checkbox(c, &chosen, label).Disabled(row.Status != batch.RecoveryReady)
			a.batchRecovery.selected[key] = chosen
			ui.Box(c).Grow(1)
			tone := pal().TextSecondary
			switch row.Status {
			case batch.RecoveryConflict, batch.RecoveryMissing:
				tone = pal().Warning.FG
			case batch.RecoveryAlreadyRestored:
				tone = pal().Success.FG
			}
			ui.Text(c, recoveryStatusLabel(row.Status)).FontSize(12).TextColor(tone).SingleLine()
		})
		if row.Before != "" || row.After != "" || row.Current != "" {
			ui.Column(c).Padding(0, 0, 0, theme.Space24).Gap(theme.Space2).AlignItems(ui.Stretch).Children(func() {
				recoveryValue(c, locales.BatchRecoveryBefore(), row.Before)
				recoveryValue(c, locales.BatchRecoveryAfter(), row.After)
				if row.Status == batch.RecoveryConflict && row.Current != "" {
					recoveryValue(c, locales.BatchRecoveryCurrent(), row.Current)
				}
			})
		}
	})
}

func recoveryValue(c *ui.Context, label, value string) {
	ui.Row(c).Gap(theme.Space8).AlignItems(ui.Start).Children(func() {
		ui.Text(c, label).FontSize(11).TextColor(pal().TextTertiary).SingleLine()
		ui.Text(c, batchText(value)).Grow(1).MinWidth(0).FontSize(12).TextColor(pal().TextSecondary).MaxLines(2)
	})
}

func recoveryStatusLabel(status batch.RecoveryStatus) string {
	switch status {
	case batch.RecoveryReady:
		return locales.BatchRecoveryReady()
	case batch.RecoveryAlreadyRestored:
		return locales.BatchRecoveryRestored()
	case batch.RecoveryConflict:
		return locales.BatchRecoveryConflict()
	case batch.RecoveryMissing:
		return locales.BatchRecoveryMissing()
	default:
		return locales.BatchRecoveryNotApplied()
	}
}

func (a *App) recoveryDirectorySettings(c *ui.Context) {
	widgets.Hairline(c)
	heading(c, locales.BatchRecoveryRoot(), locales.BatchRecoveryRootBody())
	dir := a.settings.RecoveryDirectory
	ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
		label := dir
		if label == "" {
			label = locales.BatchRecoveryDefaultFolder()
		}
		ui.Text(c, label).Grow(1).MinWidth(0).SingleLine().Tooltip(label)
		if widgets.ButtonSized(c, widgets.Secondary, icons.Folder, locales.BatchRecoveryChooseFolder(), theme.ControlS).Disabled(a.busy != "").Clicked() {
			a.chooseRecoveryDirectory()
		}
		if dir != "" && widgets.ButtonSized(c, widgets.Ghost, nil, locales.BatchRecoveryDefaultFolder(), theme.ControlS).Disabled(a.busy != "").Clicked() {
			a.setRecoveryDirectory("")
		}
	})
}

func (a *App) chooseRecoveryDirectory() {
	a.run(func() {
		dirs, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: a.win, Title: locales.BatchRecoveryChooseFolder(), Directory: true, CreateDirectories: true,
		})
		if err != nil || len(dirs) == 0 {
			return
		}
		a.post(func() { a.setRecoveryDirectory(dirs[0]) })
	})
}

func (a *App) setRecoveryDirectory(dir string) {
	if a.busy != "" || a.batchStore == nil {
		return
	}
	if dir != "" {
		path, err := filepath.Abs(dir)
		if err != nil {
			a.toastError(err)
			return
		}
		info, err := os.Stat(path)
		if err != nil {
			a.toastError(err)
			return
		}
		if !info.IsDir() {
			a.toastError(errors.New(locales.BatchRecoveryMissing()))
			return
		}
		dir = path
	}
	if err := a.batchStore.SetRecoveryDirectory(dir); err != nil {
		a.toastError(err)
		return
	}
	before := a.settings.RecoveryDirectory
	a.settings.RecoveryDirectory = dir
	if err := a.settings.Save(); err != nil {
		a.settings.RecoveryDirectory = before
		_ = a.batchStore.SetRecoveryDirectory(before)
		a.toastError(err)
	}
}

func batchRecoveryAttempt(c *ui.Context, attempt batch.RecoveryAttempt) {
	var totals recoveryTotals
	for _, target := range attempt.Targets {
		totals.restored += target.Restored
		totals.skipped += target.Skipped
		totals.failed += target.Failed
	}
	batchCard(c, func() {
		when := i18n.FormatDate(i18n.Locale(), attempt.Created, i18n.DateOptions{Skeleton: "MMMdjm"})
		ui.Text(c, when).FontSize(13).FontWeight(500)
		ui.Text(c, locales.BatchRecoverySummary(groupDigits(totals.restored), groupDigits(totals.skipped), groupDigits(totals.failed))).
			FontSize(12).TextColor(pal().TextSecondary)
		if attempt.Finished.IsZero() {
			ui.Text(c, locales.BatchRecoveryUnfinished()).FontSize(12).TextColor(pal().Warning.FG)
		}
	})
}
