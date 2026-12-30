//go:build lite

package app

import (
	"context"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/settings"
)

type forbiddenSecrets struct{ t *testing.T }

func (s forbiddenSecrets) Get(string) (string, error) { s.t.Fatal("credential read"); return "", nil }
func (s forbiddenSecrets) Delete(string) error        { s.t.Fatal("credential deletion"); return nil }
func (s forbiddenSecrets) Set(string, string) error   { s.t.Fatal("credential write"); return nil }

func TestLiteServiceBoundary(t *testing.T) {
	a := newTestApp(t)
	a.secrets = forbiddenSecrets{t}
	saved := settings.ReadingService{Enabled: true, Endpoint: "https://example.invalid/v1", Model: "fixture", RequiresSecret: true}
	a.settings.Assistant = saved
	a.settings.PDFAI = settings.PDFAI{BaseURL: saved.Endpoint, Model: "vision", UseAssistant: true}
	a.settings.MCP = settings.MCP{On: true, Token: "fixture"}
	a.applyMCP()
	a.readers.ai.session = saved
	a.probeReading(sectionAI)
	a.disconnectReading(sectionAI)
	a.networkCheck(sectionAI)
	if a.connection(sectionAI).Enabled || a.settings.Assistant != saved || a.settings.MCP.Token != "fixture" {
		t.Fatal("saved configuration was activated or removed")
	}
	if _, _, err := (serviceAccess{kind: sectionAI, config: saved, store: a.secrets}).credentials(); err == nil {
		t.Fatal("assistant credentials available")
	}
	if _, err := a.pdfAccess().key(); err == nil {
		t.Fatal("PDF credentials available")
	}
	a.openSettings(sectionDAV)
	for _, s := range []settingsSection{sectionAI, sectionPDFAI, sectionMCP, sectionAIMemory} {
		a.openSettings(s)
		if a.section != sectionDAV {
			t.Fatal("disabled page opened", s)
		}
	}
	for _, entry := range sections {
		if !entry.section.available() {
			t.Fatal("disabled settings entry", entry.id)
		}
	}
	a.openSettings(sectionDiagnostics)
	v := ui.NewTester(a.View, 1320, 840)
	v.Frame()
	if v.HasText(locales.DiagTestAi()) || !v.HasText(locales.DiagTestDav()) || strings.Contains(a.diagnostics.report(), locales.ReadingAssistant()) {
		t.Fatal("wrong diagnostics", v.Texts())
	}
}

func TestLiteSidebarAndSelection(t *testing.T) {
	a := newTestApp(t)
	r := serviceReader(t, a)
	r.state.Locator = "epubcfi(/6/2)"
	r.evaluate = func(ctx context.Context, s string) (any, error) {
		if strings.Contains(s, "takeSelection(") {
			return `{"chapter":"渡口","text":"船夫望向对岸的灯火。","locator":"epubcfi(/6/4)","range":"epubcfi(/6/4!/4,/2:1,/2:10)","part":0,"parts":1}`, nil
		}
		return "渡口", nil
	}
	r.lastTab = sectionAI
	r.toggleSidebar()
	r.toggleTools(sectionAI)
	v := ui.NewTester(r.view, 1320, 850)
	v.SetLocale("zh-Hans")
	v.Frame()
	if r.tools.panel != sectionNotes || v.HasText(locales.ReadingAiTab()) || v.HasText(locales.ReadingAiNotes()) || !v.HasText(locales.ReadingBookmarks()) {
		t.Fatal(v.Texts())
	}
	sidebarShot(t, v, "lite-notes")
	r.annotateSelection(1)
	if !r.notes.editing() {
		t.Fatal(r.tools.message)
	}
	r.notes.draft.data.Body = "手写笔记"
	r.notes.draft.checked[0] = true
	r.saveNote()
	if r.notes.opened == nil || len(r.notes.items) != 1 || len(r.notes.items[0].Marks) != 1 {
		t.Fatal("annotation not saved", r.tools.message)
	}
	v.Frame()
	clickBatch(t, v, locales.ReadingBookmarks())
	clickBatch(t, v, locales.ReadingAddBookmark())
	if len(r.bookmarks.items) != 1 {
		t.Fatal("missing bookmark")
	}
	v.SetDark(true)
	v.Frame()
	sidebarShot(t, v, "lite-bookmarks-dark")
	clickBatch(t, v, locales.ReadingSidebar())
	clickBatch(t, v, locales.ReadingSidebar())
	if r.tools.panel != sectionBookmarks {
		t.Fatal("lost last tab")
	}
	clickBatch(t, v, locales.ReadingDav())
	if r.tools.panel != sectionDAV {
		t.Fatal("sync unreachable")
	}
}
