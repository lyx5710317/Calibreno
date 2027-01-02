package readingstate

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadingBackupRoundTrip(t *testing.T) {
	ctx := t.Context()
	s := NewStore(t.TempDir())
	defer s.Close()
	k := Key{"local", 9, "EPUB", "abc"}
	p := Position{"epubcfi(/6/2!/4/2:3)", .45}
	if err := s.Save(k, p); err != nil {
		t.Fatal(err)
	}
	if err := s.AddBookmark(ctx, k, Bookmark{Position: p, Chapter: "第一章"}); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []ItemKind{Conversation, Prompt, Note} {
		if _, err := s.SaveItem(ctx, k, kind, Item{Title: "原文"}, []byte(`{"text":"abc"}`)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.RecordUpload(ctx, k, Upload{Account: "token-never-export", Reference: "upload-id", Title: "book"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "a.crbackup")
	if err := s.Export(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err := s.Export(ctx, path); !errors.Is(err, os.ErrExist) {
		t.Fatal("overwrite", err)
	}
	blob, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	z, err := gzip.NewReader(bytes.NewReader(blob))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(z)
	if err != nil || bytes.Contains(raw, []byte("token-never-export")) || bytes.Contains(raw, []byte("upload-id")) {
		t.Fatal("leaked grant", err)
	}
	dst := NewStore(t.TempDir())
	defer dst.Close()
	if n, err := dst.Restore(ctx, path); n != 5 || err != nil {
		t.Fatal(n, err)
	}
	p.Fraction = .87
	if err := dst.Save(k, p); err != nil {
		t.Fatal(err)
	}
	if n, err := dst.Restore(ctx, path); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	if got, ok, err := dst.Load(k); !ok || err != nil || got != p {
		t.Fatal(got, ok, err)
	}
	if bm, err := dst.Bookmarks(ctx, k); err != nil || len(bm) != 1 || bm[0].Chapter != "第一章" {
		t.Fatal(bm, err)
	}
	for _, kind := range []ItemKind{Conversation, Prompt, Note} {
		got, err := dst.ListItems(ctx, k, kind)
		if err != nil || len(got) != 1 || got[0].Title != "原文" {
			t.Fatal(got, err)
		}
	}
	if err = os.WriteFile(path, blob[:len(blob)-3], 0600); err != nil {
		t.Fatal(err)
	}
	clean := NewStore("")
	defer clean.Close()
	if n, err := clean.Restore(ctx, path); n != 0 || !errors.Is(err, ErrArchive) {
		t.Fatal(n, err)
	}
	if _, ok, err := clean.Load(k); ok || err != nil {
		t.Fatal("partial restore", err)
	}
}

func TestReadingBackupRotation(t *testing.T) {
	s := NewStore(t.TempDir())
	defer s.Close()
	if err := s.Save(Key{"L", 1, "EPUB", "a"}, Position{}); err != nil {
		t.Fatal(err)
	}
	dir := s.BackupDir()
	now := time.Now()
	for i := 0; i < 9; i++ {
		for j := 0; j < 2; j++ {
			if err := s.Snapshot(t.Context(), "daily", now.AddDate(0, 0, i).Add(time.Duration(j))); err != nil {
				t.Fatal(err)
			}
		}
		if i == 0 {
			if err := os.WriteFile(filepath.Join(dir, "personal.crbackup"), []byte("mine"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.Snapshot(t.Context(), "update", now); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadDir(dir)
	if err != nil || len(got) != 9 {
		t.Fatal(got, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "personal.crbackup")); string(b) != "mine" {
		t.Fatal("manual export removed")
	}
}

func TestReadingBackupRollsBackOnWriteError(t *testing.T) {
	ctx := t.Context()
	s, dst := NewStore(""), NewStore("")
	defer s.Close()
	defer dst.Close()
	k := Key{"local", 9, "EPUB", "abc"}
	pos := Position{"epubcfi(/6/2!/4/2:3)", .45}
	if err := s.Save(k, pos); err != nil {
		t.Fatal(err)
	}
	if err := s.AddBookmark(ctx, k, Bookmark{Position: pos}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "restore.crbackup")
	if err := s.Export(ctx, path); err != nil {
		t.Fatal(err)
	}
	db, err := dst.database()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TRIGGER fail_restore BEFORE INSERT ON reading_bookmarks BEGIN SELECT RAISE(ABORT,'test write error'); END;`); err != nil {
		t.Fatal(err)
	}
	if n, err := dst.Restore(ctx, path); n != 0 || err == nil {
		t.Fatal(n, err)
	}
	if _, ok, err := dst.Load(k); ok || err != nil {
		t.Fatal("position survived rollback", err)
	}
}

func TestReadingBackupReplacesTruncatedDaily(t *testing.T) {
	s := NewStore(t.TempDir())
	defer s.Close()
	if err := s.Save(Key{"L", 1, "EPUB", "a"}, Position{Locator: "epubcfi(/6/2)", Fraction: 0.1}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 31, 14, 5, 6, 10, time.Local)
	if err := s.Snapshot(t.Context(), "daily", now); err != nil {
		t.Fatal(err)
	}
	dir := s.BackupDir()
	list, err := os.ReadDir(dir)
	if err != nil || len(list) != 1 {
		t.Fatal(err)
	}
	damaged := filepath.Join(dir, list[0].Name())
	if err := os.Truncate(damaged, 17); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.Snapshot(t.Context(), "daily", now); err != nil {
			t.Fatal(err)
		}
	}
	list, err = os.ReadDir(dir)
	if err != nil || len(list) != 2 {
		t.Fatal(err, len(list))
	}
	clean := NewStore("")
	defer clean.Close()
	if n, err := clean.Restore(t.Context(), filepath.Join(dir, list[1].Name())); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}
