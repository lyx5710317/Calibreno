package app

import (
	"context"
	"errors"
	"time"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/batch"
	"dalibre/internal/calibre"
)

type recoverySelection struct {
	entry string
	field string
}

type recoveryPointView struct {
	entry batch.RecoveryEntry
	rows  []metadataRecoveryRow
	err   error
}

type recoveryTotals struct {
	restored, skipped, failed int
}

type batchRecoveryView struct {
	open, loading, running bool
	batchID, discard       string
	points                 []recoveryPointView
	attempts               []batch.RecoveryAttempt
	showAttempts           bool
	selected               map[recoverySelection]bool
	err                    error
	summary                *recoveryTotals
	cancel                 context.CancelFunc
	done                   chan struct{}
}

func (a *App) openBatchRecovery(id string) {
	if a.lib == nil || a.loading || a.batchRecovery.running || id == "" {
		return
	}
	a.batchRecovery = batchRecoveryView{open: true, batchID: id}
	a.readBatchRecovery(true)
}

func (a *App) readBatchRecovery(selectReady bool) {
	view := &a.batchRecovery
	lib, store, id, generation := a.lib, a.batchStore, view.batchID, a.loadGen
	if lib == nil || store == nil || id == "" || view.loading || view.running {
		return
	}
	view.loading, view.err = true, nil
	a.run(func() {
		points, err := loadBatchRecoveryPoints(store, lib, id)
		attempts, historyErr := store.ListRecoveryAttempts(lib, id)
		err = errors.Join(err, historyErr)
		a.post(func() {
			if a.lib != lib || a.loadGen != generation || view.batchID != id {
				return
			}
			view.points, view.attempts, view.err, view.loading = points, attempts, err, false
			view.selected = make(map[recoverySelection]bool)
			if selectReady {
				for _, point := range points {
					for _, row := range point.rows {
						if row.Status == batch.RecoveryReady {
							view.selected[recoverySelection{point.entry.ID, row.Key}] = true
						}
					}
				}
			}
		})
	})
}

func loadBatchRecoveryPoints(store *batch.Store, lib *calibre.Library, id string) ([]recoveryPointView, error) {
	entries, err := store.ListRecovery(lib, id)
	if err != nil {
		return nil, err
	}
	points := make([]recoveryPointView, 0, len(entries))
	for _, entry := range entries {
		point := recoveryPointView{entry: entry}
		if entry.Kind == batch.RecoveryFormat {
			status, err := store.PreviewFormatRecovery(lib, entry)
			point.rows = []metadataRecoveryRow{{
				Key: "format", Before: humanSize(entry.OriginalSize), After: humanSize(entry.AfterSize), Status: status,
			}}
			point.err = err
		} else {
			point.rows, point.err = previewBatchMetadataRecovery(store, lib, entry)
		}
		points = append(points, point)
	}
	return points, nil
}

type recoveryWork struct {
	entry batch.RecoveryEntry
	keys  []string
}

