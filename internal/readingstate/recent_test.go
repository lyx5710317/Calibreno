package readingstate

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecentBooksByLibraryAndRevision(t *testing.T) {
	s := NewStore(t.TempDir())
	defer s.Close()
	ctx := t.Context()
	k := Key{"local", 1, "EPUB", "old"}
	changed, other, second := k, k, k
	changed.Fingerprint = "changed"
	other.Library = "other"
	second.BookID = 2
	if err := s.Save(k, Position{Fraction: .75}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Recent(ctx, k.Library); err != nil || len(got) > 0 {
		t.Fatal(got, err)
	}
	for i, key := range []Key{k, second, other, changed} {
		if err := s.RecordOpen(ctx, key, time.Unix(int64(i+1), 0)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RecordOpen(ctx, k, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	check := func(s *Store) {
		recent, err := s.Recent(ctx, k.Library)
		if err != nil || len(recent) != 2 || recent[0].Key != changed || recent[0].Fraction != 0 || recent[1].Key != second {
			t.Fatal(recent, err)
		}
	}
	check(s)
	path := filepath.Join(t.TempDir(), "history.crbackup")
	if err := s.Export(ctx, path); err != nil {
		t.Fatal(err)
	}
	dst := NewStore("")
	defer dst.Close()
	if n, err := dst.Restore(ctx, path); err != nil || n != 4 {
		t.Fatal(n, err)
	}
	check(dst)
	if err := s.ClearRecent(ctx, k.Library); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Recent(ctx, k.Library); err != nil || len(got) > 0 {
		t.Fatal(got, err)
	}
	if got, err := s.Recent(ctx, other.Library); err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
	if pos, ok, err := s.Load(k); err != nil || !ok || pos.Fraction != .75 {
		t.Fatal(pos, ok, err)
	}
}

func TestRecentBooksDoNotCreateUnusedDatabase(t *testing.T) {
	root := t.TempDir()
	s := NewStore(root)
	defer s.Close()
	if items, err := s.Recent(t.Context(), "L"); err != nil || len(items) != 0 {
		t.Fatal(items, err)
	}
	if _, err := os.Stat(filepath.Join(root, "reading-positions.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("opening an empty history created a database", err)
	}
}
