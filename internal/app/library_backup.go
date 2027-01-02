package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/calibre"
)

type backupAction int

const (
	backupCreate backupAction = iota
	backupVerify
	backupRestore
)

type libraryBackupState struct {
	picker                  *backupAction
	cancel                  context.CancelFunc
	done                    chan struct{}
	source, message, output string
	failed, restored        bool
}

func (a *App) libraryBackupSettings(c *ui.Context) {
	b := &a.localBackup
	widgets.Hairline(c)
	heading(c, locales.LocalBackup(), locales.LocalBackupBody())
	if b.cancel != nil {
		ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.busy).FontSize(13).Grow(1)
			widgets.ButtonSized(c, widgets.Secondary, nil, locales.CommonCancel(), theme.ControlS).OnClick(b.cancel)
		})
		ui.Progress(c, -1).Height(3).Label(a.busy)
		return
	}
	disabled := !a.canStartBackup()
	ui.Row(c).Gap(theme.Space8).Wrap().AlignItems(ui.Center).Children(func() {
		if b.source == "" {
			widgets.ButtonSized(c, widgets.Secondary, icons.Download, locales.LocalBackupCreate(), theme.ControlS).Disabled(disabled || a.lib == nil).OnClick(func() { a.chooseLibraryBackup(backupCreate, mygo.Dialog.Open) })
		}
		widgets.ButtonSized(c, widgets.Secondary, icons.CheckCircle, locales.LocalBackupVerify(), theme.ControlS).Disabled(disabled).OnClick(func() { a.chooseLibraryBackup(backupVerify, mygo.Dialog.Open) })
		widgets.ButtonSized(c, widgets.Secondary, icons.Refresh, locales.LocalBackupRestore(), theme.ControlS).Disabled(disabled).OnClick(func() { a.chooseLibraryBackup(backupRestore, mygo.Dialog.Open) })
		if b.source != "" {
			widgets.ButtonSized(c, widgets.Ghost, nil, locales.CommonCancel(), theme.ControlS).Disabled(b.picker != nil).OnClick(func() { *b = libraryBackupState{} })
		}
	})
	if b.message != "" {
		serviceMessage(c, b.message, b.failed)
	}
	if b.source != "" {
		ui.Text(c, b.source).FontSize(12).TextColor(pal().TextSecondary).SingleLine().Tooltip(b.source).Selectable()
	}
	if b.output != "" {
		ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, b.output).FontSize(12).Grow(1).MinWidth(0).TextColor(pal().TextSecondary).SingleLine().Tooltip(b.output).Selectable()
			widgets.ButtonSized(c, widgets.Ghost, icons.Folder, revealLabel(), theme.ControlS).OnClick(func() { revealPath(b.output) })
			if b.restored {
				widgets.ButtonSized(c, widgets.Primary, icons.Library, locales.LocalBackupOpen(), theme.ControlS).Disabled(disabled).OnClick(func() {
					path := b.output
					a.closeSettings()
					a.openLibrary(path)
				})
			}
		})
	}
}

func (a *App) canStartBackup() bool {
	return a.busy == "" && !a.loading && a.localBackup.picker == nil && a.localBackup.cancel == nil &&
		!a.bin.writing && !a.health.repairing && !a.batch.work && len(a.imports) == 0 && !a.ratingChanges.hasWrites() && !a.statusChanges.hasWrites()
}

type backupFolderPicker func(mygo.OpenDialogOptions) ([]string, error)