func (a *App) restoreSelectedBatchChanges() {
	view := &a.batchRecovery
	if view.loading || view.running || view.showAttempts || view.discard != "" {
		return
	}
	var choices []recoveryWork
	for _, point := range view.points {
		work := recoveryWork{entry: point.entry}
		for _, row := range point.rows {
			if row.Status == batch.RecoveryReady && view.selected[recoverySelection{point.entry.ID, row.Key}] {
				work.keys = append(work.keys, row.Key)
			}
		}
		if len(work.keys) > 0 {
			choices = append(choices, work)
		}
	}
	if len(choices) == 0 || !a.beginBatchWork(locales.BatchRecoveryWorking()) {
		return
	}

	lib, store, batchID := a.lib, a.batchStore, view.batchID
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	view.running, view.cancel, view.done = true, cancel, done
	view.summary, view.err = nil, nil
	a.busyStop, a.busyTotal = cancel, len(choices)
	a.run(func() {
		var summary recoveryTotals
		var failures []error
		targets := make([]batch.RecoveryAttemptTarget, len(choices))
		for i, choice := range choices {
			targets[i] = batch.RecoveryAttemptTarget{EntryID: choice.entry.ID, Keys: choice.keys}
		}
		attempt, startErr := store.StartRecoveryAttempt(lib, batchID, targets)
		completed := 0
		if startErr != nil {
			failures = append(failures, startErr)
		}
		for i, choice := range choices {
			if startErr != nil || ctx.Err() != nil {
				break
			}
			var item recoveryTotals
			if err := applyBatchRecoveryChoice(store, lib, choice, &item); err != nil {
				failures = append(failures, err)
			}
			summary.restored += item.restored
			summary.skipped += item.skipped
			summary.failed += item.failed
			completed = i + 1
			result := batch.RecoveryAttemptTarget{Done: true, Restored: item.restored, Skipped: item.skipped, Failed: item.failed}
			if err := store.SaveRecoveryAttemptTarget(lib, batchID, attempt, i, result); err != nil {
				failures = append(failures, err)
				startErr = err
				break
			}
			a.post(func() { a.busyDone = i + 1 })
		}
		for _, waiting := range choices[completed:] {
			summary.skipped += len(waiting.keys)
		}
		if startErr == nil && completed == len(choices) {
			if err := store.FinishRecoveryAttempt(lib, batchID, attempt); err != nil {
				failures = append(failures, err)
			}
		}
		cancel()
		close(done)
		a.post(func() {
			view.running, view.cancel, view.done, view.summary = false, nil, nil, &summary
			a.busyStop = nil
			a.endBatchWork()
			if len(failures) > 0 {
				a.toastError(errors.Join(failures...))
			}
			if a.lib == lib {
				a.reload(nil)
				a.readBatchRecovery(false)
			}
			a.drainImports()
		})
	})
}

func applyBatchRecoveryChoice(store *batch.Store, lib *calibre.Library, choice recoveryWork, totals *recoveryTotals) error {
	if choice.entry.Kind == batch.RecoveryFormat {
		status, err := store.RestoreFormat(lib, choice.entry.ID)
		switch {
		case err != nil:
			totals.failed++
		case status == batch.RecoveryAlreadyRestored:
			totals.restored++
		default:
			totals.skipped++
		}
		return err
	}
	rows, err := restoreBatchMetadataRecovery(store, lib, choice.entry, choice.keys)
	selected := make(map[string]bool, len(choice.keys))
	for _, key := range choice.keys {
		selected[key] = true
	}
	for _, row := range rows {
		if !selected[row.Key] {
			continue
		}
		delete(selected, row.Key)
		if row.Status == batch.RecoveryAlreadyRestored {
			totals.restored++
		} else if err != nil && row.Status == batch.RecoveryReady {
			totals.failed++
		} else {
			totals.skipped++
		}
	}
	if err != nil {
		totals.failed += len(selected)
	} else {
		totals.skipped += len(selected)
	}
	return err
}

func (a *App) discardBatchRecovery(id string) {
	view := &a.batchRecovery
	lib, store, generation := a.lib, a.batchStore, a.loadGen
	if lib == nil || store == nil || a.busy != "" || view.loading || view.running || id == "" || view.discard != id {
		return
	}
	view.loading, view.discard = true, ""
	a.run(func() {
		err := store.DiscardRecovery(lib, id)
		a.post(func() {
			if a.lib != lib || a.loadGen != generation {
				return
			}
			view.loading = false
			if err != nil {
				a.toastError(err)
			}
			a.readBatchRecovery(false)
		})
	})
}

func (a *App) ShutdownBatchRecovery() {
	if p := a.batch.progress; p != nil {
		p.cancel()
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
		}
	}
	view := &a.batchRecovery
	if view.cancel == nil || view.done == nil {
		return
	}
	view.cancel()
	select {
	case <-view.done:
	case <-time.After(5 * time.Second):
	}
}
