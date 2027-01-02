package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/calibre"
)

func testBackupPicker(t *testing.T, paths ...string) backupFolderPicker {
	t.Helper()
	return func(opt mygo.OpenDialogOptions) ([]string, error) {
		t.Helper()
		if !opt.Directory || opt.Multiple || opt.Title == "" || len(paths) == 0 {
			t.Fatal("unexpected directory picker", opt.Title)
		}
		path := paths[0]
		paths = paths[1:]
		if path == "" {
			return nil, nil
		}
		return []string{path}, nil
	}
}

func TestLibraryBackupThroughSettings(t *testing.T) {
	a := newTestApp(t)
	root := a.lib.Root
	a.openSettings(sectionLibrary)
	a.chooseLibraryBackup(backupCreate, testBackupPicker(t, t.TempDir()))
	b := &a.localBackup
	backup := b.output
	if backup == "" || b.failed || a.busy != "" || b.cancel != nil {
		t.Fatal(*b)
	}
	report, err := calibre.VerifyOfflineBackup(t.Context(), backup)
	if err != nil || report.Files < int64(len(a.books)+1) {
		t.Fatal(report, err)
	}
	a.chooseLibraryBackup(backupVerify, testBackupPicker(t, backup))
	if b.source != backup || !strings.Contains(b.message, locales.LocalBackupVerified()) {
		t.Fatal(*b)
	}
	a.chooseLibraryBackup(backupRestore, testBackupPicker(t, t.TempDir()))
	restored := b.output
	if !b.restored || restored == "" || a.lib.Root != root {
		t.Fatal(*b)
	}
	v := ui.NewTester(a.View, 1180, 760)
	v.Frame()
	shot(t, v, "backup-restored")
	if err := v.Click(locales.LocalBackupOpen()); err != nil {
		t.Fatal(err)
	}
	v.Frame()
	if a.settingsOpen || a.lib.Root != restored || len(a.books) != len(samples) {
		t.Fatal("restored library was not opened")
	}
	if verify, err := calibre.VerifyOfflineBackup(t.Context(), backup); err != nil || verify != report {
		t.Fatal(verify, err)
	}
}

