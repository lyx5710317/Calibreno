//go:build editioncheck && !lite

package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
	"dalibre/internal/settings"
)

// Run with go test -tags=editioncheck -count=1 -run '^TestEditionRoundTrip$' ./internal/app.
// The other process must use the actual Lite build and a closed database.
func TestEditionRoundTrip(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "settings.json")
	library := workflowLibrary(t)
	a := openWorkflowApp(t, profile, library)
	a.importFiles([]string{sampleEPUB(t, t.TempDir(), importSample{title: "渡口", author: "佚名"})})
	r := workflowReader(t, a, a.books[0])
	const loc = "epubcfi(/6/2!/4/2:0)"
	src := readingtext.Fragment{Text: "渡口", Locator: loc, Range: "epubcfi(/6/2!/4,/2:0,/2:2)", Chapter: "第一章"}
	r.toggleTools(sectionAI)
	r.tools.bound = r.positionKey()
	r.tools.addReply(readingai.Preview{Mode: readingai.Ask, Question: "在哪里？"}, readingai.Answer{Text: "渡口 [1]", Context: []readingai.Fragment{src}})
	r.saveAssistantItem(readingstate.Conversation)
	chat := r.tools.item
	if chat.ID == "" {
		t.Fatal(r.tools.message)
	}
	r.noteFromAnswer(r.tools.thread.Turns[0])
	r.notes.draft.checked[0] = true
	r.saveNote()
	r.state.Locator = loc
	r.toggleBookmark()
	if len(r.notes.items) != 1 || len(r.bookmarks.items) != 1 {
		t.Fatal("missing initial material")
	}
	bookmark := r.bookmarks.items[0]
	if err := a.readers.store.Save(r.positionKey(), bookmark.Position); err != nil {
		t.Fatal(err)
	}
	original, err := a.readers.store.LoadItem(t.Context(), r.positionKey(), readingstate.Conversation, chat)
	if err != nil {
		t.Fatal(err)
	}
	a.settings.Library = library
	a.settings.Assistant = settings.ReadingService{Enabled: true, Endpoint: "https://example.invalid/v1", Model: "fixture", RequiresSecret: true, UsePDFAPI: true}
	a.settings.PDFAI = settings.PDFAI{BaseURL: "https://example.invalid/v1", Model: "vision", KeyID: "fixture"}
	a.settings.MCP = settings.MCP{On: true, ReadOnly: true, Token: "fixture"}
	a.settings.AIMemoryLibraries = map[string]bool{"fixture": true}
	a.settings.ReaderContentsHidden = false
	a.settings.ReaderSidebarWidth = 388
	a.settings.ReaderPageMode = "double"
	a.settings.AppUpdates = settings.AppUpdates{Beta: true, Skipped: "0.9.1"}
	a.settings.LiteUpdates = settings.AppUpdates{Manual: true, Skipped: "0.9.2"}
	if err := a.settings.Save(); err != nil {
		t.Fatal(err)
	}
	old := a.settings
	closeWorkflowApp(a)
	child := exec.CommandContext(t.Context(), "go", "test", "-tags=lite,editioncheck", "-count=1", "-run", "^TestEditionLiteEdit$", "-v", ".")
	child.Env = append(os.Environ(), "CALIBRENO_TEST_PROFILE="+profile)
	out, err := child.CombinedOutput()
	if err != nil {
		t.Fatalf("Lite: %v\n%s", err, out)
	}
	t.Log(string(out))
	a = openWorkflowApp(t, profile, library)
	if !a.settings.ReaderContentsHidden || a.settings.Assistant != old.Assistant || a.settings.PDFAI != old.PDFAI || a.settings.MCP != old.MCP || !a.settings.AIMemoryLibraries["fixture"] || !a.connection(sectionAI).Enabled {
		t.Fatal("unexpected settings after switching editions")
	}
	if a.settings.AppUpdates != old.AppUpdates || a.settings.LiteUpdates.Skipped != "0.9.3" || !a.settings.LiteUpdates.Manual || a.settings.ReaderSidebarWidth != 420 || a.settings.ReaderPageMode != "scroll" {
		t.Fatal("shared layout or isolated update channel changed")
	}
	r = workflowReader(t, a, a.books[0])
	saved, err := a.readers.store.LoadItem(t.Context(), r.positionKey(), readingstate.Conversation, chat)
	if err != nil || string(saved) != string(original) {
		t.Fatal("conversation changed", err)
	}
	r.toggleTools(sectionAI)
	r.browseAssistant(readingstate.Conversation)
	if len(r.tools.entries) != 1 || r.tools.entries[0] != chat {
		t.Fatal("history changed")
	}
	r.openAssistantItem(chat)
	if len(r.tools.thread.Turns) != 1 || r.tools.thread.Turns[0].Sources[0] != src {
		t.Fatal("conversation no longer opens")
	}
	r.showNotes()
	if len(r.notes.items) != 1 {
		t.Fatal("note missing")
	}
	r.openNote(r.notes.items[0].Item)
	if r.notes.opened == nil {
		t.Fatal("note does not open")
	}
	n := r.notes.opened.data
	if n.Body != "Lite 编辑" || n.Answer != "渡口 [1]" || n.Sources[0] != src || len(n.Marks) != 1 || n.Marks[0] != src.Range {
		t.Fatal("note changed")
	}
	r.loadBookmarks()
	if len(r.bookmarks.items) != 2 {
		t.Fatal("missing bookmark")
	}
	if p, ok, err := a.readers.store.Load(r.positionKey()); err != nil || !ok || p.Locator != "epubcfi(/6/4)" {
		t.Fatal("missing progress", err)
	}
}
