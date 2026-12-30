//go:build !lite

package app

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingstate"
	"dalibre/internal/settings"
)

func TestQuickPromptLayout(t *testing.T) {
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected provider request") })
	path := filepath.Join(t.TempDir(), "preferences.json")
	r.a.settings = settings.Load(path)
	r.tools.question = "保留这段草稿"
	r.openPromptLayout()
	v.SetSize(1320, 850)
	v.Frame()
	if !v.HasText(locales.ReadingManageQuick()) || !slices.Equal(r.promptIDs(false), quickHome) || !slices.Equal(r.promptIDs(true), quickSelection) {
		t.Fatal("layout defaults")
	}
	shot(t, v, "quick-layout")
	clickBatch(t, v, locales.ReadingQuickDown()+" · "+promptLabel("chapter"))
	if ids := r.tools.layout.draft.Home; len(ids) != 6 || ids[1] != "chapter" {
		t.Fatalf("did not move chapter: %q", ids)
	}
	clickBatch(t, v, locales.ReadingBack())
	if r.tools.layout != nil || r.a.settings.PromptLayout.Home != nil || r.tools.question != "保留这段草稿" {
		t.Fatal("back changed settings or question")
	}
	r.openPromptLayout()
	v.Frame()
	clickBatch(t, v, locales.ReadingSelection())
	if !r.tools.layout.selection {
		t.Fatal("did not switch to selection")
	}
	r.editPromptLayout("points", 0)
	if r.tools.layout.message != locales.ReadingQuickLimit() {
		t.Fatal("accepted too many shortcuts")
	}
	v.Frame()
	clickBatch(t, v, promptLabel("summary"))
	if ids := r.tools.layout.draft.Selection; len(ids) != 3 {
		t.Fatalf("did not uncheck summary: %q", ids)
	}
	r.editPromptLayout("points", 0)
	r.editPromptLayout("points", -1)
	r.editPromptLayout("translate", -1)
	v.Frame()
	clickBatch(t, v, locales.CommonDone())
	if r.tools.layout != nil {
		t.Fatalf("save still open: %+v", r.tools.layout)
	}
	got := settings.Load(path).PromptLayout
	if got.Home != nil || !slices.Equal(got.Selection, []string{"translate", "explain", "points", "close"}) || r.tools.question != "保留这段草稿" {
		t.Fatalf("got %+v", got)
	}
	r.openPromptLayout()
	v.SetSize(660, 460)
	v.Frame()
	clickBatch(t, v, locales.ReadingSelection())
	clickBatch(t, v, locales.ReadingQuickReset())
	clickBatch(t, v, locales.CommonDone())
	if settings.Load(path).PromptLayout.Selection != nil {
		t.Fatal("reset did not restore recommendations")
	}
}

func TestQuickPromptCustom(t *testing.T) {
	r, _ := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("custom action sent a request") })
	item, err := r.a.readers.store.SaveItem(t.Context(), r.positionKey(), readingstate.Prompt, readingstate.Item{Title: "我的赏析"}, []byte(`"请赏析这段文字。"`))
	if err != nil {
		t.Fatal(err)
	}
	r.openPromptLayout()
	id := customQuickPrefix + item.ID
	r.editPromptLayout("book", 0)
	r.editPromptLayout(id, 0)
	r.savePromptLayout()
	if !slices.Contains(r.promptIDs(false), id) || r.quickLabel(id) != "我的赏析" {
		t.Fatal("custom shortcut not loaded")
	}
	r.tools.question = "另一个问题"
	if r.applyCustomQuick("chapter") || !r.applyCustomQuick(id) || r.tools.question != "请赏析这段文字。" || len(r.drafts) != 1 || r.drafts[0].question != "另一个问题" {
		t.Fatal("custom prompt overwrote a draft or failed to open")
	}
	if err := r.a.readers.store.DeleteItem(t.Context(), r.positionKey(), readingstate.Prompt, item); err != nil {
		t.Fatal(err)
	}
	r.invalidateQuickPrompts()
	if slices.Contains(r.promptIDs(false), id) {
		t.Fatal("deleted shortcut still available")
	}
}

func TestQuickPromptSaveFailure(t *testing.T) {
	r, _ := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected provider request") })
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	r.a.settings = settings.Load(filepath.Join(path, "settings.json"))
	r.openPromptLayout()
	r.editPromptLayout("chapter", 0)
	r.savePromptLayout()
	if r.a.settings.PromptLayout.Home != nil || r.tools.layout == nil || r.tools.layout.message != locales.ReadingQuickSaveError() || slices.Contains(r.tools.layout.draft.Home, "chapter") {
		t.Fatal("failed save should retain unsaved edits only")
	}
}

func TestQuickPromptTwoReaders(t *testing.T) {
	first, _ := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") })
	second := &bookReader{a: first.a, tools: readerTools{panel: sectionAI}}
	path := filepath.Join(t.TempDir(), "settings.json")
	first.a.settings = settings.Load(path)
	first.openPromptLayout()
	second.openPromptLayout()
	first.editPromptLayout("chapter", 1)
	second.tools.layout.selection = true
	for _, id := range quickSelection {
		second.editPromptLayout(id, 0)
	}
	first.savePromptLayout()
	second.savePromptLayout()
	saved := settings.Load(path).PromptLayout
	if len(saved.Home) != 6 || saved.Home[1] != "chapter" || saved.Selection == nil || len(saved.Selection) != 0 {
		t.Fatalf("independent edits collided: %#v", saved)
	}
	first.openPromptLayout()
	second.openPromptLayout()
	first.editPromptLayout("chapter", 0)
	second.editPromptLayout("book", 0)
	first.savePromptLayout()
	second.savePromptLayout()
	if second.tools.layout == nil || second.tools.layout.message == "" || slices.Contains(second.tools.layout.draft.Home, "book") {
		t.Fatal("conflict discarded the second editor's draft")
	}
	got := settings.Load(path).PromptLayout.Home
	if slices.Contains(got, "chapter") || !slices.Contains(got, "book") || !slices.Equal(got, first.a.settings.PromptLayout.Home) {
		t.Fatalf("stale editor overwrote home shortcuts: %q", got)
	}
}
