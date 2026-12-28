package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/bookconvert"
	"dalibre/internal/calibre"
	"dalibre/internal/taskhistory"
)

type conversionActivityOptions struct {
	SourceLayout string
	PDFLanguage  string
	Layout       string
	OCR          bool
	UseAI        bool
	Pages        []int
}

func (a *App) beginConversionActivity(s *conversionSession, from, to, origin string, req bookconvert.Request) (*activityRun, error) {
	item := taskhistory.Item{SourceFormat: from, Format: to}
	activity := &taskhistory.Activity{Phase: "converting"}
	var err error
	if req.Output != "" {
		activity.OutputPath, err = filepath.Abs(req.Output)
		if err != nil {
			return nil, err
		}
	}
	if s.lib != nil {
		b, err := s.lib.Book(s.book)
		if err != nil {
			return nil, err
		}
		if s.expectedUUID != "" && b.UUID != s.expectedUUID {
			return nil, calibre.ErrBookChanged
		}
		item.BookID, item.BookUUID, item.Title = b.ID, b.UUID, b.Title
		s.expectedUUID = b.UUID
		activity.Key = transferTargetID(b.UUID, strconv.FormatInt(b.ID, 10))
	} else {
		activity.SourcePath, err = filepath.Abs(s.local)
		if err != nil {
			return nil, err
		}
		item.Title = filepath.Base(activity.SourcePath)
		activity.Key = transferTargetID(activity.SourcePath)
	}
	options := conversionActivityOptions{SourceLayout: req.SourceLayout, PDFLanguage: req.PDFLanguage, Layout: req.Layout,
		OCR: req.OCR, UseAI: req.PDFAI != nil, Pages: req.Pages}
	activity.Options, err = json.Marshal(options)
	if err != nil {
		return nil, err
	}
	target := transferTargetID(from, to, activity.OutputPath, string(activity.Options))
	item.Activity = activity
	previous := ""
	if s.previousTask != "" && s.retryKey == activity.Key && s.retryTarget == target {
		previous = s.previousTask
	}
	task, err := a.startActivity(s.lib, taskhistory.KindConversion, target, "", origin, previous, item)
	if err == nil && previous != "" {
		task.expectedInputDigest = s.retryInputDigest
		s.previousTask, s.retryKey, s.retryTarget, s.retryInputDigest = "", "", "", ""
	}
	return task, err
}

func (r *activityRun) prepareConversion(s *conversionSession, req *bookconvert.Request, from string) error {
	source := r.activity.SourcePath
	if s.lib != nil {
		book, err := s.lib.Book(s.book)
		if err != nil {
			return err
		}
		if book.UUID != s.expectedUUID {
			return calibre.ErrBookChanged
		}
		source, err = activityFormatPath(s.lib, book, from)
		if err != nil {
			return err
		}
	}
	hash, err := conversionInputDigest(source)
	if err != nil {
		return err
	}
	if r.expectedInputDigest != "" && hash != r.expectedInputDigest {
		return calibre.ErrBookChanged
	}
	r.activity.InputDigest, r.activity.Workspace = hash, req.Workspace
	if err := r.record(taskhistory.Result{State: taskhistory.Sending}); err != nil {
		return err
	}
	if r.id != "" {
		req.BeforePublish = func(output string) error {
			hash, size, err := calibre.FileFingerprint(output)
			if err != nil {
				return err
			}
			r.activity.Phase = "publishing"
			return r.record(taskhistory.Result{State: taskhistory.Sending, Fingerprint: hash, Size: size})
		}
	}
	return nil
}

func (r *activityRun) conversionProgress(done, total int) {
	r.activity.ProgressDone, r.activity.ProgressTotal = int64(done), int64(total)
	if now := time.Now(); now.Sub(r.lastProgress) >= time.Second || done == total {
		r.lastProgress = now
		_ = r.record(taskhistory.Result{State: taskhistory.Sending})
	}
}

