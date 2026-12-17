package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/bookconvert"
	"dalibre/internal/mcp"
)

func (h mcpHost) ConversionOptions(ctx context.Context) (mcp.ConversionOptions, error) {
	if err := ctx.Err(); err != nil {
		return mcp.ConversionOptions{}, err
	}
	a := h.a
	if !bookconvert.Supported() {
		return mcp.ConversionOptions{Reason: "Native conversion currently requires Windows x64."}, nil
	}
	if a.conversionHome == "" {
		return mcp.ConversionOptions{Reason: "The app's conversion storage is unavailable."}, nil
	}
	engine := a.conversionEngine
	folder := engine.Directory
	if folder == "" {
		folder = bookconvert.DefaultDirectory()
	}
	bundled := folder != "" &&
		runtimeFilePresent(folder, "electron", "electron.exe") &&
		runtimeFilePresent(folder, "engine", "main.js")
	pdf := bundled && runtimeFilePresent(folder, "pdf-ocr", "pdf-ocr.exe")
	kindle := bundled && runtimeFilePresent(folder, "kindle-runtime", "mobitool.exe")
	options := mcp.ConversionOptions{Routes: map[string][]string{}}
	for _, source := range []string{"EPUB", "TXT", "FB2", "PDF", "MOBI", "AZW3"} {
		for _, target := range bookconvert.OutputFormats(source) {
			switch {
			case source == target:
				continue // A library entry already has this format.
			case target == "AZW3":
				if engine.KindleCache == "" {
					continue
				}
			case !bundled, source == "PDF" && !pdf, (source == "MOBI" || source == "AZW3") && !kindle:
				continue
			}
			options.Routes[source] = append(options.Routes[source], target)
		}
	}
	options.Available = len(options.Routes) > 0
	if !options.Available {
		options.Reason = "The native conversion runtime is missing."
	}
	return options, nil
}

func runtimeFilePresent(folder, subfolder, name string) bool {
	info, err := os.Stat(filepath.Join(folder, subfolder, name))
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

// ConvertBook reserves the desktop conversion slot to serialize native jobs
// and keep the selected library open while the worker is running.
func (h mcpHost) ConvertBook(ctx context.Context, req mcp.ConversionRequest, report func(done, total int)) (bookconvert.Result, error) {
	options, err := h.ConversionOptions(ctx)
	if err != nil {
		return bookconvert.Result{}, err
	}
	if !options.Available {
		return bookconvert.Result{}, errors.New(options.Reason)
	}
	if !slices.Contains(options.Routes[req.From], req.To) {
		return bookconvert.Result{}, fmt.Errorf("conversion %s → %s is unavailable", req.From, req.To)
	}

	a := h.a
	type outcome struct {
		result bookconvert.Result
		err    error
	}
	result := make(chan outcome, 1)
	started := make(chan struct{})
	a.post(func() {
		close(started)
		if err := ctx.Err(); err != nil {
			result <- outcome{err: err}
			return
		}
		if !a.settings.MCP.AllowsChanges() {
			result <- outcome{err: errors.New("Calibreno MCP is read-only")}
			return
		}
		if a.loading || a.lib == nil || a.libID == "" || a.libID != req.LibraryID {
			result <- outcome{err: errors.New("the current library changed; check get_library_context again")}
			return
		}
		if current := a.conversion; a.busy != "" || current != nil && (current.running || current.picking || current.form.open || current.pdf.open) {
			result <- outcome{err: errors.New("Calibreno is busy or its conversion dialog is open")}
			return
		}
		jobCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		s := &conversionSession{lib: a.lib, book: req.BookID, running: true, cancelJob: cancel, jobDone: done}
		options := mcpConversionOptions(req)
		task, err := a.beginConversionActivity(s, req.From, req.To, "mcp", options)
		if err != nil {
			cancel()
			result <- outcome{err: err}
			return
		}
		s.taskID = task.id
		a.conversion = s
		a.busy, a.busyDone, a.busyTotal, a.busyStop = locales.ConversionBusy(), 0, 0, cancel
		engine, home := a.conversionEngine, a.conversionHome
		progress := &conversionProgress{onPage: func(done, total int) {
			task.conversionProgress(done, total)
			if report != nil {
				report(done, total)
			}
			a.post(func() {
				if a.conversion == s && s.running {
					a.busyDone, a.busyTotal = done, total
				}
			})
		}}
		a.run(func() {
			defer cancel()
			out, err := convertLibraryBook(jobCtx, engine, home, s, req, options, task, progress)
			task.finishConversion(out, err, len(req.Pages) > 0, errors.Is(err, context.Canceled))
			close(done)
			a.post(func() {
				if a.conversion != s {
					return
				}
				a.conversion = nil
				a.busy, a.busyDone, a.busyTotal, a.busyStop = "", 0, 0, nil
				if err == nil && len(req.Pages) == 0 && a.lib == s.lib {
					a.completeConversion(s, req.To, "", out.Warnings)
				}
			})
			result <- outcome{out, err}
		})
	})

	// A canceled call may be queued before the window can dispatch it. Once
	// it starts, wait for the real worker result so a committed format is
	// never reported as canceled.
	select {
	case <-started:
	case <-ctx.Done():
		select {
		case <-started:
		default:
			return bookconvert.Result{}, ctx.Err()
		}
	}
	out := <-result
	return out.result, out.err
}

func mcpConversionOptions(req mcp.ConversionRequest) bookconvert.Request {
	return bookconvert.Request{
		SourceLayout: req.SourceLayout,
		PDFLanguage:  req.PDFLanguage,
		OCR:          req.OCR,
		Pages:        req.Pages,
	}
}

func convertLibraryBook(ctx context.Context, engine bookconvert.Engine, home string, s *conversionSession, req mcp.ConversionRequest, options bookconvert.Request, task *activityRun, progress *conversionProgress) (bookconvert.Result, error) {
	if req.From == "PDF" {
		file, err := s.pdfPath()
		if err != nil {
			return bookconvert.Result{}, err
		}
		options.Workspace, err = conversionRequestWorkspace(home, file, options)
		if err != nil {
			return bookconvert.Result{}, err
		}
	}
	if err := task.prepareConversion(s, &options, req.From); err != nil {
		return bookconvert.Result{}, err
	}
	return engine.ConvertBook(ctx, s.lib, s.book, req.From, req.To, options, progress)
}
