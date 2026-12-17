package app

import (
	"context"
	"errors"
	"fmt"
	"path"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/device/usbms"
)

type backupDialog struct {
	open, busy bool
	items      []usbms.ReadingBackup
	preview    *usbms.RestorePlan
	issue      string
}

func (a *App) openBackups() {
	s := &backupDialog{open: true, busy: true}
	a.backups = s
	dir := a.kindleBackupDir
	a.run(func() {
		items, err := usbms.ReadingBackups(dir)
		a.post(func() {
			if a.backups != s {
				return
			}
			s.busy, s.items = false, items
			if err != nil {
				s.issue = locales.BackupInvalid()
				a.toastErrorSummary(s.issue, err)
			}
		})
	})
}

func (a *App) backupReader(id string) *usbms.Device {
	for _, d := range a.devices() {
		if dev, ok := d.(*usbms.Device); ok && dev.Info().Kind == "kindle" && dev.Info().ID == id {
			return dev
		}
	}
	return nil
}

func (a *App) checkBackup(item usbms.ReadingBackup, plan *usbms.RestorePlan) {
	s := a.backups
	if s == nil || s.busy {
		return
	}
	d := a.backupReader(item.Device)
	if d == nil || a.dev == nil {
		s.issue = locales.BackupDisconnected()
		return
	}
	if a.dev.busy != "" {
		s.issue = locales.ErrorBusy()
		return
	}
	devices := a.dev
	devices.busy = item.Device
	s.busy = true
	s.issue = ""
	a.run(func() {
		var preview usbms.RestorePlan
		var err error
		if plan == nil {
			preview, err = d.PreviewRestore(context.Background(), item)
		} else {
			err = d.RestoreMissing(context.Background(), *plan)
		}
		a.post(func() {
			devices.busy = ""
			if a.backups != s {
				return
			}
			s.busy = false
			s.preview = nil
			if err != nil {
				switch {
				case errors.Is(err, usbms.ErrDeviceBook):
					s.issue = locales.BackupMismatch()
				case errors.Is(err, usbms.ErrBackupInvalid):
					s.issue = locales.BackupInvalid()
				default:
					s.issue = presentError(err)
				}
				a.toastErrorSummary(s.issue, err)
			} else if plan == nil {
				s.preview = &preview
			} else {
				a.toast("%s", locales.BackupDone())
				s.open = false
			}
		})
	})
}

// Calibreno frames 22:659 and 25:667. Preview and write both validate the
// connected device, original book fingerprint and every backed-up file.
func (a *App) readingBackupsDialog(c *ui.Context) {
	s := a.backups
	if s == nil {
		return
	}
	if !s.open {
		a.backups = nil
		return
	}
	p := s.preview
	title, width := locales.BackupTitle(), float32(660)
	if p != nil {
		title, width = locales.BackupPreview(), 620
	}
	widgets.TallDialogFrame(c, &s.open, width, 416, func() {
		ui.Text(c, title).FontSize(16).FontWeight(600).Grow(1)
	}, func() {
		ui.Scroll(c).Grow(1).MinHeight(0).Padding(theme.Space16, theme.Space24).Gap(theme.Space12).AlignItems(ui.Stretch).Children(func() {
			ui.Text(c, locales.BackupHelp()).FontSize(13).TextColor(pal().TextSecondary)
			if s.issue != "" {
				ui.Text(c, s.issue).TextColor(pal().Warning.FG)
			}
			if s.busy {
				ui.Text(c, locales.CommonLoading())
				return
			}
			if p != nil {
				ui.Text(c, p.Backup.Book).FontWeight(500).SingleLine().Tooltip(p.Backup.Book)
				for _, section := range []struct {
					label string
					paths []string
				}{{locales.BackupAdd(), p.Add}, {locales.BackupSkip(), p.Keep}} {
					widgets.Hairline(c)
					ui.Text(c, fmt.Sprintf("%s   ·   %d", section.label, len(section.paths))).FontWeight(500)
					for _, file := range section.paths {
						ui.Text(c, file).FontSize(12).TextColor(pal().TextSecondary).SingleLine().Tooltip(file)
					}
				}
				return
			}
			if len(s.items) == 0 && s.issue == "" {
				ui.Text(c, locales.BackupEmpty()).TextColor(pal().TextTertiary)
			}
			for _, item := range s.items {
				widgets.Hairline(c)
				ui.Row(c.Key(item.Key)).Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
						ui.Text(c, path.Base(item.Book)).FontSize(14).FontWeight(500).SingleLine().Tooltip(item.Book)
						ui.Text(c, item.Created.Local().Format("2006-01-02 15:04")+"   ·   "+item.Book).FontSize(12).TextColor(pal().TextSecondary).SingleLine()
					})
					if a.backupReader(item.Device) == nil {
						ui.Text(c, locales.BackupDisconnected()).FontSize(12).TextColor(pal().TextSecondary).Shrink(1)
					} else if widgets.Button(c, widgets.Secondary, nil, locales.BackupPreview()).Clicked() {
						a.checkBackup(item, nil)
					}
				})
			}
		})
	}, func() {
		ui.Spacer(c)
		if p != nil {
			if widgets.Button(c, widgets.Secondary, nil, locales.CommonCancel()).Disabled(s.busy).Clicked() {
				s.preview = nil
			}
			if widgets.Button(c, widgets.Primary, nil, locales.BackupRestore()).Disabled(s.busy || len(p.Add) == 0).Clicked() {
				a.checkBackup(p.Backup, p)
			}
		} else {
			if widgets.Button(c, widgets.Secondary, icons.Folder, locales.BackupFolder()).Disabled(len(s.items) == 0 && s.issue == "").Clicked() {
				go mygo.Shell.OpenPath(a.kindleBackupDir)
			}
			if widgets.Button(c, widgets.Primary, nil, locales.CommonDone()).Clicked() {
				s.open = false
			}
		}
	})
	if !s.open {
		a.backups = nil
	}
}
