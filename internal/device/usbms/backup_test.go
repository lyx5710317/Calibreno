package usbms

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"dalibre/internal/device"
)

const testBook = "documents/三体.azw3"
const testNote = "documents/三体.sdr/notes/1.mbp"

type failingStorage struct {
	device.Storage
	failRead, failRemove string
}

func (s failingStorage) Open(name string) (fs.File, error) {
	if name == s.failRead {
		return nil, fs.ErrPermission
	}
	return s.Storage.Open(name)
}
func (s failingStorage) Remove(name string) error {
	if name == s.failRemove {
		return fs.ErrPermission
	}
	return s.Storage.Remove(name)
}

func TestProtectedRemoval(t *testing.T) {
	for _, mode := range []string{"verified", "shared", "unknown sibling", "backup blocked", "disconnected", "cleanup failed", "cancelled", "missing book", "no notes"} {
		t.Run(mode, func(t *testing.T) {
			v, root := newVolume(t)
			cfg := testConfig
			cfg.BackupDir = t.TempDir()
			write(t, root, testBook, "book")
			if mode != "no notes" {
				write(t, root, testNote, "笔记")
			}
			d, err := Open(t.Context(), v, cfg)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch mode {
			case "shared":
				write(t, root, "documents/三体.pdf", "pdf")
			case "unknown sibling":
				write(t, root, "documents/三体.epub", "epub")
			case "backup blocked":
				d.cfg.BackupDir = filepath.Join(root, filepath.FromSlash(testBook))
			case "disconnected":
				d.st = failingStorage{Storage: v, failRead: testNote}
			case "cleanup failed":
				d.st = failingStorage{Storage: v, failRemove: testNote}
			case "cancelled":
				cancel()
			case "missing book":
				if err := v.Remove(testBook); err != nil {
					t.Fatal(err)
				}
			}
			err = d.Delete(ctx, []string{testBook})
			kept := mode == "backup blocked" || mode == "disconnected" || mode == "cancelled"
			if (err != nil) != (kept || mode == "cleanup failed") {
				t.Fatalf("delete error = %v", err)
			}
			if mode == "cleanup failed" && !errors.Is(err, fs.ErrPermission) {
				t.Fatal(err)
			}
			if (len(d.Books()) == 1) != kept {
				t.Fatal("wrong device book count")
			}
			for file, want := range map[string]bool{testBook: kept, testNote: mode != "verified" && mode != "no notes"} {
				_, err := v.Stat(file)
				if (err == nil) != want || err != nil && !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("%s: %v", file, err)
				}
			}
			dirs, err := os.ReadDir(cfg.BackupDir)
			if err != nil {
				t.Fatal(err)
			}
			if mode != "verified" && mode != "cleanup failed" {
				if len(dirs) != 0 {
					t.Fatalf("unexpected snapshot: %v", dirs)
				}
				return
			}
			if len(dirs) != 1 {
				t.Fatalf("snapshots = %v", dirs)
			}
			dir := filepath.Join(cfg.BackupDir, dirs[0].Name())
			data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
			if err != nil {
				t.Fatal(err)
			}
			var m snapshot
			if err := json.Unmarshal(data, &m); err != nil {
				t.Fatal(err)
			}
			note, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(testNote)))
			if err != nil || string(note) != "笔记" {
				t.Fatalf("note = %q, %v", note, err)
			}
			if m.Version != 1 || m.Device != d.Info().ID || m.Created.IsZero() || m.Book.Path != testBook || m.Book.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte("book"))) || len(m.Files) != 1 || m.Files[0] != (snapshotFile{testNote, int64(len(note)), fmt.Sprintf("%x", sha256.Sum256(note))}) {
				t.Fatalf("manifest = %+v", m)
			}
		})
	}
}
