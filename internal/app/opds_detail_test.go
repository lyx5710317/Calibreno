package app

import (
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/internal/plugin"
	"dalibre/internal/settings"
)

func TestOPDSDetailShowsStatusInClientLanguage(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	const title, author, tag = "Le Petit Prince", "Antoine de Saint-Exupéry", "Édition originale"
	p := newCatalogSource(&settings.Catalog{ID: "test", Name: "Remote", URL: "https://example.test/opds"}, "", nil)
	a := &App{catalogs: []*plugin.Plugin{p}, gb: newGetBooks()}
	a.gb.selected = &resultRef{source: p.Manifest.ID, result: plugin.Result{
		ID: "urn:example:book:1", Title: title, Authors: []string{author}, Tags: []string{tag}, BookStatus: "read",
		Formats: []plugin.Format{{Format: "DOCX", URL: "https://example.test/book.docx"}},
	}}
	view := ui.NewTester(a.resultDetail, 540, 960)
	view.Frame()
	for _, want := range []string{title, author, "书籍状态", "已读", "标签", tag, "DOCX"} {
		if !view.HasText(want) {
			t.Fatalf("detail does not show %q: %v", want, view.Texts())
		}
	}
	if _, ok := view.AccessByRole(ui.RoleButton, tag); ok {
		t.Fatal("remote subject is presented as an interactive filter")
	}
}
