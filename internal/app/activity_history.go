package app

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/batch"
	"dalibre/internal/calibre"
	"dalibre/internal/plugin"
	"dalibre/internal/taskhistory"
	"dalibre/internal/weread"
)

type activityRun struct {
	app                 *App
	id                  string
	activity            taskhistory.Activity
	format              string
	lastProgress        time.Time
	expectedInputDigest string
}

func (a *App) startActivity(lib *calibre.Library, kind, targetID, target, origin, previous string, item taskhistory.Item) (*activityRun, error) {
	scope := taskhistory.LocalScope
	if lib != nil {
		scope = batch.LibraryKey(lib)
	}
	run := &activityRun{app: a, activity: *item.Activity}
	if a.taskHistory == nil {
		return run, nil
	}
	id, err := a.taskHistory.Start(taskhistory.Job{Library: scope, Kind: kind,
		TargetID: targetID, Target: target, Origin: origin, PreviousID: previous, Items: []taskhistory.Item{item}})
	if err != nil {
		return nil, err
	}
	run.id = id
	a.taskHistoryChanged()
	return run, nil
}

func (r *activityRun) record(result taskhistory.Result) error {
	if r.id == "" {
		return nil
	}
	result.Activity = &r.activity
	if err := r.app.taskHistory.Update(r.id, 0, result); err != nil {
		return err
	}
	r.app.taskHistoryChanged()
	return nil
}

func (r *activityRun) report(result taskhistory.Result) {
	if err := r.record(result); err != nil {
		r.app.post(func() { r.app.toastError(err) })
	}
}

func activityScopedKey(id, format string) string {
	// OPDS entries may use an acquisition URL as their ID. Store only its hash.
	return transferTargetID(id, strings.ToUpper(format))
}

// Calibre copies can share a library UUID. Bind the import intent to the
// canonical location as well, storing only its hash.
func opdsLibraryRootID(lib *calibre.Library) (string, error) {
	if lib == nil {
		return "", calibre.ErrBookChanged
	}
	dir, err := filepath.Abs(lib.Root)
	if err != nil {
		return "", err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		dir = strings.ToLower(dir)
	}
	return transferTargetID(dir), nil
}

func (a *App) startOPDSActivity(lib *calibre.Library, p *plugin.Plugin, result plugin.Result, format, origin, previous string) (*activityRun, error) {
	rootID, err := opdsLibraryRootID(lib)
	if err != nil {
		return nil, err
	}
	return a.startActivity(lib, taskhistory.KindOPDS, p.Manifest.ID, p.Manifest.Name, origin, previous,
		taskhistory.Item{Title: result.Title, SourceFormat: strings.ToUpper(format), Format: strings.ToUpper(format),
			Activity: &taskhistory.Activity{Key: activityScopedKey(result.ID, format), LibraryRootID: rootID, Phase: "downloading"}})
}

