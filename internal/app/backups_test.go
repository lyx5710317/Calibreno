package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
)

func TestKindleBackupPreviewAndRestore(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	a := newTestApp(t)
	a.kindleBackupDir = t.TempDir()
	dir := fakeKindle(t, false)
	book := "documents/三体.azw3"
	note := "documents/三体.sdr/old.mbp"
	fresh := "documents/三体.sdr/new.mbp"
	write := func(file, body string) {
		t.Helper()
		name := filepath.Join(dir, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(book, "book")
	write(note, "note")
	write(fresh, "original")
	d := plugIn(t, a, dir)
	if err := d.Delete(t.Context(), []string{book}); err != nil {
		t.Fatal(err)
	}
	write(book, "book")
	write(fresh, "later")
	a.openTransferSettings(transferKindle)
	tt := ui.NewTester(a.View, 1440, 900)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	clickBatch(t, tt, locales.BackupTitle())
	shot(t, tt, "backups")
	clickBatch(t, tt, locales.BackupPreview())
	shot(t, tt, "restore-preview")
	tt.SetDark(true)
	tt.SetScale(1.5)
	tt.Frame()
	shot(t, tt, "restore-preview-dark")
	if a.backups == nil || a.backups.preview == nil || len(a.backups.preview.Add) != 1 || len(a.backups.preview.Keep) != 1 {
		t.Fatal(tt.Texts())
	}
	clickBatch(t, tt, locales.BackupRestore())
	for file, want := range map[string]string{note: "note", fresh: "later"} {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(file)))
		if err != nil || string(data) != want {
			t.Fatalf("%s = %q, %v", file, data, err)
		}
	}
}