// The native dialog selects an existing parent, never a folder to replace.
// Discard stale picks if the library or the settings window changed meanwhile.
func (a *App) chooseLibraryBackup(action backupAction, pick backupFolderPicker) {
	if !a.settingsOpen || a.section != sectionLibrary || !a.canStartBackup() || action == backupCreate && a.lib == nil {
		return
	}
	b := &a.localBackup
	b.picker = &action
	gen := a.loadGen
	src := b.source
	if action == backupCreate {
		src = a.lib.Root
	}
	source := mygo.OpenDialogOptions{Parent: a.win, Directory: true, Title: locales.LocalBackupSource()}
	parent := mygo.OpenDialogOptions{Parent: a.win, Directory: true, Title: locales.LocalBackupParent()}
	if action == backupRestore {
		parent.Title = locales.LocalBackupRestoreParent()
	}
	a.run(func() {
		var path string
		var err error
		choose := func(opt mygo.OpenDialogOptions) string {
			var dirs []string
			dirs, err = pick(opt)
			if err != nil || len(dirs) != 1 {
				return ""
			}
			return dirs[0]
		}
		if src == "" {
			src = choose(source)
			if src != "" {
				src = calibre.OfflineBackupRoot(src)
				if src == "" {
					err = calibre.ErrBackupChanged
				}
			}
		}
		if action != backupVerify && src != "" {
			if dir := choose(parent); dir != "" {
				prefix := "Calibreno-Backup-"
				if action == backupRestore {
					prefix = "Calibreno-Restored-"
				}
				path = filepath.Join(dir, prefix+time.Now().Format("20060102-150405"))
			}
		}
		a.post(func() {
			if b.picker != &action {
				return
			}
			b.picker = nil
			if !a.settingsOpen || a.section != sectionLibrary || gen != a.loadGen {
				return
			}
			if err != nil {
				*b = libraryBackupState{message: backupError(err), failed: true}
				return
			}
			if src == "" || action != backupVerify && path == "" {
				return
			}
			if !a.canStartBackup() {
				*b = libraryBackupState{message: locales.LocalBackupBusy(), failed: true}
				return
			}
			a.runLibraryBackup(action, src, path)
		})
	})
}

func (a *App) runLibraryBackup(action backupAction, src, path string) {
	b := &a.localBackup
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	*b = libraryBackupState{cancel: cancel, done: done}
	label := [...]string{locales.LocalBackupCreating(), locales.LocalBackupVerifying(), locales.LocalBackupRestoring()}[action]
	a.busy, a.busyStop, a.busyDone, a.busyTotal = label, cancel, 0, 0
	a.run(func() {
		var report calibre.OfflineBackup
		var err error
		switch action {
		case backupCreate:
			report, err = calibre.BackupOffline(ctx, src, path)
		case backupVerify:
			report, err = calibre.VerifyOfflineBackup(ctx, src)
		case backupRestore:
			report, err = calibre.RestoreOffline(ctx, src, path)
		}
		cancel()
		close(done)
		a.post(func() {
			if b.done != done {
				return
			}
			if a.busy == label {
				a.busy, a.busyStop = "", nil
			}
			*b = libraryBackupState{}
			if err != nil {
				b.failed = !errors.Is(err, context.Canceled)
				b.message = backupError(err)
			} else {
				result := [...]string{locales.LocalBackupCreated(), locales.LocalBackupVerified(), locales.LocalBackupRestored()}[action]
				b.message = fmt.Sprintf("%s · %s", result, humanSize(report.Bytes))
				b.output, b.restored = path, action == backupRestore
				if action == backupVerify {
					b.source = src
				}
			}
			if !a.settingsOpen || a.section != sectionLibrary {
				a.toast("%s", b.message)
			}
		})
	})
}

func backupError(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return locales.ErrorCancelled()
	case errors.Is(err, calibre.ErrLibraryBusy):
		return locales.ErrorBusy()
	case errors.Is(err, calibre.ErrBackupChanged), errors.Is(err, calibre.ErrNotLibrary):
		return locales.LocalBackupInvalid()
	case errors.Is(err, calibre.ErrBackupDestination), errors.Is(err, os.ErrExist):
		return locales.LocalBackupDestination()
	default:
		return presentError(err)
	}
}

func (a *App) ShutdownLibraryBackup() {
	if b := &a.localBackup; b.cancel != nil {
		b.cancel()
		select {
		case <-b.done:
		case <-time.After(5 * time.Second):
		}
	}
}
