package calibre

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOfflineLibraryRoundTrip(t *testing.T) {
	parent := t.TempDir()
	lib := newTestLibrary(t)
	id := addLibraryScanBook(t, lib, "灯塔", "Reader", writeTemp(t, "test.epub", "first"))
	if err := lib.AddFormat(id, writeTemp(t, "another.pdf", "second")); err != nil {
		t.Fatal(err)
	}
	source := lib.Root
	lib.Close()
	if err := os.Mkdir(filepath.Join(source, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(parent, "备份")
	report, err := BackupOffline(t.Context(), source, archive)
	if err != nil || report.Files < 3 || report.Bytes < 10 {
		t.Fatal(report, err)
	}
	if got, err := VerifyOfflineBackup(t.Context(), archive); err != nil || got != report {
		t.Fatal(got, err)
	}
	dst := filepath.Join(parent, "restored")
	if got, err := RestoreOffline(t.Context(), archive, dst); err != nil || got != report {
		t.Fatal(got, err)
	}
	restored, err := OpenReadOnly(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	b, err := restored.Book(id)
	if err != nil || b.Title != "灯塔" {
		t.Fatal(b, err)
	}
	for format, want := range map[string]string{"EPUB": "first", "PDF": "second"} {
		file, err := restored.ReadingFile(b, format)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(file.Path)
		if err != nil || string(got) != want {
			t.Fatal(format, err)
		}
	}
	if _, err = os.Stat(filepath.Join(dst, "empty")); err != nil {
		t.Fatal(err)
	}
	if _, err = BackupOffline(t.Context(), source, archive); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	if _, err = RestoreOffline(t.Context(), archive, source); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(archive, "library", "extra"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = VerifyOfflineBackup(t.Context(), archive); !errors.Is(err, ErrBackupChanged) {
		t.Fatal(err)
	}
	fail := filepath.Join(parent, "failed")
	if _, err = RestoreOffline(t.Context(), archive, fail); !errors.Is(err, ErrBackupChanged) {
		t.Fatal(err)
	}
	if _, err = os.Stat(fail); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial restore")
	}
}

func TestOfflineLibraryStopsBeforePublication(t *testing.T) {
	parent := t.TempDir()
	lib := newTestLibrary(t)
	source := lib.Root
	lib.Close()
	if _, err := BackupOffline(t.Context(), source, filepath.Join(source, "nested")); err == nil {
		t.Fatal("nested backup")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	out := filepath.Join(parent, "backup")
	if _, err := BackupOffline(ctx, source, out); err == nil {
		t.Fatal("cancelled backup created")
	}
	if err := os.WriteFile(filepath.Join(source, "metadata.db-wal"), []byte("not closed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := BackupOffline(t.Context(), source, out); !errors.Is(err, ErrLibraryBusy) {
		t.Fatal(err)
	}
	if list, err := os.ReadDir(parent); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
}
