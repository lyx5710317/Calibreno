package app

import (
	"os"
	"path/filepath"
	"testing"

	"dalibre/internal/readingstate"
)

func TestNoteUpgradeAndRestore(t *testing.T) {
	ctx := t.Context()
	key := readingstate.Key{Library: "test", BookID: 1, Format: "EPUB", Fingerprint: "fixture"}
	raw := []byte(`{"Version":2,"Turns":[{"mode":"explain","answer":"原回答","Sources":[{"Text":"原句","Locator":"epubcfi(/6/2)"}]}]}`)
	root := t.TempDir()
	store := readingstate.NewStore(root)
	item, err := store.SaveItem(ctx, key, readingstate.Note, readingstate.Item{Title: "旧笔记"}, raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "reading-positions.db")
	backup, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	store = readingstate.NewStore(root)
	defer store.Close()
	old, err := store.LoadItem(ctx, key, readingstate.Note, item)
	if err != nil {
		t.Fatal(err)
	}
	n, err := decodeLocalNote(old, item.Updated)
	if err != nil || n.Answer != "原回答" || n.Sources[0].Range != "" {
		t.Fatal("v2 note", err)
	}
	n.Body = "编辑后的笔记"
	saved, err := store.SaveNote(ctx, key, item, n)
	if err != nil {
		t.Fatal(err)
	}
	newContent, err := store.LoadItem(ctx, key, readingstate.Note, saved)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := decodeThread(newContent); ok {
		t.Fatal("new note interpreted as an old conversation")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	// Restore to a separate directory, leaving the newer database intact.
	recovered := t.TempDir()
	if err := os.WriteFile(filepath.Join(recovered, "reading-positions.db"), backup, 0600); err != nil {
		t.Fatal(err)
	}
	restored := readingstate.NewStore(recovered)
	defer restored.Close()
	data, err := restored.LoadItem(ctx, key, readingstate.Note, item)
	if err != nil || string(data) != string(raw) {
		t.Fatal("backup mismatch", err)
	}
	if _, ok := decodeThread(data); !ok {
		t.Fatal("restored file unreadable by legacy decoder")
	}
}
