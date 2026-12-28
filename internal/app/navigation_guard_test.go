package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/batch"
	"dalibre/internal/bookconvert"
	"dalibre/internal/calibre"
	"dalibre/internal/settings"
)

func TestLibraryShortcutsRespectDialogs(t *testing.T) {
	a := newTestApp(t)
	id := bookID(t, a, "Dune")
	a.curID = id
	a.chosen.Add(id)
	a.openExport([]int64{id})
	view := ui.NewTester(a.View, 1280, 840)
	view.Frame()
	for _, key := range []ui.Key{ui.KeyComma, ui.KeyI} {
		view.Key(ui.Cmd, key)
		view.Frame()
	}
	view.Key(0, ui.KeyDelete)
	view.Frame()
	view.DropFiles(270, 640, writeTemp(t, "Hidden import.epub", "test"))
	view.Frame()
	if len(a.imports) != 0 || a.page == pageBatch || a.batch.active != nil {
		t.Fatal("dropping a file through the export dialog imported it")
	}
	if !a.anyDialog() || a.canChooseImport() || a.ex == nil || !a.ex.open || a.editOpen || a.settingsOpen || a.deleteOpen {
		t.Fatal("export did not isolate library shortcuts")
	}
	a.ex = nil
	view.Frame()
	view.Key(ui.Cmd, ui.KeyComma)
	view.Frame()
	if !a.settingsOpen {
		t.Fatal("settings shortcut did not resume after closing export")
	}
}

func TestActionBooksPreserveOrderAndRejectMissingTargets(t *testing.T) {
	a := newTestApp(t)
	dune, other := bookID(t, a, "Dune"), bookID(t, a, "Invisible Cities")
	books := a.booksForAction([]int64{other, dune, other})
	if len(books) != 2 || books[0].ID != other || books[1].ID != dune {
		t.Fatalf("duplicate or reordered targets: %v", books)
	}
	if got := a.booksForAction([]int64{dune, -1}); len(got) != 0 || len(a.toasts) == 0 {
		t.Fatal("silently accepted an incomplete list")
	}
}

func TestExportIgnoresEarlierRequestForSameBooks(t *testing.T) {
	a := newTestApp(t)
	id := bookID(t, a, "Dune")
	var posts []func()
	a.post = func(fn func()) { posts = append(posts, fn) }
	a.openExport([]int64{id})
	a.ex.open = false
	a.openExport([]int64{id})
	if len(posts) != 2 {
		t.Fatal("expected two independent previews")
	}
	posts[1]()
	a.ex.on[0] = false
	posts[0]()
	if a.ex.on[0] {
		t.Fatal("previous dialog reset the new selection")
	}
	a.ex.folder = t.TempDir()
	a.startExport()
	if a.ex == nil || a.busy != "" {
		t.Fatal("an empty format selection started an export")
	}
}

