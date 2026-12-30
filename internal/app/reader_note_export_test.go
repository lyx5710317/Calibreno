package app

import (
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReaderNotesFilteredExport(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "记录.md")
	n := readerNotes{query: "船", items: []readingstate.NoteIndex{
		{Item: readingstate.Item{Title: "回声"}, SearchText: "渡船"},
		{Item: readingstate.Item{Title: "不应导出"}, SearchText: "铜哨"},
	}}
	load := func(item readingstate.Item) (readingstate.NoteData, error) {
		return readingstate.NoteData{Sources: []readingtext.Fragment{{Chapter: "第三章", Text: "船靠岸了", Locator: "epubcfi(/6/2)"}}, Body: "想法", Thoughts: "结尾"}, nil
	}
	if err := writeNotesFile(p, "渡船日志", n.matches(), load); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"回声", "船靠岸了", "第三章", "想法", "结尾"} {
		if !strings.Contains(string(raw), s) {
			t.Fatal(string(raw))
		}
	}
	if strings.Contains(string(raw), "epubcfi") || strings.Contains(string(raw), "不应导出") {
		t.Fatal(string(raw))
	}
	if err := writeNotesFile(p, "覆盖", n.matches(), load); err == nil {
		t.Fatal("overwrote existing export")
	}
	b := readerBookmarks{query: "灯", items: []readingstate.Bookmark{{Chapter: "渡口"}, {Excerpt: "灯火"}}}
	if len(b.results()) != 1 || b.results()[0].Excerpt != "灯火" || len(b.items) != 2 {
		t.Fatal("bad bookmark filter")
	}
}

func TestReaderNoteSearchBeyondPreview(t *testing.T) {
	store := readingstate.NewStore(t.TempDir())
	defer store.Close()
	key := readingstate.Key{Library: "library", BookID: 4, Format: "epub", Fingerprint: "v1"}
	data := readingstate.NoteData{NoteVersion: 1, Scope: "selection", Sources: []readingtext.Fragment{{Text: "原文", Locator: "epubcfi(/6/2)"}}, Body: "单独的正文", Thoughts: strings.Repeat("长", 180) + "MyKeyword"}
	if _, err := store.SaveNote(t.Context(), key, readingstate.Item{Title: "书摘"}, data); err != nil {
		t.Fatal(err)
	}
	items, err := store.NoteIndex(t.Context(), key)
	if err != nil || len(items) != 1 || len([]rune(items[0].Preview)) != 160 || items[0].Excerpt != "原文" {
		t.Fatal("unexpected excerpt", err)
	}
	notes := readerNotes{items: items}
	for _, q := range []string{"单独的正文", "mykeyword", "原文", "书摘"} {
		notes.query = q
		if len(notes.matches()) != 1 {
			t.Errorf("missing match for %q", q)
		}
	}
	notes.query = "没有的内容"
	if len(notes.matches()) != 0 {
		t.Fatal("unexpected match")
	}
}
