//go:build !lite

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

func TestReadingWorkflowDeleteAndRestoreLocalCopy(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "settings.json")
	library := workflowLibrary(t)
	a := openWorkflowApp(t, profile, library)
	a.importFiles([]string{sampleEPUB(t, t.TempDir(), importSample{title: "渡口", author: "佚名"})})
	r := workflowReader(t, a, a.books[0])
	key := r.positionKey()
	const loc = "epubcfi(/6/2!/4/2:0)"
	const mark = "epubcfi(/6/2!/4,/2:0,/2:2)"
	src := readingtext.Fragment{Text: "渡口", Locator: loc, Range: mark, Chapter: "第一章"}
	r.toggleTools(sectionAI)
	r.tools.bound = key
	r.tools.addReply(readingai.Preview{Mode: readingai.Ask, Question: "在哪里？"}, readingai.Answer{Text: "渡口 [1]", Context: []readingai.Fragment{src}})
	r.saveAssistantItem(readingstate.Conversation)
	chat := r.tools.item
	if chat.ID == "" {
		t.Fatal(r.tools.message)
	}
	r.noteFromAnswer(r.tools.thread.Turns[0])
	if r.notes.draft == nil {
		t.Fatal("missing draft")
	}
	r.notes.draft.checked[0] = true
	r.notes.draft.data.Body = "编辑后的正文"
	r.notes.draft.data.Thoughts = "自己的理解"
	r.saveNote()
	r.state.Locator = loc
	r.toggleBookmark()
	if len(r.bookmarks.items) != 1 || len(r.notes.items) != 1 {
		t.Fatal("missing reading data")
	}
	bookmark, note := r.bookmarks.items[0], r.notes.items[0].Item
	if err := a.readers.store.Save(key, bookmark.Position); err != nil {
		t.Fatal(err)
	}
	closeWorkflowApp(a)
	// Make a cold copy. Never copy a live database or overwrite the original.
	db := filepath.Join("calibreno", "reading-positions.db")
	copyBytes, err := os.ReadFile(filepath.Join(filepath.Dir(profile), db))
	if err != nil {
		t.Fatal(err)
	}
	recovered := t.TempDir()
	path := filepath.Join(recovered, db)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, copyBytes, 0600); err != nil {
		t.Fatal(err)
	}
	a = openWorkflowApp(t, profile, library)
	r = workflowReader(t, a, a.books[0])
	r.toggleTools(sectionAI)
	r.browseAssistant(readingstate.Conversation)
	r.removeAssistant(chat)
	if r.tools.bad || len(r.tools.entries) != 0 {
		t.Fatal("could not delete chat", r.tools.message)
	}
	closeWorkflowApp(a)
	for _, p := range []string{profile, filepath.Join(recovered, "settings.json")} {
		a = openWorkflowApp(t, p, library)
		r = workflowReader(t, a, a.books[0])
		if r.positionKey() != key {
			t.Fatal("reopened wrong book")
		}
		r.markUpdates = make(chan string, 1)
		r.commands = make(chan string, 1)
		r.toggleTools(sectionAI)
		r.browseAssistant(readingstate.Conversation)
		if p == profile {
			if r.tools.bad || len(r.tools.entries) != 0 {
				t.Fatal("deleted chat reappeared")
			}
		} else {
			if len(r.tools.entries) != 1 || r.tools.entries[0] != chat {
				t.Fatal("backup lost chat")
			}
			r.openAssistantItem(chat)
			if len(r.tools.thread.Turns) != 1 || r.tools.thread.Turns[0].Sources[0] != src {
				t.Fatal("lost original sources")
			}
		}
		r.showNotes()
		if len(r.notes.items) != 1 || r.notes.items[0].Item != note || len(r.markUpdates) != 1 || !strings.Contains(<-r.markUpdates, mark) {
			t.Fatal("missing note or underline")
		}
		r.openNote(note)
		if r.notes.opened == nil {
			t.Fatal("missing note detail", r.tools.message)
		}
		n := r.notes.opened.data
		if n.Body != "编辑后的正文" || n.Thoughts != "自己的理解" || n.Answer != "渡口 [1]" || n.Sources[0] != src {
			t.Fatal("note changed after restart")
		}
		r.visitNoteSource(n.Sources[0])
		if len(r.commands) != 1 || !strings.Contains(<-r.commands, loc) {
			t.Fatal("note cannot locate text")
		}
		r.loadBookmarks()
		if len(r.bookmarks.items) != 1 || r.bookmarks.items[0] != bookmark {
			t.Fatal("bookmark changed")
		}
		if pos, ok, err := a.readers.store.Load(key); err != nil || !ok || pos != bookmark.Position {
			t.Fatal("lost progress", err)
		}
		closeWorkflowApp(a)
	}
}
