package app

import (
	"slices"
	"strings"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/batch"
	"dalibre/internal/calibre"
)

func (a *App) canOrganize() bool {
	return a.libraryReady() && a.batchKey != "" && !a.batch.loading && !a.batch.work && !a.bin.writing
}

// Reuse the batch editor and its recovery journal. No source path, import
// intent, plugin lookup or library write is needed to open a review.
func (a *App) organizeBooks(ids []int64) {
	if !a.canOrganize() || len(ids) == 0 {
		return
	}
	lib, version := a.lib, a.version
	books := make([]*calibre.Book, 0, len(ids))
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		b := a.byID[id]
		if b == nil || b.UUID == "" {
			a.toast("%s", locales.LibraryOrganizeChanged())
			return
		}
		seen[id] = true
		books = append(books, b)
	}
	if !a.beginBatchWork(locales.CommonLoading()) {
		return
	}
	key := a.batchKey
	a.run(func() {
		work := batch.New(key, locales.LibraryOrganize())
		work.Items = make([]batch.Item, 0, len(books))
		for _, b := range books {
			item := batch.NewItem("", batch.Added)
			item.Existing = true
			item.Book = batch.Ref(b)
			item.Metadata.Title = b.Title
			item.Metadata.Authors = slices.Clone(b.Authors)
			item.NeedTitle = strings.TrimSpace(b.Title) == "" || b.Title == "Unknown"
			item.NeedAuthor = len(b.Authors) == 0 || slices.Equal(b.Authors, []string{"Unknown"})
			item.NeedPublisher = strings.TrimSpace(b.Publisher) == ""
			item.NeedLanguage = len(b.Languages) == 0
			work.Items = append(work.Items, item)
		}
		err := a.batchStore.Save(work)
		a.post(func() {
			a.endBatchWork()
			defer a.drainImports()
			if a.lib != lib || a.batchKey != key {
				return
			}
			if err != nil {
				a.toastError(err)
				return
			}
			a.refreshBatchHistory()
			if a.version != version {
				a.toast("%s", locales.LibraryOrganizeChanged())
				return
			}
			a.healthOpen = false
			a.closeResults()
			a.page = pageBatch
			a.batch.switchBatch(work, batchOverview)
			a.openBatchMetadata()
		})
	})
}

// A missing format is a file problem, not a metadata edit. A missing file
// with has_cover still set must not bypass cover recovery consistency checks.
func (a *App) healthRepairIDs() []int64 {
	h := &a.health
	if h.report == nil || a.lib == nil || h.root != a.lib.Root || h.version != a.version || h.scan != nil {
		return nil
	}
	if h.repairReport == h.report {
		return h.repairIDs
	}
	seen := make(map[int64]bool)
	h.repairReport, h.repairIDs = h.report, nil
	for _, issue := range h.report.Issues {
		b := a.byID[issue.BookID]
		if b == nil || b.UUID == "" || seen[b.ID] {
			continue
		}
		if issue.Kind != calibre.LibraryHealthMissingAuthor && !(issue.Kind == calibre.LibraryHealthMissingCover && !b.HasCover) {
			continue
		}
		seen[b.ID] = true
		h.repairIDs = append(h.repairIDs, b.ID)
	}
	return h.repairIDs
}
