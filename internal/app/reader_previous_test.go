package app

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

func TestReaderPreviousNotes(t *testing.T) {
	s := readingstate.NewStore("")
	defer s.Close()
	ctx := t.Context()
	old := readingstate.Key{Library: "L", BookID: 12, Format: "EPUB", Fingerprint: "old"}
	current, other := old, old
	current.Fingerprint = "new"
	other.Library = "other"
	const span = "epubcfi(/6/4!/4/2,/1:0,/1:7)"
	const original = "epubcfi(/6/2!/4/2,/1:0,/1:7)"
	data := readingstate.NoteData{NoteVersion: 1, Scope: "selection", Body: "私人笔记", Marks: []string{original}, MarkStyle: "highlight", MarkColor: "green", ChapterHref: "old.html", Sources: []readingtext.Fragment{{Text: "风从东边吹过来", Range: original, Locator: "epubcfi(/6/2!/4/2/1:0)"}}}
	for _, k := range []readingstate.Key{old, other} {
		if _, err := s.SaveNote(ctx, k, readingstate.Item{Title: "标题"}, data); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.PreviousNotes(ctx, current); err != nil || len(got) != 1 || got[0] != old {
		t.Fatal(got, err)
	}
	rows, err := s.NoteIndex(ctx, old)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	eval := func(context.Context, string) (any, error) {
		return `[{"index":0,"text":"风从东边吹过来","locator":"epubcfi(/6/4!/4/2/1:0)","range":"` + span + `"}]`, nil
	}
	absent := func(context.Context, string) (any, error) { return "[]", nil }
	if n, err := recoverAnnotations(ctx, s, absent, old, current, rows); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if n, err := recoverAnnotations(ctx, s, eval, other, current, rows); err == nil || n != 0 {
		t.Fatal("cross-library copy")
	}
	for _, want := range []int{1, 0} {
		if n, err := recoverAnnotations(ctx, s, eval, old, current, rows); err != nil || n != want {
			t.Fatal(n, err)
		}
	}
	for k, want := range map[readingstate.Key]string{old: original, current: span} {
		got, err := s.NoteIndex(ctx, k)
		if err != nil || len(got) != 1 || len(got[0].Marks) != 1 || got[0].Marks[0] != want || got[0].MarkColor != "green" || got[0].Preview != "私人笔记" {
			t.Fatal(got, err)
		}
	}
}

func TestReaderPreviousManualRelinkUsesFreshSelection(t *testing.T) {
	a := newTestApp(t)
	r := serviceReader(t, a)
	key := r.positionKey()
	old := key
	old.Fingerprint = "previous"
	const span = "epubcfi(/6/4!/4/2,/1:0,/1:8)"
	data := readingstate.NoteData{NoteVersion: 1, Scope: "selection", Body: "保留旧版的个人笔记", MarkStyle: "underline", MarkColor: "orange", Marks: []string{span}, Sources: []readingtext.Fragment{{Text: "旧的文字", Range: span, Locator: "epubcfi(/6/4!/4/2/1:0)"}}}
	if _, err := a.readers.store.SaveNote(t.Context(), old, readingstate.Item{Title: "旧版批注"}, data); err != nil {
		t.Fatal(err)
	}
	r.showNotes()
	tt := ui.NewTester(r.view, 980, 720)
	tt.Frame()
	clickBatch(t, tt, locales.ReaderOldNotes())
	clickBatch(t, tt, "旧版批注")
	if !tt.HasText(data.Body) || len(r.commands) > 0 {
		t.Fatal(tt.Texts())
	}
	r.backInSidebar()
	r.backInSidebar()
	const newSpan = "epubcfi(/6/6!/4/2,/1:0,/1:5)"
	r.newNote(readingstate.NoteData{NoteVersion: 1, Scope: "selection", Sources: []readingtext.Fragment{{Text: "修改后的文字", Range: newSpan, Locator: "epubcfi(/6/6!/4/2/1:0)"}}})
	tt.Frame()
	clickBatch(t, tt, locales.ReaderOldNotes())
	clickBatch(t, tt, "旧版批注")
	clickBatch(t, tt, locales.ReaderRelink())
	if r.notes.draft == nil || r.notes.draft.data.Body != data.Body || len(r.notes.items) != 0 {
		t.Fatal("missing draft or prematurely saved", tt.Texts())
	}
	clickBatch(t, tt, locales.ReadingCommitNote())
	rows, err := a.readers.store.NoteIndex(t.Context(), key)
	if err != nil || len(rows) != 1 || len(rows[0].Marks) != 1 || rows[0].Marks[0] != newSpan || rows[0].MarkColor != "orange" {
		t.Fatal(rows, err)
	}
}
