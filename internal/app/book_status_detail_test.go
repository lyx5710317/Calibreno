package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/calibre"
	"dalibre/internal/settings"
)

func TestDetailBookStatusPicker(t *testing.T) {
	a := newTestApp(t)
	a.settings.SetBookView(settings.BookViewGrid)
	a.settings.HideDetail = false
	const title, series = "Dune", "Status Test Series"
	id := bookID(t, a, title)
	metadata := a.byID[id].Metadata(nil)
	metadata.Series = series
	metadata.SeriesIndex = 1
	if err := a.lib.UpdateMetadata(id, metadata); err != nil {
		t.Fatal(err)
	}
	a.reload(nil)
	view := ui.NewTester(a.View, 1440, 900)
	if err := view.Click(title); err != nil {
		t.Fatal(err)
	}
	buttonLabel := func(value string) string { return locales.GetBooksLabelValue(locales.CommonBookStatus(), value) }
	heading, headingOK := view.Find(locales.DetailOverlineDetails())
	statusLabel, statusOK := view.Find(locales.CommonBookStatus())
	seriesValue, seriesOK := view.Find(series + " · 1")
	if !headingOK || !statusOK || !seriesOK || !(heading.Y < statusLabel.Y && statusLabel.Y < seriesValue.Y) {
		t.Fatalf("book status is not the first row under details: heading %v, status %v, series %v", heading, statusLabel, seriesValue)
	}
	button, ok := view.AccessByRole(ui.RoleMenuButton, buttonLabel(locales.BookStatusChoose()))
	if !ok {
		t.Fatal("unset book is missing its status chooser")
	}
	if button.Bounds.X != seriesValue.X {
		t.Fatalf("status picker and series value do not align: status %v, series %v", button.Bounds, seriesValue)
	}
	r := button.Bounds
	view.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	archived := locales.BookStatusArchived()
	option, ok := view.AccessByRole(ui.RoleMenuItemRadio, archived)
	if !ok {
		t.Fatal("status chooser did not open")
	}
	r = option.Bounds
	view.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	saved, err := a.lib.Book(id)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Status != calibre.BookStatusArchived || a.curID != id {
		t.Fatalf("status = %q, selected book = %d; want archived and book %d", saved.Status, a.curID, id)
	}
	if _, ok := view.AccessByRole(ui.RoleMenuButton, buttonLabel(archived)); !ok {
		t.Fatal("the detail pane did not display the saved status")
	}
	a.settings.HideDetail = true
	a.settings.SetBookView(settings.BookViewList)
	view.Frame()
	if _, ok := view.AccessByRole(ui.RoleMenuButton, buttonLabel(archived)); !ok {
		t.Fatal("the list did not display the status saved in the detail pane")
	}
}
