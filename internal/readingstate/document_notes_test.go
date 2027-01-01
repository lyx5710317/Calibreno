package readingstate

import (
	"strings"
	"testing"

	"dalibre/internal/readingtext"
)

func TestDocumentNoteIndexKeepsLocalChapterOnly(t *testing.T) {
	store := NewStore(t.TempDir())
	defer store.Close()
	ctx := t.Context()
	key := Key{"library", 8, "epub", "first"}
	n := NoteData{NoteVersion: 1, Scope: "document", Question: "概括故事", Answer: "答", Body: "正文",
		Preset: "chapter", Chapter: "下卷 › 第一章", Locator: "epubcfi(/6/4)", DocumentHref: "part.xhtml#two"}
	item, err := store.SaveNote(ctx, key, Item{Title: "本章总结"}, n)
	if err != nil {
		t.Fatal(err)
	}
	n.Body, n.Thoughts = "自己整理的内容", "想法"
	if saved, err := store.SaveNote(ctx, key, item, n); err != nil || saved.ID != item.ID {
		t.Fatal("local edits changed note identity", err)
	}
	rows, err := store.NoteIndex(ctx, key)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	row := rows[0]
	if !row.FromAI || row.Preset != n.Preset || row.Chapter != n.Chapter || row.ChapterHref != n.DocumentHref || row.Locator != n.Locator ||
		row.SummaryHref != "" || row.Excerpt != "" || len(row.Marks) != 0 || !row.MatchesText("下卷") || row.MatchesText("part.xhtml") {
		t.Fatal("document metadata leaked into reader marks or text", row)
	}
	for _, change := range []func(*NoteData){
		func(n *NoteData) { n.Scope = "chat" },
		func(n *NoteData) { n.Preset = "" },
		func(n *NoteData) { n.Preset = "report" },
		func(n *NoteData) { n.Preset = "custom" },
		func(n *NoteData) { n.Chapter = " " },
		func(n *NoteData) { n.DocumentHref = "" },
		func(n *NoteData) { n.Locator = "not-a-cfi" },
		func(n *NoteData) { n.ChapterHref = n.DocumentHref },
	} {
		other := n
		change(&other)
		if other.Valid() {
			t.Fatalf("invalid document note accepted: %+v", other)
		}
	}
}

func TestDocumentNoteIndexExcludesForgedMarksAndSource(t *testing.T) {
	store := NewStore(t.TempDir())
	defer store.Close()
	ctx := t.Context()
	key := Key{"library", 8, "epub", "first"}
	raw := `{"NoteVersion":1,"Scope":"document","Preset":"chapter","Answer":"答","Locator":"invalid","Summary":true,"ChapterHref":"chapter","MarkStyle":"underline","Sources":[{"Chapter":"伪造","Locator":"epubcfi(/6/4)","Text":"原文"}],"Marks":["epubcfi(/6/2)"]}`
	for _, body := range []string{raw, strings.Replace(raw, "document", "chat", 1)} {
		if _, err := store.SaveItem(ctx, key, Note, Item{Title: "聊天"}, []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := store.NoteIndex(ctx, key)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	for _, row := range rows {
		if row.Preset+row.Locator+row.Chapter+row.ChapterHref+row.Excerpt+row.SummaryHref+row.MarkStyle != "" || len(row.Marks) != 0 {
			t.Fatal("chat supplied annotations", row)
		}
	}
}

func TestNoteIndexEmptyRangeFallsBackToLocator(t *testing.T) {
	store := NewStore(t.TempDir())
	defer store.Close()
	ctx := t.Context()
	key := Key{"library", 8, "epub", "first"}
	src := readingtext.Fragment{Text: "原文", Locator: "epubcfi(/6/4)", Chapter: "第一章"}
	n := NoteData{NoteVersion: 1, Scope: "selection", Body: "笔记", ChapterHref: "one", Sources: []readingtext.Fragment{src}}
	if _, err := store.SaveNote(ctx, key, Item{Title: "新笔记"}, n); err != nil {
		t.Fatal(err)
	}
	legacy := `{"Turns":[{"Sources":[{"Chapter":"第一章","Locator":"epubcfi(/6/4)","Range":"","Text":"原文"}]}]}`
	if _, err := store.SaveItem(ctx, key, Note, Item{Title: "旧笔记"}, []byte(legacy)); err != nil {
		t.Fatal(err)
	}
	rows, err := store.NoteIndex(ctx, key)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	for _, row := range rows {
		if row.Locator != src.Locator || row.Chapter != src.Chapter || (row.Title == "新笔记" && row.ChapterHref != n.ChapterHref) {
			t.Fatal(row)
		}
	}
}

func TestNoteIndexOnlyDistinctExtraSourceRanges(t *testing.T) {
	store := NewStore(t.TempDir())
	defer store.Close()
	ctx, key := t.Context(), Key{"library", 8, "epub", "first"}
	const sources = `[{"Range":"epubcfi(/6/4!/4,/2:1,/2:10)"},{"Range":"epubcfi(/6/4!/4/2:2)"},{"Range":"epubcfi(/6/4!/4,/2:1,/2:10)"},{"Range":"epubcfi(/6/4!/4,/2:3,/2:7)"},{"Range":"epubcfi(/6/4!/4,/2:3,/2:7)"}]`
	for name, content := range map[string]string{
		"new":    `{"NoteVersion":1,"Scope":"selection","Sources":` + sources + "}",
		"legacy": `{"Turns":[{"Sources":` + sources + "}]}",
		"chat":   `{"NoteVersion":1,"Scope":"chat","Sources":` + sources + "}",
	} {
		if _, err := store.SaveItem(ctx, key, Note, Item{Title: name}, []byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := store.NoteIndex(ctx, key)
	if err != nil || len(rows) != 3 {
		t.Fatal(rows, err)
	}
	for _, r := range rows {
		if r.Title == "chat" {
			if len(r.ExtraRanges) != 0 {
				t.Fatal("chat contains selection", r)
			}
		} else if len(r.ExtraRanges) != 1 || r.ExtraRanges[0] != "epubcfi(/6/4!/4,/2:3,/2:7)" {
			t.Fatal(r)
		}
	}
}
