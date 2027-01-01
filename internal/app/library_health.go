package app

import (
	"context"
	"errors"
	"os"
	"time"

	"dalibre/internal/calibre"
)

type libraryHealthScan struct {
	cancel context.CancelFunc
}

type libraryHealthState struct {
	repair       *healthRepairPlan
	repairing    bool
	repairReport *calibre.LibraryHealthReport
	repairIDs    []int64
	cached       healthRows
	scan         *libraryHealthScan
	report       *calibre.LibraryHealthReport
	err          error
	root         string
	version      int
	done, total  int
	cancelled    bool
}

func (a *App) runLibraryHealthScan() {
	if a.lib == nil || a.loading || a.health.repairing || a.health.scan != nil || a.duplicateScan != nil {
		return
	}
	root, version, generation := a.lib.Root, a.version, a.loadGen
	ctx, cancel := context.WithCancel(context.Background())
	scan := &libraryHealthScan{cancel: cancel}
	a.health = libraryHealthState{scan: scan, root: root, version: version}
	a.run(func() {
		defer cancel()
		var last time.Time
		report, err := scanLibraryHealth(ctx, root, func(done, total int) {
			if done > 0 && done < total && time.Since(last) < 100*time.Millisecond {
				return
			}
			last = time.Now()
			a.post(func() {
				if a.health.scan == scan && a.loadGen == generation {
					a.health.done, a.health.total = done, total
				}
			})
		})
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		a.post(func() {
			if a.health.scan != scan {
				return
			}
			a.health.scan = nil
			if a.loadGen != generation || a.lib == nil || a.lib.Root != root {
				a.health = libraryHealthState{}
				return
			}
			switch {
			case errors.Is(err, context.Canceled):
				a.health.cancelled = true
			case err != nil:
				a.health.err = err
			default:
				a.health.report = &report
			}
		})
	})
}

func (a *App) canReviewHealthCopies() bool {
	h := &a.health
	return a.lib != nil && a.lib.Root == h.root && h.version == a.version && h.report != nil &&
		len(h.report.Duplicates) > 0 && h.scan == nil && !a.loading && a.busy == "" && !a.batch.loading && !a.bin.writing
}

func (a *App) reviewHealthCopies() {
	if !a.canReviewHealthCopies() {
		return
	}
	a.healthOpen = false
	a.showLibraryDuplicates(a.health.report.ExactDuplicates(), a.health.version)
}

func scanLibraryHealth(ctx context.Context, root string, progress func(done, total int)) (calibre.LibraryHealthReport, error) {
	if err := ctx.Err(); err != nil {
		return calibre.LibraryHealthReport{}, err
	}
	if _, err := os.Stat(root); err != nil {
		return calibre.LibraryHealthReport{}, err
	}
	reader, err := calibre.OpenReadOnly(root)
	if err != nil {
		return calibre.LibraryHealthReport{}, err
	}
	defer reader.Close()
	return reader.ScanHealth(ctx, progress)
}

func (a *App) cancelLibraryHealthScan() {
	if a.health.scan != nil {
		a.health.scan.cancel()
	}
}

func (a *App) resetLibraryHealth() {
	a.cancelLibraryHealthScan()
	a.health = libraryHealthState{}
}
