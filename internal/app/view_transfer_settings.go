package app

import (
	"os"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/device"
	"dalibre/internal/device/kindle"
	"dalibre/internal/weread"
)

type transferTarget int

const (
	transferKindle transferTarget = iota
	transferWeRead
	transferBOOX
	transferKOReader
)

func (a *App) openTransferSettings(target transferTarget) {
	a.transferTab = target
	a.openSettings(sectionTransfer)
}

func (a *App) transferSettingsPane(c *ui.Context) {
	ui.Column(c).Grow(1).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).Padding(theme.Space12, theme.Space20).Children(func() {
			tab := int(a.transferTab)
			ui.Tabs(c, &tab, locales.TransferKindle(), locales.TransferWeRead(), locales.TransferBOOX(), locales.TransferKOReader())
			a.transferTab = transferTarget(tab)
		})
		widgets.Hairline(c)
		switch a.transferTab {
		case transferKindle:
			a.emailPane(c.Key(a.transferTab))
		case transferWeRead:
			a.weReadSettingsPane(c.Key(a.transferTab))
		case transferBOOX:
			a.booxSettingsPane(c.Key(a.transferTab))
		case transferKOReader:
			a.wirelessPane(c.Key(a.transferTab))
		}
	})
}

func (a *App) kindleUSBSettings(c *ui.Context) {
	ui.Column(c.Key("kindle-usb")).Gap(theme.Space6).AlignItems(ui.Stretch).Children(func() {
		heading(c, locales.MtpStorage(), locales.TransferKindleUSBHelp())
		hasKindle := false
		for _, d := range a.devices() {
			info := d.Info()
			if info.Kind == "kindle" {
				hasKindle = true
				if p, ok := d.(device.Portable); ok && p.SupportsTransfer() {
					enabled := !info.ReadOnly
					key := c.Key(info.ID)
					if ui.Checkbox(key, &enabled, locales.MtpEnable()).Disabled(a.dev.busy != "" || a.busy != "").Changed() {
						p.EnableTransfer(enabled)
						if v := a.dev.view; v != nil && v.dev == d {
							v.info = d.Info()
						}
					}
					serviceMessage(key, locales.MtpSending(), false)
					continue
				}
				if info.ReadOnly {
					serviceMessage(c.Key(info.ID), locales.MtpHint(), false)
					continue
				}
				ui.Text(c.Key(d.Storage().ID()), locales.TransferKindleUSBConnected(info.Name)).FontSize(12).TextColor(pal().Success.FG)
			}
		}
		if !hasKindle {
			ui.Text(c, locales.TransferKindleUSBNotConnected()).FontSize(12).TextColor(pal().TextTertiary)
		}
		ui.Row(c).Gap(theme.Space8).Wrap().Children(func() {
			if a.kindleBackupDir != "" {
				if widgets.ButtonSized(c, widgets.Secondary, icons.Folder, locales.BackupTitle(), theme.ControlS).Clicked() {
					a.openBackups()
				}
			}
			if runtime.GOOS == "windows" && a.kindleBackupDir != "" {
				widgets.ButtonSized(c, widgets.Secondary, icons.Folder, locales.MtpCopies(), theme.ControlS).OnClick(func() {
					dir := kindle.RemovedBooksDir(a.kindleBackupDir)
					a.run(func() {
						err := os.MkdirAll(dir, 0700)
						if err == nil {
							err = mygo.Shell.OpenPath(dir)
						}
						if err != nil {
							a.post(func() { a.toastError(err) })
						}
					})
				})
			}
		})
		ui.Row(c).Gap(theme.Space8).Wrap().Children(func() {
			widgets.ButtonSized(c, widgets.Secondary, icons.BookOpen, locales.ClipsFile(), theme.ControlS).OnClick(func() { a.openClips(nil) })
			if a.canArchiveClips() {
				widgets.ButtonSized(c, widgets.Secondary, icons.Library, locales.ClipsArchive(), theme.ControlS).OnClick(a.openClipArchive)
			}
			for _, d := range a.devices() {
				if d.Info().Kind == "kindle" {
					widgets.ButtonSized(c.Key(d.Info().ID), widgets.Secondary, icons.Tablet, locales.ClipsDevice(d.Info().Name), theme.ControlS).Disabled(a.dev.busy != "" || a.busy != "").OnClick(func() { a.openClips(d) })
				}
			}
		})
	})
}

func (a *App) weReadSettingsPane(c *ui.Context) {
	pane(c, func() {
		ui.Column(c).Gap(theme.Space12).AlignItems(ui.Start).Children(func() {
			heading(c, locales.TransferWeRead(), locales.TransferWeReadHelp())
			if widgets.ButtonSized(c, widgets.Secondary, icons.External, locales.TransferWeReadOpen(), theme.ControlS).Clicked() {
				if err := a.readingTransfers.openURL(weread.UploadPage); err != nil {
					a.toastErrorSummary(locales.TransferWeReadOpenFailed(), err)
				}
			}
		})
	})
}
