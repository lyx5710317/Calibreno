package app

import (
	"fmt"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/batch"
	"dalibre/internal/calibre"
)

func TestLibraryOrganizeMetadata(t *testing.T) {
	a := newTestApp(t)
	a.batchStore.Close()
	a.batchStore = batch.NewStore(t.TempDir())
	id := bookID(t, a, "Dune")
	orig := a.byID[id]
	a.organizeBooks([]int64{id, id})
	b := a.batch.active
	if b == nil || len(b.Items) != 1 || b.Summary().Added != 0 || b.Summary().Existing != 1 || a.batch.mode != batchMetadata {
		t.Fatalf("organize: %+v", b)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Frame()
	if !tt.HasText(locales.LibraryOrganize()) || !tt.HasText(orig.Title) {
		t.Fatal(tt.Texts())
	}
	shot(t, tt, "library-organize")
	a.batch.mode = batchCommon
	a.batch.tags = "Classic, Classic, 收藏"
	a.batch.language = "fr"
	a.batch.publisher = "New Publisher"
	a.previewBatchCommon()
	if a.batch.mode != batchPreview || len(a.batch.preview) != 1 {
		t.Fatal(a.batch.mode, a.batch.preview)
	}
	for _, f := range a.batch.preview[0].fields {
		if f.selected != (f.key != "language") {
			t.Fatal("existing language must need approval", f)
		}
	}
	before, err := a.lib.Book(id)
	if err != nil || before.Publisher != "" || slices.Contains(before.Tags, "收藏") {
		t.Fatal("preview wrote changes", err)
	}
	a.applyBatchMetadata()
	updated, err := a.lib.Book(id)
	if err != nil || updated.Publisher != "New Publisher" || !slices.Contains(updated.Tags, "收藏") || !slices.Equal(updated.Languages, orig.Languages) || !slices.Equal(updated.Formats, orig.Formats) {
		t.Fatal(updated, err)
	}
	saved, err := a.batchStore.Load(b.Library, b.ID)
	if err != nil || saved.Summary().Pending() != 0 || saved.Summary().Enriched != 1 || saved.Summary().Added != 0 {
		t.Fatalf("saved batch: %+v, %v", saved, err)
	}
	entries, err := a.batchStore.ListRecovery(a.lib, b.ID)
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	if _, err := restoreBatchMetadataRecovery(a.batchStore, a.lib, entries[0], []string{"publisher", "tags"}); err != nil {
		t.Fatal(err)
	}
	restored, err := a.lib.Book(id)
	if err != nil || restored.Publisher != orig.Publisher || !slices.Equal(restored.Tags, orig.Tags) {
		t.Fatal(restored, err)
	}
}

func TestLibraryRepairSelectionAndStaleReport(t *testing.T) {
	a := newTestApp(t)
	id := a.books[0].ID
	report := &calibre.LibraryHealthReport{Issues: []calibre.LibraryHealthIssue{
		{BookID: id, Kind: calibre.LibraryHealthMissingAuthor},
		{BookID: id, Kind: calibre.LibraryHealthMissingCover},
		{BookID: a.books[1].ID, Kind: calibre.LibraryHealthNoFormats},
		{BookID: a.books[2].ID, Kind: calibre.LibraryHealthMissing},
	}}
	a.health = libraryHealthState{report: report, version: a.version, root: a.lib.Root}
	a.healthOpen = true
	if ids := a.healthRepairIDs(); !slices.Equal(ids, []int64{id}) {
		t.Fatal(ids)
	}
	a.healthFilter = healthFiles
	files := a.healthRowsFor(report)
	a.healthFilter = healthMetadata
	metadata := a.healthRowsFor(report)
	if len(files) != 1 || len(metadata) != 3 || &a.healthRowsFor(report)[0] != &metadata[0] {
		t.Fatal(files, metadata)
	}
	a.version++
	if a.healthRepairIDs() != nil {
		t.Fatal("stale report allowed")
	}
	a.version--
	tt := ui.NewTester(a.View, 1200, 780)
	tt.Frame()
	clickBatch(t, tt, locales.LibraryRepair())
	if a.healthOpen || a.batch.active == nil || a.batch.active.Items[0].Book.ID != id {
		t.Fatal("missing repair batch")
	}
}

func TestLibraryMergeConfirmation(t *testing.T) {
	a := newTestApp(t)
	primary, donor := a.books[0].ID, a.books[1].ID
	if err := a.lib.AddFormat(donor, writeTemp(t, "extra.pdf", "test-pdf-content")); err != nil {
		t.Fatal(err)
	}
	a.reload(nil)
	a.runLibraryDuplicateScan()
	a.curID = primary
	a.reviewGroup(a.act.results, 1)
	if !a.reviewCopies.open {
		t.Fatal("missing group")
	}
	tt := ui.NewTester(a.View, 1280, 860)
	tt.Frame()
	shot(t, tt, "library-format-review")
	clickBatch(t, tt, locales.BinCombine())
	if !a.reviewCopies.confirm || !a.reviewCopies.combine || slices.Contains(a.byID[primary].Formats, "PDF") {
		t.Fatal("confirmation skipped")
	}
	tt.Frame()
	shot(t, tt, "combine-confirm")
	clickBatch(t, tt, locales.CommonCancel())
	tt.Frame()
	if a.reviewCopies.confirm || a.reviewCopies.combine || !a.reviewCopies.open || slices.Contains(a.byID[primary].Formats, "PDF") {
		t.Fatal("cancel must return to review without changes")
	}
	clickBatch(t, tt, locales.BinCombine())
	tt.Frame()
	clickBatch(t, tt, locales.BinCombine())
	tt.Frame()
	if !slices.Contains(a.byID[primary].Formats, "PDF") || !slices.Contains(a.byID[donor].Formats, "PDF") || !slices.Contains(a.byID[donor].Formats, "EPUB") {
		t.Fatal(a.byID[primary].Formats, a.byID[donor].Formats, a.reviewCopies.confirm, a.reviewCopies.open, a.bin.issue, a.toasts)
	}
}

func TestRecoveryOrderMattersOnlyForOrderedFields(t *testing.T) {
	a := recoveryFieldValue{List: []string{"B", "A"}}
	b := recoveryFieldValue{List: []string{"A", "B"}}
	if !equalRecoveryMetadata("tags", a, b) || equalRecoveryMetadata("authors", a, b) || equalRecoveryMetadata("language", a, b) || equalRecoveryMetadata("tags", a, recoveryFieldValue{List: []string{"A", "C"}}) {
		t.Fatal("recovery comparison must treat only tags as unordered without mutating the journal")
	}
}

func TestLibraryOrganizeMultiplePages(t *testing.T) {
	a := newTestApp(t)
	a.batchStore.Close()
	a.batchStore = batch.NewStore(t.TempDir())
	file := writeTemp(t, "sample.epub", "book")
	var ids []int64
	for i := 0; i < metadataPageSize+2; i++ {
		id, err := a.lib.AddBook(calibre.NewBook{File: file, Metadata: calibre.Metadata{Title: fmt.Sprintf("Bulk %03d", i), Authors: []string{"Author"}}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	a.reload(nil)
	a.organizeBooks(ids)
	tt := ui.NewTester(a.View, 1280, 840)
	tt.Frame()
	if !tt.HasText("1 / 2") || tt.HasText("Bulk 051") {
		t.Fatal("items not paged")
	}
	clickBatch(t, tt, locales.CatalogNextPage())
	if !tt.HasText("2 / 2") || !tt.HasText("Bulk 051") || len(a.batchSelection()) != len(ids) {
		t.Fatal("pagination lost selection")
	}
	a.batch.mode = batchCommon
	a.batch.publisher = "Batch"
	a.previewBatchCommon()
	if len(a.batch.preview) != len(ids) {
		t.Fatal("incorrect preview size", len(a.batch.preview))
	}
	a.batch.preview[0].fields[0].selected = false
	tt.Frame()
	clickBatch(t, tt, locales.CatalogNextPage())
	if !tt.HasText("Bulk 051") || a.batch.preview[0].fields[0].selected {
		t.Fatal("field selection lost")
	}
	a.applyBatchMetadata()
	s := a.batch.active.Summary()
	if len(a.batchSelection()) != 1 || s.Enriched != len(ids)-1 || s.Pending() != 1 || a.byID[ids[0]].Publisher != "" || a.byID[ids[len(ids)-1]].Publisher != "Batch" {
		t.Fatal(s)
	}
	entries, err := a.batchStore.ListRecovery(a.lib, s.ID)
	if err != nil || len(entries) != len(ids)-1 {
		t.Fatal(len(entries), err)
	}
	for _, item := range a.batch.active.Items {
		if len(item.MetadataIntent) != 0 {
			t.Fatal("uncleared intent", item.ID)
		}
	}
}

func TestLibraryOrganizeInterruptedCheckpoint(t *testing.T) {
	a := newTestApp(t)
	a.batchStore.Close()
	a.batchStore = batch.NewStore(t.TempDir())
	first := bookID(t, a, "Dune")
	second := bookID(t, a, "The Dark Forest")
	a.organizeBooks([]int64{first, second})
	b := a.batch.active
	b.Items[0].MetadataIntent = map[string]string{"tags": "Science Fiction\x00Classics"}
	b.Items[1].MetadataIntent = map[string]string{"publisher": "Never written"}
	if err := a.batchStore.Save(b); err != nil {
		t.Fatal(err)
	}
	work, err := a.batchStore.Load(b.Library, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.recoverBatchMetadata(work, a.lib); err != nil {
		t.Fatal(err)
	}
	if !work.Items[0].Enriched || work.Items[1].Enriched || !work.Items[1].NeedsMetadata() || len(work.Items[1].MetadataIntent) != 0 {
		t.Fatal("interrupted batch status is inaccurate")
	}
	if book, err := a.lib.Book(second); err != nil || book.Publisher == "Never written" {
		t.Fatal("attempted unconfirmed write during restart", err)
	}
}