func (r *activityRun) finishConversion(out bookconvert.Result, err error, preview, canceled bool) {
	if err != nil {
		state, reason := taskhistory.Failed, "activity_failed"
		if r.activity.Phase == "publishing" {
			state, reason = taskhistory.Review, "interrupted"
		} else if canceled && r.activity.Workspace == "" {
			state, reason = taskhistory.Canceled, ""
		} else if canceled {
			reason = "interrupted"
		}
		r.report(taskhistory.Result{State: state, Detail: reason})
		return
	}
	if preview {
		r.activity.Phase = "preview"
		if out.Total > 0 {
			r.activity.ProgressDone, r.activity.ProgressTotal = int64(len(out.Saved)), int64(out.Total)
		}
	} else if r.activity.OutputPath != "" {
		r.activity.Phase = "exported"
	} else {
		r.activity.Phase = "added_format"
	}
	r.report(taskhistory.Result{State: taskhistory.Confirmed})
}

func (a *App) reopenConversionActivity(job taskhistory.Job, item taskhistory.Item) {
	var options conversionActivityOptions
	if err := json.Unmarshal(item.Activity.Options, &options); err != nil {
		a.toastError(err)
		return
	}
	lib := a.lib
	if job.Library == taskhistory.LocalScope {
		lib = nil
	}
	currentLibrary := a.lib
	a.run(func() {
		source := item.Activity.SourcePath
		var book *calibre.Book
		var err error
		if lib != nil {
			if item.BookUUID == "" {
				book, err = lib.Book(item.BookID)
			} else {
				book, err = lib.BookByUUID(item.BookUUID)
			}
			if err == nil {
				source, err = activityFormatPath(lib, book, item.SourceFormat)
			}
		}
		// An interrupted task without an input checkpoint may be reopened
		// for review, but has no verified OCR workspace to resume.
		if err == nil && item.Activity.InputDigest != "" {
			hash, readErr := conversionInputDigest(source)
			if readErr != nil || hash != item.Activity.InputDigest {
				err = calibre.ErrBookChanged
			}
		}
		a.post(func() {
			a.refreshConversionRoutes()
			if !a.canRetryActivity(job, item) || a.lib != currentLibrary {
				return
			}
			if err != nil {
				a.toastError(err)
				return
			}
			if source == "" {
				a.toastError(os.ErrNotExist)
				return
			}
			a.jobsOpen = false
			if lib == nil {
				a.openLocalConversion(source)
			} else {
				a.openBookConversion(book, item.SourceFormat)
			}
			s := a.conversion
			if s == nil || s.running || s.lib != lib || (book != nil && s.book != book.ID) {
				return
			}
			s.cancelWorkspaceLoad()
			directions := []string{"horizontal", "vertical-rtl"}
			if item.Format != "" {
				target := slices.Index(s.routes.OutputFormats(item.SourceFormat), item.Format)
				if target < 0 || s.form.selectedSource() != item.SourceFormat {
					s.form.open = false
					a.toastError(errors.New(locales.ConversionUnsupported()))
					return
				}
				s.form.target = target
			}
			s.form.pdfLayout = max(0, slices.Index(directions, options.SourceLayout))
			s.form.pdfLanguage = max(0, slices.Index([]string{"auto", "zh-Hant", "ja"}, options.PDFLanguage))
			s.form.layout = max(0, slices.Index(directions, options.Layout))
			s.form.pdfAI, s.form.ocr = options.UseAI, options.OCR
			s.form.saveCopy = item.Activity.OutputPath != ""
			if len(options.Pages) > 0 {
				pages := make([]string, len(options.Pages))
				for i, page := range options.Pages {
					pages[i] = strconv.Itoa(page)
				}
				s.form.pages = strings.Join(pages, ",")
			}
			s.previousTask, s.retryKey, s.retryTarget, s.retryInputDigest = job.ID, item.Activity.Key, job.TargetID, item.Activity.InputDigest
			if item.SourceFormat == "PDF" {
				if item.Activity.Workspace != "" {
					req, configErr := a.conversionPDFRequest(s, item.Format)
					workspace, pathErr := conversionRequestWorkspace(a.conversionHome, source, req)
					if configErr != nil || pathErr != nil || workspace != item.Activity.Workspace {
						a.conversionError(s, errors.New(locales.ConversionPdfWorkspaceChanged()))
						return
					}
				}
				a.refreshConversionWorkspace(s)
			}
		})
	})
}

func conversionInputDigest(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", calibre.ErrBookChanged
	}
	digest, _, err := calibre.FileFingerprint(path)
	return digest, err
}
