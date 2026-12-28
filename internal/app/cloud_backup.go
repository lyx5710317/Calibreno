package app

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/batch"
	"dalibre/internal/bookbackup"
	"dalibre/internal/calibre"
	"dalibre/internal/readingservice"
	"dalibre/internal/settings"
)

type cloudOp int

const (
	cloudPrepare cloudOp = iota
	cloudList
	cloudPreview
	cloudUpload
	cloudRestore
)

type cloudState struct {
	lib                *calibre.Library
	config             settings.ReadingService
	open, restore      bool
	ids                []int64
	cancel             context.CancelFunc
	message, success   string
	total, transferred int64

	plan                     bookbackup.Plan
	selected                 []map[string]bool
	encrypted, saved, copied bool
	key                      string

	snapshots []bookbackup.Snapshot
	labels    []string
	snapshot  string
	preview   *bookbackup.Preview
}

func (a *App) canOpenCloud(ids []int64, restore bool) bool {
	return a.libraryReady() && a.cloud == nil && !a.batch.loading &&
		(restore || a.page == pageLibrary && len(ids) > 0)
}

func (a *App) openCloud(ids []int64, restore bool) {
	if !a.canOpenCloud(ids, restore) {
		return
	}
	conf := a.connection(sectionDAV)
	if !conf.Enabled {
		a.openSettings(sectionDAV)
		return
	}
	if a.settingsOpen {
		a.closeSettings()
	}
	a.cloud = &cloudState{lib: a.lib, config: conf, open: true, restore: restore, encrypted: true, ids: slices.Clone(ids)}
	if restore {
		a.runCloud(cloudList)
	} else {
		a.runCloud(cloudPrepare)
	}
}

func (d *cloudState) title() string {
	if d.restore {
		return locales.CloudRestore()
	}
	return locales.CloudBackup()
}
func (d *cloudState) picked() bookbackup.Plan {
	if d.preview != nil {
		return d.preview.Selected()
	}
	return d.plan.Select(func(i int, f string) bool { return d.selected[i][f] })
}

func (d *cloudState) current() bookbackup.Snapshot {
	if i := slices.Index(d.labels, d.snapshot); i >= 0 {
		return d.snapshots[i]
	}
	return bookbackup.Snapshot{}
}

func cloudError(err error) string {
	var local *os.PathError
	switch {
	case errors.Is(err, bookbackup.ErrKey):
		return locales.CloudBadKey()
	case errors.Is(err, bookbackup.ErrEmpty):
		return locales.CloudEmpty()
	case errors.Is(err, readingservice.Status(412)):
		return locales.CloudConcurrent()
	case errors.Is(err, bookbackup.ErrSource), errors.Is(err, calibre.ErrBookChanged), errors.As(err, &local):
		return locales.CloudLocalError()
	case errors.Is(err, readingservice.ErrSize):
		return locales.CloudLimit()
	case errors.Is(err, bookbackup.ErrInvalid), errors.Is(err, readingservice.Status(404)), errors.Is(err, readingservice.ErrInvalid):
		return locales.CloudDamaged()
	case errors.Is(err, context.Canceled):
		return locales.ErrorCancelled()
	}
	return readingError(err)
}

func (d *cloudState) setSnapshots(list []bookbackup.Snapshot) {
	d.snapshots = list
	d.labels = nil
	for _, s := range list {
		label := locales.CloudVisible()
		if s.Encrypted {
			label = locales.CloudEncrypted()
		}
		d.labels = append(d.labels, s.Created.Local().Format("2006-01-02 15:04:05")+" · "+label+" · "+s.ID[:8])
	}
	if len(d.labels) > 0 {
		d.snapshot = d.labels[0]
	} else {
		d.message = locales.CloudNoSnapshots()
	}
}

// Capture the exact library, service and choices on the UI thread. Transfers
// and all credential reads run outside it, including preview and comparison.
func (a *App) runCloud(op cloudOp) {
	d := a.cloud
	access := a.access(sectionDAV)
	if d == nil || d.cancel != nil || !d.open || d.lib != a.lib || access.config != d.config {
		return
	}
	selection, snapshot, key := d.picked(), d.current(), strings.TrimSpace(d.key)
	if op == cloudUpload {
		if d.encrypted && (!d.saved || key == "") {
			d.message = locales.CloudBadKey()
			return
		}
		if !d.encrypted {
			key = ""
		}
	}
	if op == cloudPreview && !snapshot.Encrypted {
		key = ""
	}
	if !a.beginBatchWork(d.title()) {
		return
	}
	_, d.total = selection.Totals()
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel, d.message, d.transferred = cancel, "", 0
	lib, store, ids, preview := d.lib, a.batchStore, d.ids, d.preview
	a.run(func() {
		defer cancel()
		var plan bookbackup.Plan
		var list []bookbackup.Snapshot
		var result *batch.Batch
		var err error
		advance := func(n int64) {
			a.post(func() {
				if a.cloud == d && d.cancel != nil {
					d.transferred += n
				}
			})
		}
		if op == cloudPrepare {
			plan, err = bookbackup.Prepare(ctx, lib, ids)
		} else {
			checked, e := access.davClient(ctx)
			err = e
			if err == nil {
				remote := bookbackup.New(checked, access.config.Space)
				switch op {
				case cloudUpload:
					_, err = remote.Upload(ctx, lib, selection, key, advance)
				case cloudList:
					list, err = remote.List(ctx)
				case cloudPreview:
					preview, err = remote.Preview(ctx, lib, snapshot, key)
				case cloudRestore:
					result, err = remote.Restore(ctx, lib, store, preview, advance)
				}
			}
		}
		a.post(func() {
			d.cancel = nil
			if result != nil && len(result.Items) > 0 {
				a.showBatchWork(lib, result, nil)
			} else {
				a.endBatchWork()
			}
			if a.cloud != d || a.lib != lib {
				if err != nil && result != nil && len(result.Items) > 0 {
					a.toast("%s", locales.CloudPartial())
				}
				return
			}
			if err != nil {
				d.message = cloudError(err)
				if result != nil && len(result.Items) > 0 {
					d.preview = nil
					d.message = locales.CloudPartial()
				}
				return
			}
			switch op {
			case cloudPrepare:
				d.plan = plan
				for _, b := range plan {
					on := map[string]bool{}
					for _, f := range b.Files {
						if f.IsBook() {
							on[f.Format] = true
						}
					}
					d.selected = append(d.selected, on)
				}
			case cloudList:
				d.setSnapshots(list)
			case cloudPreview:
				d.preview = preview
				d.key = ""
			case cloudUpload:
				d.success = locales.CloudUploaded()
				d.key = ""
			case cloudRestore:
				d.success = locales.CloudRestored()
				d.preview = nil
			}
		})
	})
}
