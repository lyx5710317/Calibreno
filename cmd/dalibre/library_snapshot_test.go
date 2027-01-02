package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"dalibre/internal/calibre"
)

func TestLibrarySnapshotCommands(t *testing.T) {
	base := t.TempDir()
	source := filepath.Join(base, "library")
	backup := filepath.Join(base, "backup")
	restored := filepath.Join(base, "copy")
	lib, err := calibre.Create(source)
	if err != nil {
		t.Fatal(err)
	}
	lib.Close()
	var first string
	for _, args := range [][]string{{"create", source, backup}, {"verify", backup}, {"restore", backup, restored}} {
		var b bytes.Buffer
		if err := librarySnapshot(args, &b); err != nil {
			t.Fatal(err)
		}
		if first == "" {
			first = b.String()
		}
		if first != b.String() || !bytes.Contains(b.Bytes(), []byte("SHA256")) {
			t.Fatal("report mismatch")
		}
	}
	if _, err = os.Stat(filepath.Join(restored, "metadata.db")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{nil, {"create", source, backup}, {"restore", backup, source}, {"verify", source}, {"verify", "bad", "extra"}} {
		if err := librarySnapshot(args, &bytes.Buffer{}); err == nil {
			t.Fatal("accepted invalid input", args)
		}
	}
}