func TestLibraryBackupGuardAndCorruption(t *testing.T) {
	src := workflowLibrary(t)
	backup := filepath.Join(t.TempDir(), "备份")
	if _, err := calibre.BackupOffline(t.Context(), src, backup); err != nil {
		t.Fatal(err)
	}
	a := New("")
	a.run = func(f func()) { f() }
	for _, dir := range []string{backup, filepath.Join(backup, "library")} {
		a.openLibrary(dir)
		if a.lib != nil || !a.settingsOpen || a.section != sectionLibrary || a.localBackup.source != backup || a.loading {
			t.Fatal("backup opened for editing", dir)
		}
	}
	a.chooseLibraryBackup(backupRestore, testBackupPicker(t, src))
	if !a.localBackup.failed || a.localBackup.message != locales.LocalBackupDestination() {
		t.Fatal(a.localBackup)
	}
	if err := os.WriteFile(filepath.Join(backup, "library", "extra"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	a.chooseLibraryBackup(backupRestore, testBackupPicker(t, backup, target))
	if a.localBackup.message != locales.LocalBackupInvalid() || !a.localBackup.failed || a.localBackup.output != "" {
		t.Fatal(a.localBackup)
	}
	if dirs, err := os.ReadDir(target); err != nil || len(dirs) != 0 {
		t.Fatal(dirs, err)
	}
}

func TestLibraryBackupCancelAndLatePicker(t *testing.T) {
	a := newTestApp(t)
	a.openSettings(sectionLibrary)
	dir := t.TempDir()
	// An ordinary library is not a backup. Don't ask where to restore it.
	a.chooseLibraryBackup(backupRestore, testBackupPicker(t, a.lib.Root))
	if a.localBackup.message != locales.LocalBackupInvalid() {
		t.Fatal(a.localBackup)
	}
	a.localBackup = libraryBackupState{}
	a.chooseLibraryBackup(backupCreate, testBackupPicker(t, ""))
	if a.busy != "" || a.localBackup.picker != nil || a.localBackup.message != "" {
		t.Fatal("cancelled picker started work")
	}
	var work func()
	a.run = func(f func()) { work = f }
	a.chooseLibraryBackup(backupCreate, testBackupPicker(t, dir))
	a.closeSettings()
	a.openSettings(sectionLibrary)
	work()
	if a.busy != "" || a.localBackup.cancel != nil {
		t.Fatal("closed picker resumed")
	}
	a.chooseLibraryBackup(backupCreate, testBackupPicker(t, dir))
	work()
	if a.busyStop == nil || a.libraryReady() || a.canStartBackup() {
		t.Fatal("backup not active")
	}
	gen := a.loadGen
	a.openLibrary(dir)
	if a.loadGen != gen {
		t.Fatal("library switched mid-backup")
	}
	a.busyStop()
	work()
	if a.localBackup.message != locales.ErrorCancelled() || !a.canStartBackup() || a.busyStop != nil {
		t.Fatal(a.localBackup)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func TestLibraryBackupLayout(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	a := New("")
	a.run = func(f func()) { f() }
	v := ui.NewTester(a.View, 960, 600)
	v.Frame()
	shot(t, v, "welcome-zh")
	if err := v.Click(locales.LocalBackupRestore()); err != nil {
		t.Fatal(err)
	}
	if !a.settingsOpen || a.section != sectionLibrary {
		t.Fatal("missing recovery entry")
	}
	for _, tc := range []struct {
		name  string
		w, h  int
		scale float32
		dark  bool
	}{
		{"small", 800, 520, 1, false}, {"dark", 1040, 600, 1.25, true}, {"large", 1440, 900, 1.5, false}, {"hidpi", 1280, 720, 2, true},
	} {
		v.SetSize(tc.w, tc.h)
		v.SetDark(tc.dark)
		v.SetScale(tc.scale)
		v.Frame()
		v.Frame()
		for _, label := range []string{locales.LocalBackupRestore(), locales.LocalBackupVerify(), locales.CommonDone()} {
			n, ok := v.AccessByRole(ui.RoleButton, label)
			r := n.Bounds
			if !ok || r.X < 0 || r.Y < 0 || r.X+r.W > float32(tc.w) || r.Y+r.H > float32(tc.h) {
				t.Errorf("%s %s: %v", tc.name, label, r)
			}
		}
		shot(t, v, "settings-"+tc.name)
	}
}

func TestSettingsSectionsFitShortWindow(t *testing.T) {
	a := newTestApp(t)
	v := ui.NewTester(a.View, 1040, 600)
	v.SetTitleBar(ui.TitleBar{Height: 40, Right: 138})
	v.SetScale(1.5)
	for _, entry := range sections {
		v.SetDark(entry.section%2 == 0)
		a.openSettings(entry.section)
		v.Frame()
		v.Frame()
		n, ok := v.AccessByRole(ui.RoleButton, locales.CommonDone())
		if r := n.Bounds; !ok || r.Y < 40 || r.Y+r.H > 600 || r.X+r.W > 1040 {
			t.Errorf("%s footer out of bounds: %v", entry.id, r)
		}
		if entry.section == sectionGeneral && !v.HasText(locales.LocalUpdatesManual()) {
			t.Error("manual update status missing")
		}
		shot(t, v, "short-"+entry.id)
	}
	a.closeSettings()
}

func TestLibraryBackupWelcomeResume(t *testing.T) {
	a := New("")
	a.run = func(f func()) { f() }
	backup := filepath.Join(t.TempDir(), "snapshot")
	if _, err := calibre.BackupOffline(t.Context(), workflowLibrary(t), backup); err != nil {
		t.Fatal(err)
	}
	a.openSettings(sectionLibrary)
	a.chooseLibraryBackup(backupRestore, testBackupPicker(t, filepath.Join(backup, "library"), t.TempDir()))
	if !a.localBackup.restored || a.lib != nil {
		t.Fatal(a.localBackup)
	}
	v := ui.NewTester(a.View, 1040, 600)
	v.Frame()
	if err := v.Click(locales.LocalBackupOpen()); err != nil {
		t.Fatal(err)
	}
	if a.lib == nil {
		t.Fatal("no restored library")
	}
	t.Cleanup(func() { a.lib.Close() })
	v.Frame()
	if !v.HasText(locales.BatchAddFolders()) || !v.HasText(locales.CommonAddBooks()) {
		t.Fatal("empty library lacks import choices")
	}
	shot(t, v, "empty-restored")
	v.SetTitleBar(ui.TitleBar{Height: 40, Right: 138})
	v.Frame()
	n, ok := v.AccessByRole(ui.RoleButton, locales.MainDetailsTooltip())
	if !ok || n.Bounds.X+n.Bounds.W > 1040-138 {
		t.Fatalf("toolbar under Windows caption: %v", n.Bounds)
	}
}
