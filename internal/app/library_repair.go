package app

import (
	"errors"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/batch"
	"dalibre/internal/calibre"
)

type healthRepairPlan struct {
	issue          calibre.LibraryHealthIssue
	book           *calibre.Book
	version        int
	confirm        bool
	source, digest string
	size           int64
	cover          []byte
}

func healthRepairTitle(issue calibre.LibraryHealthIssue) string {
	if issue.Path == "" {
		return ""
	}
	switch issue.Kind {
	case calibre.LibraryHealthMissing:
		if issue.Format != "" && !strings.HasPrefix(issue.Format, "ORIGINAL_") {
			return locales.HealthRelink()
		}
	case calibre.LibraryHealthUnregisteredCover:
		return locales.HealthRegisterCover()
	case calibre.LibraryHealthMissingCover, calibre.LibraryHealthInvalidCover, calibre.LibraryHealthEmpty:
		if issue.Format == "" {
			return locales.HealthReplaceCover()
		}
	}
	return ""
}

func (a *App) validHealthRepair(p *healthRepairPlan) bool {
	h := &a.health
	return a.healthOpen && a.canOrganize() && h.report != nil && h.scan == nil && h.root == a.lib.Root &&
		h.version == p.version && h.version == a.version && p.book != nil && p.book.UUID != "" && a.byID[p.issue.BookID] == p.book && healthRepairTitle(p.issue) != ""
}

func (a *App) chooseHealthRepair(issue calibre.LibraryHealthIssue) {
	p := &healthRepairPlan{issue: issue, book: a.byID[issue.BookID], version: a.version}
	if !a.validHealthRepair(p) {
		return
	}
	if issue.Kind == calibre.LibraryHealthUnregisteredCover {
		p.confirm = true
		a.health.repair = p
		return
	}
	filter := mygo.FileFilter{Name: locales.DialogsImages(), Extensions: []string{"jpg", "jpeg", "png", "gif"}}
	if issue.Format != "" {
		filter = mygo.FileFilter{Name: issue.Format, Extensions: []string{strings.ToLower(issue.Format)}}
	}
	title := healthRepairTitle(issue)
	a.busy = locales.CommonLoading()
	a.health.repairing = true
	a.health.repair = p
	a.run(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Title: title, Filters: []mygo.FileFilter{filter}})
		if err == nil && len(paths) > 0 {
			err = p.prepare(paths[0])
		}
		a.post(func() {
			a.busy = ""
			if a.health.repair != p {
				return
			}
			a.health.repairing = false
			if err != nil || len(paths) == 0 || !a.validHealthRepair(p) {
				a.health.repair = nil
				if errors.Is(err, calibre.ErrRepairFile) {
					a.toast("%s", locales.HealthInvalidFile())
				} else if err != nil {
					a.toastError(err)
				}
				return
			}
			p.confirm = true
		})
	})
}

func (p *healthRepairPlan) prepare(source string) error {
	var err error
	p.source = source
	if p.issue.Format != "" {
		p.digest, p.size, err = calibre.InspectRelinkFile(source, p.issue.Format)
	} else {
		p.cover, err = calibre.ReadReplacementCover(source)
	}
	return err
}

func (a *App) confirmHealthRepair(c *ui.Context, p *healthRepairPlan) {
	if !a.validHealthRepair(p) {
		a.health.repair = nil
		a.toast("%s", locales.LibraryOrganizeChanged())
		return
	}
	issue := p.issue
	hint := locales.HealthReplaceHint()
	lines := []string{issue.Path}
	switch issue.Kind {
	case calibre.LibraryHealthUnregisteredCover:
		hint = locales.HealthRegisterHint()
	case calibre.LibraryHealthMissing:
		hint = locales.HealthRelinkHint()
		if issue.ExpectedSize >= 0 && issue.ExpectedSize != p.size {
			lines = append(lines, locales.HealthSizeWarning(), locales.LibraryHealthSizes(humanSize(issue.ExpectedSize), humanSize(p.size)))
		} else {
			lines = append(lines, issue.Format+" · "+humanSize(p.size))
		}
	}
	if p.source != "" {
		lines = append(lines, "← "+p.source)
	}
	lines = append(lines, "", hint)
	if ui.AlertDialog(c, &p.confirm, p.book.Title, strings.Join(lines, "\n"), locales.CommonCancel(), healthRepairTitle(issue)) == 1 {
		a.applyHealthRepair(p)
	} else if !p.confirm {
		a.health.repair = nil
	}
}

func (a *App) applyHealthRepair(p *healthRepairPlan) {
	if a.health.repair != p || !a.validHealthRepair(p) {
		return
	}
	lib, store, key := a.lib, a.batchStore, a.batchKey
	title := healthRepairTitle(p.issue)
	a.health.repairing = true
	p.confirm = false
	a.busy = title
	a.run(func() {
		var err error
		switch p.issue.Kind {
		case calibre.LibraryHealthMissing:
			err = lib.RelinkMissingFormat(p.book, p.issue, p.source, p.digest, p.size)
		case calibre.LibraryHealthUnregisteredCover:
			err = lib.RegisterHealthCover(p.book, p.issue)
		default:
			err = p.writeCover(store, lib, key, title)
		}
		a.post(func() {
			a.busy = ""
			if a.lib != lib {
				return
			}
			if a.health.repair == p {
				a.health.repairing = false
				a.health.repair = nil
			}
			a.covers.forget(p.book.ID)
			a.refreshBatchHistory()
			if err != nil {
				a.toastError(err)
			} else {
				a.toast("%s", locales.HealthRepairDone())
			}
			a.reload(func() {
				if a.lib == lib && a.healthOpen {
					a.runLibraryHealthScan()
				}
			})
		})
	})
}

// A corrupt or missing cover may disagree with has_cover. Bind the repair
// to the file seen by the scan and retain the original in the usual journal.
func (p *healthRepairPlan) writeCover(store *batch.Store, lib *calibre.Library, key, title string) error {
	if len(p.cover) == 0 || p.issue.Format != "" {
		return calibre.ErrRepairFile
	}
	before, err := lib.RecoveryCoverFile(p.book)
	if err != nil {
		return err
	}
	if before.SHA != p.issue.CoverSHA || before.Size != p.issue.ActualSize {
		return calibre.ErrBookChanged
	}
	work := batch.New(key, title)
	item := batch.NewItem("", batch.Added)
	item.Existing = true
	item.Book = batch.Ref(p.book)
	item.Metadata.Title = p.book.Title
	work.Items = []batch.Item{item}
	if err = store.Save(work); err != nil {
		return err
	}
	writer := metadataRecoveryWriter{store: store, batch: work.ID}
	wrote, err := writer.replaceCover(lib, p.book, before, p.cover, true)
	if err != nil {
		return err
	}
	work.Items[0].Enriched = wrote
	work.Items[0].Reviewed = true
	return store.Save(work)
}
