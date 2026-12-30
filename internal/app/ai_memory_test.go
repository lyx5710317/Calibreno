//go:build !lite

package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/aimemory"
	"dalibre/internal/calibre"
	"dalibre/internal/settings"
)

func TestAIMemorySettingsAndAgentAccess(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	a := newTestApp(t)
	t.Cleanup(a.ShutdownAIMemory)
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	a.settings = settings.Load(settingsPath)
	ctx := t.Context()
	host := mcpHost{a}
	libraryID, libraryRoot := a.libID, a.lib.Root
	if _, err := host.SearchAIMemory(ctx, libraryID, "", "", 10); err == nil {
		t.Fatal("agent can read AI memory before opt-in")
	}

	a.openSettings(sectionGeneral)
	view := ui.NewTester(a.View, 1440, 900)
	view.SetLocale("zh-Hans")
	view.Frame()
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatalf("click %q: %v; visible text %q", label, err, view.Texts())
		}
		view.Frame()
	}
	click(locales.SettingsAgentsMemory())
	click(locales.SettingsSectionAIMemory())
	if a.section != sectionAIMemory || !view.HasText(locales.AiMemoryConfirmedEmpty()) {
		t.Fatalf("AI memory settings pane did not open: %q", view.Texts())
	}
	toggleAccess := func(want bool) {
		t.Helper()
		access, ok := view.AccessByRole(ui.RoleSwitch, locales.AiMemoryAccess())
		if !ok || access.Checked == want {
			t.Fatalf("memory permission switch before toggle: %+v; want checked %v", access, !want)
		}
		b := access.Bounds
		view.ClickAt(b.X+b.W/2, b.Y+b.H/2)
		view.Advance(250 * time.Millisecond)
		access, ok = view.AccessByRole(ui.RoleSwitch, locales.AiMemoryAccess())
		if !ok || access.Checked != want {
			t.Fatalf("memory permission switch after toggle: %+v; want checked %v", access, want)
		}
	}
	click(locales.AiMemoryAdd())
	const manual = "优先使用简体中文书名"
	if a.aiMemoryView.draft == nil {
		t.Fatal("add did not open the memory editor")
	}
	checkHint := func(want string) ui.AccessInfo {
		t.Helper()
		field, ok := view.AccessByRole(ui.RoleTextField, locales.AiMemoryText())
		if !ok || field.Placeholder != want || field.Value != "" || a.aiMemoryView.draft.text != "" {
			t.Fatalf("empty memory field = %+v, want placeholder %q and an empty value", field, want)
		}
		save, ok := view.AccessByRole(ui.RoleButton, locales.CommonSave())
		if !ok || !save.Disabled {
			t.Fatal("a hint without any input enabled the save button")
		}
		return field
	}
	field := checkHint(locales.AiMemoryPreferencePlaceholder())
	for _, choice := range []struct{ label, hint string }{
		{locales.AiMemoryKindRule(), locales.AiMemoryRulePlaceholder()},
		{locales.AiMemoryKindDecision(), locales.AiMemoryDecisionPlaceholder()},
		{locales.AiMemoryKindPreference(), locales.AiMemoryPreferencePlaceholder()},
	} {
		trigger, ok := view.AccessByRole(ui.RolePopUpButton, locales.AiMemoryKind())
		if !ok {
			t.Fatal("memory type picker is missing")
		}
		b := trigger.Bounds
		view.ClickAt(b.X+b.W/2, b.Y+b.H/2)
		click(choice.label)
		field = checkHint(choice.hint)
	}
	b := field.Bounds
	view.ClickAt(b.X+b.W/2, b.Y+b.H/2)
	view.Type(manual)
	view.Key(ui.Cmd, ui.KeyA)
	view.Key(0, ui.KeyBackspace)
	checkHint(locales.AiMemoryPreferencePlaceholder())
	view.Type(manual)
	view.Frame()
	click(locales.CommonSave())
	if !view.HasText(manual) {
		t.Fatalf("manual memory missing from settings: %q", view.Texts())
	}

	toggleAccess(true)
	if !settings.Load(settingsPath).AIMemoryLibraries[libraryID] {
		t.Fatal("AI memory opt-in was not persisted")
	}
	const suggested = "用 ISBN 区分同名书的版本"
	suggestion, err := host.ProposeAIMemory(ctx, libraryID, aimemory.Rule, suggested)
	if err != nil || suggestion.Confirmed {
		t.Fatalf("proposal = %+v, %v; want a pending suggestion", suggestion, err)
	}
	view.Frame()
	if !view.HasText(suggested) || !view.HasText(locales.AiMemoryApprove()) {
		t.Fatalf("suggestion missing from settings: %q", view.Texts())
	}
	shot(t, view, "ai-memory-pending")
	got, err := host.SearchAIMemory(ctx, libraryID, "", "", 10)
	if err != nil || len(got) != 1 || got[0].Text != manual {
		t.Fatalf("recall before approval = %+v, %v; want only the manual memory", got, err)
	}
	click(locales.AiMemoryEdit())
	if a.aiMemoryView.draft == nil || a.aiMemoryView.draft.id != suggestion.ID {
		t.Fatal("editing did not load the pending suggestion")
	}
	const revised = "有 ISBN 时，用它区分同名书的版本"
	a.aiMemoryView.draft.text = revised
	view.Frame()
	click(locales.CommonSave())
	if !view.HasText(revised) {
		t.Fatalf("edited suggestion missing from settings: %q", view.Texts())
	}
	click(locales.AiMemoryApprove())
	got, err = host.SearchAIMemory(ctx, libraryID, "isbn 版本", aimemory.Rule, 10)
	if err != nil || len(got) != 1 || got[0].ID != suggestion.ID || got[0].Text != revised || !got[0].Confirmed {
		t.Fatalf("recall after approval = %+v, %v; want the confirmed suggestion", got, err)
	}
	shot(t, view, "ai-memory-settings")

	a.openAIMemoryEditor(&got[0])
	otherRoot := filepath.Join(t.TempDir(), "Other Library")
	other, err := calibre.Create(otherRoot)
	if err != nil {
		t.Fatal(err)
	}
	otherID := other.UUID()
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	a.openLibrary(otherRoot)
	if a.aiMemoryScope() != otherID || a.aiMemoryView.draft != nil || len(a.aiMemoryView.entries) != 0 {
		t.Fatal("switching libraries retained AI memory entries or an active draft")
	}
	if _, err := host.SearchAIMemory(ctx, libraryID, "", "", 10); err == nil {
		t.Fatal("agent can read a closed library's AI memory")
	}
	if _, err := host.ProposeAIMemory(ctx, otherID, aimemory.Rule, suggested); err == nil {
		t.Fatal("agent inherited permission to write suggestions for a different library")
	}
	a.openLibrary(libraryRoot)
	view.Frame()
	click(locales.AiMemoryDelete())
	if a.aiMemoryView.deleting != suggestion.ID || !view.HasText(locales.AiMemoryDeleteQuestion()) {
		t.Fatal("delete did not first ask for confirmation")
	}
	click(locales.AiMemoryDelete())
	got, err = host.SearchAIMemory(ctx, libraryID, "", "", 10)
	if err != nil || len(got) != 1 || got[0].Text != manual {
		t.Fatalf("recall after deletion = %+v, %v; want only the manual memory", got, err)
	}
	toggleAccess(false)
	if _, err := host.SearchAIMemory(ctx, libraryID, "", "", 10); err == nil || settings.Load(settingsPath).AIMemoryLibraries[libraryID] {
		t.Fatal("revoking access did not disable and persist the AI memory permission")
	}
}

func TestAIMemoryAccessPausesWhileLibrarySwitchWaits(t *testing.T) {
	a := newTestApp(t)
	t.Cleanup(a.ShutdownAIMemory)
	a.setAIMemoryAccess(true)
	host := mcpHost{a}
	id := a.libID
	assertAccess := func(allowed bool) {
		t.Helper()
		_, err := host.SearchAIMemory(t.Context(), id, "", "", 10)
		if (err == nil) != allowed {
			t.Fatalf("AI memory access allowed = %t, want %t (error: %v)", err == nil, allowed, err)
		}
	}
	assertAccess(true)

	var jobs []func()
	a.run = func(fn func()) { jobs = append(jobs, fn) }
	a.rateBook(a.books[0], 2)
	a.openLibrary(filepath.Join(t.TempDir(), "Missing Library"))
	if !a.libraryOpenWaiting || len(jobs) != 1 {
		t.Fatal("library switch did not wait for the rating save")
	}
	assertAccess(false)
	a.cancelOpen()
	assertAccess(true)
	for len(jobs) > 0 {
		next := jobs[0]
		jobs = jobs[1:]
		next()
	}
}
