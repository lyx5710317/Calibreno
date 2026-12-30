//go:build !lite

package readerhost

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"dalibre/internal/readingstate"
)

func TestSnapshotChecksOpenedRevision(t *testing.T) {
	path := filepath.Join(t.TempDir(), "story.epub")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	store := readingstate.NewStore(t.TempDir())
	defer store.Close()
	s, err := Open(t.Context(), Source{Library: "sample", BookID: 4, Format: "epub", Path: path}, nil, store)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	data, err := s.Snapshot(t.Context(), 8)
	if err != nil || string(data) != "original" {
		t.Fatal("snapshot mismatch", err)
	}
	if _, err = s.Snapshot(t.Context(), 7); err == nil {
		t.Fatal("size limit ignored")
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if _, err = s.Snapshot(ctx, 10); !errors.Is(err, context.Canceled) {
		t.Fatal("cancel ignored", err)
	}
	if err = os.WriteFile(path, []byte("modified"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Snapshot(t.Context(), 10); err == nil {
		t.Fatal("uploaded same-size change")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Snapshot(t.Context(), 10); err == nil {
		t.Fatal("closed book readable")
	}
}
