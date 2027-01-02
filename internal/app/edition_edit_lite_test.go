//go:build editioncheck && lite

package app

import (
	"os"
	"testing"

	"dalibre/internal/readingstate"
)

func TestEditionLiteEdit(t *testing.T) {
	profile := os.Getenv("CALIBRENO_TEST_PROFILE")
	if profile == "" {
		t.Skip("launched by TestEditionRoundTrip")
	}
	a := openWorkflowApp(t, profile, "")
	if !a.settings.Assistant.Enabled || a.settings.MCP.Token != "fixture" || a.connection(sectionAI).Enabled {
		t.Fatal("invalid Lite state")
	}
	a.secrets = forbiddenSecrets{t}
	r := workflowReader(t, a, a.books[0])
	r.loadBookmarks()
	p, ok, err := a.readers.store.Load(r.positionKey())
	if err != nil || !ok || len(r.bookmarks.items) != 1 || r.bookmarks.items[0].Position != p {
		t.Fatal("missing original progress or bookmark", err)
	}
	r.showNotes()
	if len(r.notes.items) != 1 {
		t.Fatal("missing note")
	}
	r.openNote(r.notes.items[0].Item)
	b := r.notes.opened
	if b == nil || b.data.Answer != "渡口 [1]" || b.data.Sources[0].Text != "渡口" {
		t.Fatal("unreadable original answer")
	}
	r.editNote(*b)
	r.notes.draft.data.Body = "Lite 编辑"
	r.saveNote()
	if r.notes.editing() {
		t.Fatal("could not save", r.tools.message)
	}
	r.state.Locator = "epubcfi(/6/4)"
	r.toggleBookmark()
	if err := a.readers.store.Save(r.positionKey(), readingstate.Position{Locator: r.state.Locator, Fraction: 0.5}); err != nil {
		t.Fatal(err)
	}
	if a.settings.ReaderSidebarWidth != 388 || a.settings.ReaderPageMode != "double" || !a.updatePrefs().Manual || a.updatePrefs().Skipped != "0.9.2" {
		t.Fatal("Lite did not receive the shared layout and independent update channel")
	}
	a.updatePrefs().Skipped = "0.9.3"
	a.settings.ReaderSidebarWidth = 420
	a.settings.ReaderPageMode = "scroll"
	a.settings.ReaderContentsHidden = true
	if err := a.settings.Save(); err != nil {
		t.Fatal(err)
	}
}
