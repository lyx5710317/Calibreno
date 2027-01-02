package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/readingstate"
)

func (a *App) startReadingBackup() {
	store := a.readers.store
	if store == nil || store.BackupDir() == "" {
		return
	}
	a.run(func() {
		if err := store.Snapshot(context.Background(), "daily", time.Now()); err != nil {
			a.post(func() { a.readers.archiveMessage = locales.ReaderArchiveFailed() })
		}
	})
}

func (a *App) readingBackupSettings(c *ui.Context) {
	r := &a.readers
	if r.store == nil {
		return
	}
	widgets.Hairline(c)
	heading(c, locales.ReaderArchive(), locales.ReaderArchiveBody())
	ui.Row(c).Gap(theme.Space8).Wrap().AlignItems(ui.Center).Children(func() {
		widgets.ButtonSized(c, widgets.Secondary, icons.Download, locales.ReaderArchiveExport(), theme.ControlS).Disabled(r.archiveBusy).OnClick(func() { a.readingArchiveDialog(false) })
		widgets.ButtonSized(c, widgets.Secondary, icons.Refresh, locales.ReaderArchiveImport(), theme.ControlS).Disabled(r.archiveBusy).OnClick(func() {
			if len(r.windows) != 0 {
				r.archiveMessage = locales.ReaderArchiveClosed()
				return
			}
			r.confirmRestore = true
		})
		dir := r.store.BackupDir()
		widgets.ButtonSized(c, widgets.Ghost, icons.Folder, locales.ReaderArchiveFolder(), theme.ControlS).Disabled(dir == "").OnClick(func() {
			a.run(func() {
				err := os.MkdirAll(dir, 0700)
				if err == nil {
					err = mygo.Shell.OpenPath(dir)
				}
				if err != nil {
					a.post(func() { r.archiveMessage = locales.ReaderArchiveFailed() })
				}
			})
		})
	})
	if r.archiveBusy {
		ui.Progress(c, -1).Height(3).Label(locales.ReaderArchive())
	}
	if r.archiveMessage != "" {
		ui.Text(c, r.archiveMessage).FontSize(13).TextColor(pal().TextSecondary)
	}
	if r.confirmRestore && ui.AlertDialog(c, &r.confirmRestore, locales.ReaderArchiveImport(), locales.ReaderArchiveConfirm(), locales.CommonCancel(), locales.ReaderArchiveImport()) == 1 {
		a.readingArchiveDialog(true)
	}
}

func (a *App) readingArchiveDialog(restore bool) {
	r := &a.readers
	if r.archiveBusy {
		return
	}
	r.archiveBusy, r.archiveMessage = true, ""
	store, parent := r.store, a.win
	filters := []mygo.FileFilter{{Name: "Calibreno", Extensions: []string{"crbackup"}}}
	a.run(func() {
		ctx := context.Background()
		var err error
		var message string
		if restore {
			var paths []string
			paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: parent, Title: locales.ReaderArchiveImport(), Filters: filters})
			if err == nil && len(paths) == 1 {
				var count int
				count, err = store.Restore(ctx, paths[0])
				message = fmt.Sprintf("%s · %d", locales.ReaderArchiveAdded(), count)
			}
		} else {
			var path string
			path, err = mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: parent, Title: locales.ReaderArchiveExport(), Filters: filters, DefaultPath: "Calibreno-" + time.Now().Format("20060102-150405") + ".crbackup"})
			if err == nil && path != "" {
				if filepath.Ext(path) == "" {
					path += ".crbackup"
				}
				if !strings.EqualFold(filepath.Ext(path), ".crbackup") {
					err = readingstate.ErrArchive
				} else {
					err = store.Export(ctx, path)
				}
				message = locales.ReadingSaved()
			}
		}
		a.post(func() {
			r.archiveBusy = false
			if errors.Is(err, os.ErrExist) {
				message = locales.ClipsExportError()
			} else if err != nil {
				message = locales.ReaderArchiveFailed()
			}
			r.archiveMessage = message
			if restore && err == nil && message != "" {
				a.loadReadingShelf()
			}
		})
	})
}
