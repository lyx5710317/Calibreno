package readingstate

import (
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	"dalibre/internal/readingtext"
)

func TestNoteIsolationAndConflicts(t *testing.T) {
	root := t.TempDir()
	ctx := t.Context()
	key := Key{"library", 8, "epub", "first"}
	store := NewStore(root)
	src := readingtext.Fragment{Text: "证据", Chapter: "第二章", Locator: "epubcfi(/6/4)", Range: "epubcfi(/6/4!/4,/2:1,/2:3)"}
	n := NoteData{NoteVersion: 1, Sources: []readingtext.Fragment{src}, Scope: "chapter", ChapterHref: "ch2", Summary: true, TemplateVersion: 1, Marks: []string{src.Range}, Answer: "模型结果", Body: "删改稿", Thoughts: "自己的注释"}
	saved, err := store.SaveNote(ctx, key, Item{Title: "回声"}, n)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveNote(ctx, key, Item{Title: "重复"}, n); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("duplicate", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = NewStore(root)
	defer store.Close()
	later := key
	later.Fingerprint = "second"
	if got, err := store.NoteIndex(ctx, later); err != nil || len(got) != 0 {
		t.Fatal("other revision", got, err)
	}
	rows, err := store.NoteIndex(ctx, key)
	if err != nil || len(rows) != 1 || !rows[0].FromAI || rows[0].Excerpt != "证据" || rows[0].SearchText != "回声 证据" || rows[0].Chapter != "第二章" || rows[0].Preview != "自己的注释" || rows[0].SummaryHref != "ch2" || len(rows[0].Marks) != 1 || rows[0].Marks[0] != src.Range {
		t.Fatal("index", rows, err)
	}
	n.Body = "改稿二"
	n.Marks = nil
	other, err := store.SaveNote(ctx, key, saved, n)
	if err != nil {
		t.Fatal(err)
	}
	n.Thoughts = "expired"
	if _, err := store.SaveNote(ctx, key, saved, n); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("overwrote newer note", err)
	}
	if err := store.DeleteItem(ctx, key, Note, saved); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("stale delete")
	}
	raw, err := store.LoadItem(ctx, key, Note, other)
	var actual NoteData
	if err != nil || json.Unmarshal(raw, &actual) != nil || actual.Thoughts != "自己的注释" || actual.Answer != "模型结果" || actual.Body != "改稿二" || actual.Created <= 0 {
		t.Fatal(actual, err)
	}
	if err := store.DeleteItem(ctx, key, Note, other); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveNote(ctx, key, other, n); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("resurrected note")
	}
	if rows, err := store.NoteIndex(ctx, key); err != nil || len(rows) != 0 {
		t.Fatal("stale summary or marks")
	}
	n.Marks = []string{"epubcfi(/6/9)"}
	if _, err := store.SaveNote(ctx, key, Item{Title: "unconfirmed"}, n); !errors.Is(err, ErrInvalidNote) {
		t.Fatal("forged annotation", err)
	}
	n.Marks = nil
	n.Scope = "chapter_part"
	if n.Valid() {
		t.Fatal("chapter excerpt labeled as a whole chapter")
	}
}

func TestPersistentMarkStyleAndLookup(t *testing.T) {
	root := t.TempDir()
	s := NewStore(root)
	ctx := t.Context()
	key := Key{"library", 17, "epub", "first"}
	f := readingtext.Fragment{Chapter: "归帆", Text: "船", Locator: "epubcfi(/6/2)", Range: "epubcfi(/6/2!/4,/2:0,/2:1)"}
	n := NoteData{NoteVersion: 1, Scope: "selection", Sources: []readingtext.Fragment{f}, Marks: []string{f.Range}, MarkStyle: "highlight", MarkColor: "green"}
	item, err := s.SaveNote(ctx, key, Item{Title: "船"}, n)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s = NewStore(root)
	defer s.Close()
	list, err := s.NoteIndex(ctx, key)
	if err != nil || len(list) != 1 || list[0].MarkStyle != "highlight" || list[0].MarkColor != "green" || list[0].Locator != f.Range {
		t.Fatal(list, err)
	}
	n.MarkColor = "purple"
	got, raw, err := s.SelectionNote(ctx, key, n)
	if err != nil || got != item || len(raw) == 0 {
		t.Fatal(got, err)
	}
	n.MarkColor = "transparent"
	if n.Valid() {
		t.Fatal("invalid named color")
	}
}
