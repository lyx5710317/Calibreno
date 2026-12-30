package readingstate

import (
	"database/sql"
	"errors"
	"strings"
	"testing"

	"dalibre/internal/readingtext"
)

func TestPlainChatNotesStayLocal(t *testing.T) {
	store := NewStore(t.TempDir())
	defer store.Close()
	ctx := t.Context()
	key := Key{"library", 8, "epub", "first"}
	n := NoteData{NoteVersion: 1, Scope: "chat", Question: "问", Answer: "回答", Body: "正文", Thoughts: "自己的想法"}
	item, err := store.SaveNote(ctx, key, Item{Title: "本地标题"}, n)
	if err != nil {
		t.Fatal(err)
	}
	n.Sources = []readingtext.Fragment{}
	n.Body = "编辑"
	if _, err = store.SaveNote(ctx, key, Item{Title: "重复"}, n); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("saved duplicate answer", err)
	}
	if _, err = store.SaveNote(ctx, key, item, n); err != nil {
		t.Fatal(err)
	}
	rows, err := store.NoteIndex(ctx, key)
	if err != nil || len(rows) != 1 || !rows[0].FromAI || rows[0].SummaryHref != "" || rows[0].Excerpt != "" || len(rows[0].Marks) != 0 || strings.TrimSpace(rows[0].SearchText) != "本地标题" {
		t.Fatal("exposed note as a source", rows, err)
	}
	key.Fingerprint = "second"
	if rows, err = store.NoteIndex(ctx, key); err != nil || len(rows) != 0 {
		t.Fatal("note crossed book revisions", rows, err)
	}
}

func TestSourceFreeNoteBoundaries(t *testing.T) {
	for _, change := range []func(*NoteData){
		func(n *NoteData) { n.Scope = "" },
		func(n *NoteData) { n.Scope = "page" },
		func(n *NoteData) { n.Scope = "selection" },
		func(n *NoteData) { n.Scope = "unknown" },
		func(n *NoteData) { n.NoteVersion = 0 },
		func(n *NoteData) { n.Question = " " },
		func(n *NoteData) { n.Answer = " " },
		func(n *NoteData) { n.Body = " " },
		func(n *NoteData) { n.Sources = []readingtext.Fragment{{Text: "原文", Locator: "epubcfi(/6/2)"}} },
		func(n *NoteData) { n.Marks = []string{"epubcfi(/6/2)"} },
		func(n *NoteData) { n.ChapterHref = "chapter" },
		func(n *NoteData) { n.Part = 1 },
		func(n *NoteData) { n.Parts = 1 },
		func(n *NoteData) { n.Summary = true },
		func(n *NoteData) { n.Sample = true },
		func(n *NoteData) { n.Partial = true },
		func(n *NoteData) { n.Edited = true },
		func(n *NoteData) { n.Template = "{{selection}}" },
	} {
		n := NoteData{NoteVersion: 1, Scope: "chat", Question: "问", Answer: "答", Body: "正文"}
		change(&n)
		if n.Valid() {
			t.Fatalf("accepted invalid source-free note: %+v", n)
		}
	}
}

func TestChatIndexIgnoresForgedSourceFields(t *testing.T) {
	store := NewStore(t.TempDir())
	defer store.Close()
	ctx := t.Context()
	key := Key{"library", 8, "epub", "first"}
	// The index is read before a note is opened and decoded by the app.
	raw := []byte(`{"NoteVersion":1,"Scope":"chat","Summary":true,"ChapterHref":"chapter","Sources":[{"Text":"原文"}],"Marks":["epubcfi(/6/2)"]}`)
	if _, err := store.SaveItem(ctx, key, Note, Item{Title: "聊天"}, raw); err != nil {
		t.Fatal(err)
	}
	rows, err := store.NoteIndex(ctx, key)
	if err != nil || len(rows) != 1 || rows[0].Excerpt != "" || rows[0].SummaryHref != "" || len(rows[0].Marks) != 0 {
		t.Fatal("chat supplied reader annotations", rows, err)
	}
}