func TestSwitchLibraryInvalidatesBookFileDialogs(t *testing.T) {
	a := newTestApp(t)
	root := filepath.Join(t.TempDir(), "other")
	lib, err := calibre.Create(root)
	if err != nil {
		t.Fatal(err)
	}
	lib.Close()
	id := bookID(t, a, "Dune")
	a.openExport([]int64{id})
	a.openLibrary(root)
	if a.ex != nil || a.anyDialog() {
		t.Fatal("previous library export dialog survived switching")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := &conversionSession{lib: a.lib, book: id, loadWorkspace: cancel}
	s.form.open = true
	a.conversion = s
	a.openLibrary(root)
	if a.conversion != nil || ctx.Err() == nil {
		t.Fatal("conversion preview continued after its library was closed")
	}
	local := &conversionSession{local: "sample.epub"}
	local.form.open = true
	a.conversion = local
	a.openLibrary(root)
	if a.conversion != local {
		t.Fatal("an independent local conversion was discarded")
	}
}

func TestConversionRejectsReusedBookID(t *testing.T) {
	a := newTestApp(t)
	s := &conversionSession{lib: a.lib, book: bookID(t, a, "Dune"), expectedUUID: "different-book"}
	if _, err := a.beginConversionActivity(s, "EPUB", "PDF", "desktop", bookconvert.Request{}); !errors.Is(err, calibre.ErrBookChanged) {
		t.Fatalf("wrong book passed the conversion check: %v", err)
	}
}

func TestDetailFailureCanRetryWithoutReload(t *testing.T) {
	a := newTestApp(t)
	id := bookID(t, a, "Dune")
	a.curID = id
	a.detailsReq[id] = calibre.ErrBookChanged
	view := ui.NewTester(a.View, 1440, 940)
	view.Frame()
	if a.details[id] != nil || !view.HasText(locales.CommonRetry()) {
		t.Fatal("failure was silently retried or no retry was offered")
	}
	clickBatch(t, view, locales.CommonRetry())
	view.Frame()
	if a.details[id] == nil || view.HasText(locales.CommonRetry()) {
		t.Fatal("retry did not restore format details")
	}
}

func TestBatchDetailsDistinguishPendingAndFailedFromEmpty(t *testing.T) {
	a := newTestApp(t)
	id := bookID(t, a, "Dune")
	a.page = pageBatch
	a.batch.active = &batch.Batch{Items: []batch.Item{{ID: "item", State: batch.Added, Book: batch.Ref(a.byID[id])}}}
	a.openBatchMetadata()
	a.batch.filter = "isbn"
	a.batch.presence = &batchPresence{active: a.batch.active}
	view := ui.NewTester(a.View, 1280, 840)
	view.Frame()
	if view.HasText(locales.BatchNoPending()) || view.HasText(locales.CommonRetry()) {
		t.Fatal("pending details appeared empty or failed")
	}
	a.batch.presence.err = calibre.ErrBookChanged
	view.Frame()
	if view.HasText(locales.BatchNoPending()) || !view.HasText(locales.CommonRetry()) {
		t.Fatal("failed details appeared empty")
	}
	clickBatch(t, view, locales.CommonRetry())
	view.Frame()
	if !view.HasText("Dune") || view.HasText(locales.CommonRetry()) {
		t.Fatal("retried item did not reappear in missing ISBN filter")
	}
}

func TestBatchSwitchCancelsPendingPresence(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	v := batchView{active: &batch.Batch{}, history: make([]batch.Summary, 2), presence: &batchPresence{cancel: cancel}}
	next := &batch.Batch{}
	v.switchBatch(next, batchMetadata)
	if ctx.Err() == nil || v.presence != nil || v.active != next || v.mode != batchMetadata || len(v.history) != 2 {
		t.Fatal("switching batches did not release the old query and retain history")
	}
}

func TestBatchPresenceSharedAndInvalidatedOnReload(t *testing.T) {
	a := newTestApp(t)
	book := a.byID[bookID(t, a, "Dune")]
	item := batch.Item{ID: "item", State: batch.Added, Book: batch.Ref(book)}
	a.batch.active = &batch.Batch{Items: []batch.Item{item}}
	a.batch.filter = "isbn"
	var jobs []func()
	a.run = func(work func()) { jobs = append(jobs, work) }
	a.showBatchMetadataItem(&item)
	first := a.batch.presence
	a.batch.filter = "description"
	a.showBatchMetadataItem(&item)
	if len(jobs) != 1 || len(a.detailsReq) != 0 {
		t.Fatal("filters did not share a single presence query")
	}
	a.reload(nil)
	jobs[1]()
	a.showBatchMetadataItem(&item)
	if a.batch.presence == first || len(jobs) != 3 {
		t.Fatal("old batch data survived a reload")
	}
	jobs[0]()
	if a.batch.presence.err != nil || a.batch.presence.books != nil {
		t.Fatal("a stale read updated the new snapshot")
	}
	jobs[2]()
	if !a.showBatchMetadataItem(&item) || len(a.details) != 0 {
		t.Fatal("filter failed or fetched full metadata")
	}
	item.Book.UUID = "another-book"
	if a.showBatchMetadataItem(&item) {
		t.Fatal("a reused book ID matched the wrong batch")
	}
}

func TestWebDAVSettingsAndBackupGuards(t *testing.T) {
	a := newTestApp(t)
	a.openSettings(sectionDAV)
	e := &a.readers.dav
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e.cancel, e.password, e.verified = cancel, "draft", true
	a.openSettings(sectionLibrary)
	if ctx.Err() == nil || e.password != "" || e.verified {
		t.Fatal("leaving WebDAV retained an unsaved password or active check")
	}
	e.session, e.sessionSecret = settings.ReadingService{Enabled: true}, "active"
	a.closeSettings()
	if !a.connection(sectionDAV).Enabled || e.sessionSecret != "active" {
		t.Fatal("closing settings disconnected the active session")
	}
	ids := []int64{bookID(t, a, "Dune")}
	a.batch.loading = true
	if a.canOpenCloud(ids, false) || a.canOpenCloud(nil, true) {
		t.Fatal("backup or restore enabled during batch loading")
	}
	a.batch.loading = false
	a.page = pageDevice
	if a.canOpenCloud(ids, false) || !a.canOpenCloud(nil, true) {
		t.Fatal("backup targeted a device selection or restore required a library selection")
	}
}

func TestReaderSyncUnavailableAndCancelled(t *testing.T) {
	a := newTestApp(t)
	r := serviceReader(t, a)
	a.readers.dav.session = settings.ReadingService{Enabled: true}
	r.toggleTools(sectionDAV)
	r.book.UUID = ""
	view := ui.NewTester(r.view, 950, 740)
	view.SetLocale("zh-Hans")
	view.Frame()
	if !view.HasText(locales.ReadingNoBookID()) || view.HasText(locales.ReadingSyncNow()) {
		t.Fatal("offered sync without a stable ID")
	}
	r.book.UUID, r.state.Status = "stable", ""
	r.syncPosition(syncCompare)
	if r.tools.message != locales.ReadingSyncNotReady() {
		t.Fatal("sync did not explain why the reader is unavailable")
	}
	r.state.Status = readerReady
	job := r.startTool()
	r.stopSync()
	job.post(true, func(*readerTools) { t.Fatal("late sync completed after stop") })
	if job.ctx.Err() == nil || r.tools.message != locales.ReadingSyncStopped() || r.tools.bad {
		t.Fatal("sync cancellation was not acknowledged")
	}
}

func TestModalGuardsFollowVisibleDialogs(t *testing.T) {
	a := newTestApp(t)
	a.tl.dialog = "missing"
	a.au.dialog = true
	if a.anyDialog() || !a.canChooseImport() {
		t.Fatal("stale dialog flags blocked library")
	}
	a.tl.jobs = map[string]*toolJob{"missing": {}}
	if !a.anyDialog() {
		t.Fatal("installation dialog not recognized")
	}
	a.tl.dialog = ""
	a.au.status, a.au.release = auAvailable, &appRelease{}
	if !a.anyDialog() {
		t.Fatal("update dialog not recognized")
	}
	a.au.dialog, a.pluginsOpen = false, true
	if !a.anyDialog() {
		t.Fatal("plugin manager not recognized")
	}
	a.pluginsOpen, a.busy = false, "working"
	if a.canChooseImport() {
		t.Fatal("an import picker could be opened during a job")
	}
}

func TestLibraryAndDeviceSelectionOnlyTargetsVisibleBooks(t *testing.T) {
	a := newTestApp(t)
	id := bookID(t, a, "Dune")
	a.curID = id
	a.chosen.Add(id)
	a.syncCur(a.visible())
	v := &deviceView{books: a.books, byID: a.byID, curID: id}
	v.chosen.Add(id)
	a.query.Search, v.query.Search = "no such book", "no such book"
	if a.current() != nil || len(a.selectedIDs()) != 0 || len(v.selectedIDs()) != 0 {
		t.Fatal("empty search retained an actionable book")
	}
	view := ui.NewTester(a.View, 1280, 840)
	view.Frame()
	view.Key(0, ui.KeyDelete)
	view.Frame()
	if a.deleteOpen || a.detailShown() {
		t.Fatal("empty result allowed a hidden book to be deleted or shown")
	}
	other := bookID(t, a, "Invisible Cities")
	a.query.Search, v.query.Search = "Invisible Cities", "Invisible Cities"
	a.curID, v.curID = id, id
	for _, selection := range []*ui.Selection[int64]{&a.chosen, &v.chosen} {
		selection.Add(id)
		selection.Add(other)
	}
	if !slices.Equal(a.selectedIDs(), []int64{other}) || !slices.Equal(v.selectedIDs(), []int64{other}) {
		t.Fatal("selection lost a visible book or retained a hidden one")
	}
	if a.chosen.Has(id) || v.chosen.Has(id) {
		t.Fatal("hidden selection would reappear when clearing the filter")
	}
	if a.current() != a.byID[other] {
		t.Fatal("keyboard target does not match the remaining book")
	}
}
