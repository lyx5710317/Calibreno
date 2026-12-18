package app

import (
	"runtime"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/settings"
)

func TestGetBooksAppearsAfterAddingOPDS(t *testing.T) {
	a := newTestApp(t)
	a.secrets = memorySecrets{}
	a.settings.GetBooksSource = "dalibre.gutenberg"
	srv := remoteCatalog(t)
	tt := ui.NewTester(a.View, 1440, 900)
	tt.Frame()
	if tt.HasText(locales.CommonGetBooks()) {
		t.Fatalf("Get books is visible before any OPDS catalog is configured: %q", tt.Texts())
	}
	if err := tt.Click(locales.CatalogAdd()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.catEdit.open || !tt.HasText(locales.SettingsAddCatalogTitle()) {
		t.Fatalf("catalog sheet did not open: %q", tt.Texts())
	}
	a.catEdit.url = srv.URL + "/opds"
	a.catEdit.user, a.catEdit.password = "randy", "secret"
	a.checkCatalogSheet()
	tt.Frame()
	if err := tt.Click(locales.SettingsAddCatalogSubmit()); err != nil {
		t.Fatal(err)
	}
	a.settingsOpen = false
	tt.Frame()
	if err := tt.Click(locales.CommonGetBooks()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	cats := a.settings.OPDS.Catalogs
	if len(cats) != 1 || a.gb.source != catalogPrefix+cats[0].ID {
		t.Fatalf("new catalog not active: %v, selected %q", cats, a.gb.source)
	}
	a.gb.text = "earthsea"
	a.gbSearch()
	tt.Frame()
	if !tt.HasText("A Wizard of Earthsea") {
		t.Fatalf("catalog search result missing: %q", tt.Texts())
	}
	if err := tt.Click(locales.GetBooksSourceLabel("Remote")); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem(locales.GetBooksAddOPDS()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.catEdit.open {
		t.Fatal("the OPDS picker no longer opens catalog setup")
	}
}

func TestGetBooksSelectionAndScope(t *testing.T) {
	a := newTestApp(t)
	const id = "remote"
	a.secrets = memorySecrets{catalogSecret(id): "secret"}
	a.settings.OPDS.Catalogs = []*settings.Catalog{{ID: id, Name: "Remote", URL: remoteCatalog(t).URL + "/opds", Username: "randy", LocalNetwork: true}}
	a.loadCatalogs()
	view := ui.NewTester(a.View, 1440, 900)
	view.Frame()
	clickBatch(t, view, "Dune")
	local := a.selectedIDs()
	if len(local) != 1 {
		t.Fatal("missing local selection")
	}
	clickBatch(t, view, locales.BatchInbox())
	view.Key(ui.Cmd, ui.KeyI)
	view.Frame()
	if a.editOpen || a.current() != nil || len(a.selectedIDs()) != 0 {
		t.Fatal("library selection leaked into batch")
	}
	a.openCatalog(id)
	view.Frame()
	view.Key(ui.Cmd, ui.KeyF)
	view.Type("emma")
	view.Frame()
	if a.cp.text != "emma" || a.query.Search != "" {
		t.Fatal("catalog search shortcut missed its field")
	}
	a.readers.dav.session = settings.ReadingService{Enabled: true, Endpoint: "https://example.invalid"}
	a.openSettings(sectionDAV)
	view.Frame()
	if view.HasText(locales.CloudSelection(a.lib.Root, 1)) {
		t.Fatal("catalog exposed local selection")
	}
	a.openCloud(local, false)
	if a.cloud != nil {
		t.Fatal("hidden library books available for backup")
	}
	a.settingsOpen = false
	a.openGetBooks()
	view.Frame()
	view.Key(ui.Cmd, ui.KeyK)
	view.Type("earthsea")
	view.Key(0, ui.KeyEnter)
	view.Frame()
	clickBatch(t, view, "A Wizard of Earthsea")
	if a.gb.selected == nil {
		t.Fatal("missing selected book")
	}
	old := *a.gb.selected
	p := a.catalogByID(id)
	a.gb.text = "emma"
	a.gbSearch()
	view.Frame()
	if a.gb.selected != nil || !view.HasText("Emma") || view.HasText(old.result.Title) {
		t.Fatal("previous result survived a search")
	}
	a.getBook(p, old.result, "EPUB")
	if len(a.downloads) != 0 {
		t.Fatal("queued stale result")
	}
	clickBatch(t, view, "Emma")
	a.gbSetSource(allSources)
	if a.gb.selected != nil {
		t.Fatal("selection survived changing sources")
	}
	a.settings.OPDS.NotInGetBooks = true
	a.setPlugins(a.plugins)
	view.Frame()
	if !view.HasText(locales.GetBooksEnableCatalogs()) || view.HasText(locales.GetBooksNoSourcesBody()) {
		t.Fatal("hidden catalogs mistaken for missing catalogs")
	}
	shot(t, view, "opds-disabled")
	clickBatch(t, view, locales.CatalogSettingsTooltip())
	if !a.settingsOpen || a.section != sectionOPDS {
		t.Fatal("OPDS settings unavailable", a.settingsOpen, a.section, view.Texts())
	}
	clickBatch(t, view, locales.SettingsSearchCatalogsCheckbox())
	if len(a.sources()) != 1 {
		t.Fatal("catalog not restored")
	}
}

func TestPlatformShortcutHints(t *testing.T) {
	a := newTestApp(t)
	a.openSettings(sectionGeneral)
	view := ui.NewTester(a.View, 1440, 900)
	view.Frame()
	want := "Ctrl+Alt+I"
	if runtime.GOOS == "darwin" {
		want = "⌘⌥I"
	}
	if !strings.Contains(strings.Join(view.Texts(), " "), want) {
		t.Fatal("incorrect shortcut hint", view.Texts())
	}
}
