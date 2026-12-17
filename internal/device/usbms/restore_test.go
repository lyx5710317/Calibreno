package usbms

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestRejectChangedReadingBackup(t *testing.T) {
	for _, mode := range []string{"different book", "different device", "modified backup", "new notes", "repeated restore"} {
		t.Run(mode, func(t *testing.T) {
			v, root := newVolume(t)
			cfg := testConfig
			cfg.BackupDir = t.TempDir()
			write(t, root, testBook, "book")
			write(t, root, testNote, "secret")
			d, err := Open(t.Context(), v, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			if err := d.Delete(t.Context(), []string{testBook}); err != nil {
				t.Fatal(err)
			}
			write(t, root, testBook, "book")
			backups, err := ReadingBackups(cfg.BackupDir)
			if err != nil || len(backups) != 1 {
				t.Fatal(backups, err)
			}
			p, err := d.PreviewRestore(t.Context(), backups[0])
			if err != nil || len(p.Add) != 1 {
				t.Fatal(p, err)
			}
			want := ErrDeviceBook
			switch mode {
			case "different book":
				write(t, root, testBook, "other")
			case "different device":
				write(t, root, driveInfoFile, "{}")
			case "modified backup":
				write(t, filepath.Join(cfg.BackupDir, backups[0].Key), testNote, "modified")
				want = ErrBackupInvalid
			case "new notes":
				write(t, root, testNote, "new")
				want = ErrBackupInvalid
			case "repeated restore":
				if err := d.RestoreMissing(t.Context(), p); err != nil {
					t.Fatal(err)
				}
				p, err = d.PreviewRestore(t.Context(), backups[0])
				if err != nil || len(p.Add) != 0 || len(p.Keep) != 1 {
					t.Fatal(p, err)
				}
				return
			}
			if err := d.RestoreMissing(t.Context(), p); !errors.Is(err, want) {
				t.Fatalf("expected %v, got %v", want, err)
			}
			data, err := fs.ReadFile(v, testNote)
			if mode == "new notes" {
				if err != nil || string(data) != "new" {
					t.Fatal("overwritten", err)
				}
			} else if !os.IsNotExist(err) {
				t.Fatal("unexpected restored file", err)
			}
		})
	}
}

func TestRestoreKeepsConcurrentFile(t *testing.T) {
	v, dir := newVolume(t)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	write(t, dir, "staged", "backup")
	write(t, dir, "original", "newer")
	if err := publishReadingFile(root, "staged", "original"); err == nil {
		t.Fatal("published over new file")
	}
	if data, err := fs.ReadFile(v, "original"); err != nil || string(data) != "newer" {
		t.Fatal(string(data), err)
	}
}
