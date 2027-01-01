package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingstate"
)

func TestDocumentChapterNoteLocationOffline(t *testing.T) {
	r := serviceReader(t, newTestApp(t))
	n := readingstate.NoteData{NoteVersion: 1, Scope: "document", Question: "整理本章", Answer: "回答", Body: "回答",
		Preset: "annotate", Chapter: "下卷 › 第一章", Locator: "epubcfi(/6/4)", DocumentHref: "ch2"}
	item, err := r.a.readers.store.SaveNote(t.Context(), r.positionKey(), readingstate.Item{Title: "标注章节"}, n)
	if err != nil {
		t.Fatal(err)
	}
	r.selectTab(sectionNotes)
	r.openNote(item)
	v := ui.NewTester(r.view, 1150, 900)
	v.SetLocale("zh-Hans")
	v.Frame()
	if _, ok := v.Find(n.Chapter); !ok {
		t.Fatal("missing original chapter")
	}
	clickBatch(t, v, locales.ReadingLocate())
	select {
	case cmd := <-r.commands:
		if !strings.Contains(cmd, "visitNote(") || !strings.Contains(cmd, n.Locator) {
			t.Fatal(cmd)
		}
	default:
		t.Fatal("missing offline navigation")
	}
}