func downloadActivity(ctx context.Context, run *activityRun, lib *calibre.Library, p *plugin.Plugin, r plugin.Result, format string,
	progress func(done, total int64), process func(string) (string, func()), beforeImport func() error) (id int64, err error) {
	defer func() {
		if err == nil {
			return
		}
		state, detail := taskhistory.Failed, "activity_failed"
		switch {
		case run.activity.Phase == "importing":
			// The writing phase may have published the book before failing
			// to report. Recover by its expected local UUID, not by title.
			state, detail = taskhistory.Review, "interrupted"
		case errors.Is(err, context.Canceled) || isCanceled(err):
			state, detail = taskhistory.Canceled, ""
		}
		run.report(taskhistory.Result{State: state, Detail: detail})
	}()
	if err = run.record(taskhistory.Result{State: taskhistory.Sending}); err != nil {
		return 0, err
	}
	dir, err := os.MkdirTemp("", "dalibre-download-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(dir)
	var last time.Time
	file, err := p.Download(ctx, r, format, dir, func(done, total int64) {
		if progress != nil {
			progress(done, total)
		}
		if now := time.Now(); now.Sub(last) >= time.Second || done == total {
			last = now
			run.activity.ProgressDone, run.activity.ProgressTotal = done, total
			// The live task already has a durable Sending checkpoint. Its
			// byte count is advisory, unlike the pre-import checkpoint.
			_ = run.record(taskhistory.Result{State: taskhistory.Sending})
		}
	})
	if err != nil {
		return 0, err
	}
	run.activity.Phase = "processing"
	if err = run.record(taskhistory.Result{State: taskhistory.Sending}); err != nil {
		return 0, err
	}
	cover, _ := p.Cover(ctx, r)
	file, done := process(file)
	defer done()
	prepared := calibre.Prepare(file, resultMetadata(r), cover)
	run.format = prepared.Format
	hash, size, err := calibre.FileFingerprint(prepared.File)
	if err != nil {
		return 0, err
	}
	if err = beforeImport(); err != nil {
		return 0, err
	}
	run.activity.Phase, run.activity.IntentUUID = "importing", uuid.NewString()
	record := taskhistory.Result{State: taskhistory.Sending, Format: prepared.Format, Fingerprint: hash, Size: size}
	if err = run.record(record); err != nil {
		return 0, err
	}
	// Validate the live source, change permissions and library after
	// checkpointing, just before the existing library write.
	if err = beforeImport(); err != nil {
		run.activity.Phase, run.activity.IntentUUID = "processing", ""
		return 0, err
	}
	if rootID, rootErr := opdsLibraryRootID(lib); rootErr != nil || rootID != run.activity.LibraryRootID {
		return 0, calibre.ErrBookChanged
	}
	id, err = lib.AddBook(calibre.NewBook{UUID: run.activity.IntentUUID, Metadata: prepared.Metadata, File: prepared.File, Cover: prepared.Cover})
	if err != nil {
		return 0, err
	}
	book, err := lib.Book(id)
	if err != nil {
		return id, err
	}
	saved, err := activityFormatPath(lib, book, prepared.Format)
	if err != nil {
		return id, err
	}
	if book.UUID != run.activity.IntentUUID || !activityMatches(saved, hash, size) {
		return id, calibre.ErrBookChanged
	}
	run.activity.Phase = "imported"
	run.report(taskhistory.Result{State: taskhistory.Confirmed, Format: prepared.Format, BookID: id, BookUUID: book.UUID})
	return id, nil
}

// loadTaskHistory verifies interrupted activity off the UI thread before
// showing its recovery actions. No downloads or library writes run here.
func (a *App) loadTaskHistory(lib *calibre.Library, key string) ([]taskhistory.Job, error) {
	jobs, err := a.taskHistory.List(key)
	if err != nil {
		return nil, err
	}
	if (lib == nil && key != taskhistory.LocalScope) || (lib != nil && batch.LibraryKey(lib) != key) {
		return jobs, nil
	}
	rootID, _ := opdsLibraryRootID(lib)
	confirmedWeRead := make(map[string]string)
	if lib != nil && a.weRead.history != nil {
		for _, receipt := range a.weRead.history.Recent() {
			if receipt.Status == weread.StatusImported {
				confirmedWeRead[receipt.ID] = receipt.Digest
			}
		}
	}
	changed := false
	for _, job := range jobs {
		for i, item := range job.Items {
			if item.State != taskhistory.Review {
				continue
			}
			var result taskhistory.Result
			var ok bool
			switch {
			case job.Kind == "weread" && item.Fingerprint != "" && confirmedWeRead[item.ProviderID] == item.Fingerprint:
				// The provider receipt can have committed before the app exited
				// and lost the corresponding update in the task history.
				result, ok = taskhistory.Result{State: taskhistory.Confirmed}, true
			case item.Activity != nil && item.Detail == "interrupted":
				result, ok = reconcileActivity(lib, rootID, job, item)
			}
			if !ok {
				continue
			}
			if err := a.taskHistory.Update(job.ID, i, result); err != nil {
				return nil, err
			}
			changed = true
		}
	}
	if changed {
		return a.taskHistory.List(key)
	}
	return jobs, nil
}

func reconcileActivity(lib *calibre.Library, rootID string, job taskhistory.Job, item taskhistory.Item) (taskhistory.Result, bool) {
	activity := *item.Activity
	result := taskhistory.Result{State: taskhistory.Failed, Detail: "interrupted", Activity: &activity}
	if job.Kind == taskhistory.KindOPDS {
		if lib == nil || rootID == "" || rootID != activity.LibraryRootID {
			return taskhistory.Result{}, false
		}
		if activity.IntentUUID == "" {
			return result, true
		}
		b, err := lib.BookByUUID(activity.IntentUUID)
		if errors.Is(err, sql.ErrNoRows) {
			// The exact intended UUID was never registered.
			return result, true
		}
		if err != nil {
			return taskhistory.Result{}, false
		}
		file, err := activityFormatPath(lib, b, item.Format)
		if err != nil || !activityMatches(file, item.Fingerprint, item.Size) {
			return taskhistory.Result{}, false
		}
		activity.Phase = "imported"
		result.State, result.Detail, result.BookID, result.BookUUID = taskhistory.Confirmed, "", b.ID, b.UUID
		return result, true
	}
	if job.Kind != taskhistory.KindConversion {
		return taskhistory.Result{}, false
	}
	if activity.Phase != "publishing" {
		return result, true
	}
	file := activity.OutputPath
	if file == "" {
		if lib == nil || item.BookUUID == "" {
			return taskhistory.Result{}, false
		}
		b, err := lib.BookByUUID(item.BookUUID)
		if err != nil {
			return taskhistory.Result{}, false
		}
		file, err = activityFormatPath(lib, b, item.Format)
		if err != nil && (!errors.Is(err, os.ErrNotExist) || slices.Contains(b.Formats, item.Format)) {
			return taskhistory.Result{}, false
		}
		if file == "" {
			return result, true
		}
		result.BookID, result.BookUUID = b.ID, b.UUID
	}
	if _, err := os.Lstat(file); errors.Is(err, os.ErrNotExist) {
		return result, true
	}
	if !activityMatches(file, item.Fingerprint, item.Size) {
		return taskhistory.Result{}, false
	}
	result.State, result.Detail = taskhistory.Confirmed, ""
	activity.Phase = "added_format"
	if activity.OutputPath != "" {
		activity.Phase = "exported"
	}
	return result, true
}

func activityMatches(path, hash string, size int64) bool {
	if hash == "" || path == "" {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		return false
	}
	digest, n, err := calibre.FileFingerprint(path)
	return err == nil && digest == hash && n == size
}

func activityFormatPath(lib *calibre.Library, b *calibre.Book, format string) (string, error) {
	details, err := lib.Details(b)
	if err != nil {
		return "", err
	}
	for _, file := range details.Files {
		if file.Format == format {
			return lib.ResolveLibraryFile(file.Path)
		}
	}
	return "", os.ErrNotExist
}

func (a *App) canRetryActivity(job taskhistory.Job, item taskhistory.Item) bool {
	if item.Activity == nil || item.HasRetry || item.State != taskhistory.Failed {
		return false
	}
	if job.Library != taskhistory.LocalScope && (a.lib == nil || a.loading || a.batchKey != job.Library) {
		return false
	}
	switch job.Kind {
	case taskhistory.KindOPDS:
		id := strings.TrimPrefix(job.TargetID, catalogPrefix)
		return item.Activity.LibraryRootID != "" && a.catalogByID(id) != nil
	case taskhistory.KindConversion:
		return a.busy == "" && a.conversionRoutes().Supports(item.SourceFormat, item.Format)
	}
	return false
}

func (a *App) retryActivity(job taskhistory.Job, item taskhistory.Item) {
	if !a.canRetryActivity(job, item) {
		return
	}
	if job.Kind == taskhistory.KindConversion {
		a.reopenConversionActivity(job, item)
		return
	}
	lib := a.lib
	if rootID, err := opdsLibraryRootID(lib); err != nil || rootID != item.Activity.LibraryRootID {
		a.toastError(calibre.ErrBookChanged)
		return
	}
	id := strings.TrimPrefix(job.TargetID, catalogPrefix)
	p := a.catalogByID(id)
	wanted := item.Activity.Key
	format := item.SourceFormat
	match := func(r plugin.Result) bool {
		return activityScopedKey(r.ID, format) == wanted && slices.ContainsFunc(r.Formats,
			func(f plugin.Format) bool { return f.Format == format })
	}
	// Reuse only results of this exact, currently configured catalog.
	for _, d := range a.downloads {
		if d.plugin == p && match(d.result) {
			a.startBookDownload(p, d.result, format, job.ID)
			return
		}
	}
	if a.cp.id == id {
		for _, feed := range a.cp.feeds {
			for _, entry := range feed.items {
				if match(entry.result) {
					a.startBookDownload(p, entry.result, format, job.ID)
					return
				}
			}
		}
	}
	a.run(func() {
		ctx, cancel := context.WithTimeout(context.Background(), catalogRequestTimeout)
		defer cancel()
		page, err := p.Search(ctx, plugin.Query{Text: item.Title})
		a.post(func() {
			if a.lib != lib || a.catalogByID(id) != p {
				return
			}
			if rootID, err := opdsLibraryRootID(lib); err != nil || rootID != item.Activity.LibraryRootID {
				a.toastError(calibre.ErrBookChanged)
				return
			}
			if err == nil {
				for _, result := range page.Items {
					if match(result) {
						a.startBookDownload(p, result, format, job.ID)
						return
					}
				}
			}
			// Many catalogs have no search or publish temporary links.
			// Open the configured catalog so the reader can select the
			// freshly advertised file, never an outdated URL.
			a.jobsOpen = false
			a.openCatalog(id)
			a.toast("%s", locales.TaskHistoryRetryUnavailable())
		})
	})
}

func (a *App) canCancelActivity(job taskhistory.Job) bool {
	if job.Kind == taskhistory.KindOPDS {
		return slices.ContainsFunc(a.downloads, func(d *download) bool { return d.taskID == job.ID && !d.finished })
	}
	s := a.conversion
	return job.Kind == taskhistory.KindConversion && s != nil && s.taskID == job.ID && s.running && s.cancelJob != nil
}

func (a *App) cancelActivity(job taskhistory.Job) {
	if job.Kind == taskhistory.KindOPDS {
		for _, d := range a.downloads {
			if d.taskID == job.ID && !d.finished {
				d.cancel()
				return
			}
		}
	}
	if s := a.conversion; job.Kind == taskhistory.KindConversion && s != nil && s.taskID == job.ID && s.running && s.cancelJob != nil {
		s.cancelJob()
	}
}

func (a *App) openActivityOutput(job taskhistory.Job, item taskhistory.Item) {
	if item.State != taskhistory.Confirmed || item.Activity == nil || item.Activity.Phase != "exported" ||
		!filepath.IsAbs(item.Activity.OutputPath) {
		return
	}
	path := item.Activity.OutputPath
	a.run(func() {
		ok := activityMatches(path, item.Fingerprint, item.Size)
		a.post(func() {
			if ok {
				revealPath(path)
			} else {
				a.toastError(calibre.ErrBookChanged)
			}
		})
	})
}

func (r *activityRun) activityFormat(fallback string) string {
	if r.format != "" {
		return r.format
	}
	return strings.ToUpper(fallback)
}

func (a *App) checkActivityImport(ctx context.Context, lib *calibre.Library, p *plugin.Plugin) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var current bool
	if !a.onMain(ctx, func() {
		current = a.lib == lib && !a.loading && a.pluginByID(p.Manifest.ID) == p
	}) {
		return ctx.Err()
	}
	if !current {
		return calibre.ErrBookChanged
	}
	return nil
}
