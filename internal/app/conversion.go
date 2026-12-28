package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/bookconvert"
	"dalibre/internal/calibre"
)

type conversionSession struct {
	routes bookconvert.Capabilities // keep target indexes stable while the dialog is open
	form   conversionDialogState
	pdf    pdfReviewState

	lib    *calibre.Library
	book   int64
	local  string
	onEPUB func()

	workspace     string
	pdfSource     string
	recognition   bookconvert.PDFRecognition
	loadPage      context.CancelFunc
	loadWorkspace context.CancelFunc
	cancelJob     context.CancelFunc
	jobDone       <-chan struct{}
	pageGen       uint64
	workGen       uint64
	picking       bool
	running       bool
	configuringAI bool

	taskID, previousTask, retryKey, retryTarget string
	expectedUUID                                string
	retryInputDigest                            string
}

// Cache only for UI rendering. Refresh on explicit actions and check again
// in the engine before executing, including for CLI and MCP clients.
type conversionProbe struct {
	engine bookconvert.Engine
	routes bookconvert.Capabilities
}

func (a *App) refreshConversionRoutes() bookconvert.Capabilities {
	if a.conversionHome == "" {
		return bookconvert.Capabilities{}
	}
	routes := a.conversionEngine.Capabilities()
	a.conversionProbe = &conversionProbe{engine: a.conversionEngine, routes: routes}
	return routes
}

func (a *App) conversionRoutes() bookconvert.Capabilities {
	if a.conversionHome == "" {
		return bookconvert.Capabilities{}
	}
	if a.conversionProbe == nil || a.conversionProbe.engine != a.conversionEngine {
		return a.refreshConversionRoutes()
	}
	return a.conversionProbe.routes
}

func (a *App) conversionEnabled() bool {
	return a.conversionRoutes().Available()
}

func conversionSources(formats []string, routes bookconvert.Capabilities) []string {
	return slices.DeleteFunc(slices.Clone(formats), func(format string) bool {
		return len(routes.OutputFormats(format)) == 0
	})
}

func (a *App) conversionMenuItem(m *ui.Menu, b *calibre.Book, source string) {
	sources := conversionSources(b.Formats, a.conversionRoutes())
	if len(sources) == 0 || source != "" && !slices.Contains(sources, source) {
		return
	}
	if m.Item(locales.ConversionTitle()).Icon(icons.Menu(icons.Replace)).Disabled(!a.libraryReady()).Chosen() {
		a.openBookConversion(b, source)
	}
}

func (a *App) openBookConversion(b *calibre.Book, preferred string) {
	if !a.libraryReady() || b == nil {
		return
	}
	current := a.byID[b.ID]
	if current == nil || current.UUID != b.UUID {
		a.toastError(calibre.ErrBookChanged)
		return
	}
	b = current
	routes := a.refreshConversionRoutes()
	sources := conversionSources(b.Formats, routes)
	if len(sources) == 0 || preferred != "" && !slices.Contains(sources, preferred) {
		a.toastError(errors.New(locales.ConversionUnsupported()))
		return
	}
	s := &conversionSession{
		routes: routes, lib: a.lib, book: b.ID, expectedUUID: b.UUID,
		form: conversionDialogState{open: true, title: b.Title, sources: sources, formats: slices.Clone(b.Formats),
			source: max(0, slices.Index(sources, preferred)), isBook: true, pages: "1"},
	}
	a.openConversion(s)
}

func (a *App) chooseLocalConversion() {
	if !a.canChooseFiles() {
		return
	}
	extensions := a.refreshConversionRoutes().Sources()
	if len(extensions) == 0 {
		a.toastError(errors.New(locales.ConversionUnsupported()))
		return
	}
	generation := a.loadGen
	for i, format := range extensions {
		extensions[i] = strings.ToLower(format)
	}
	options := mygo.OpenDialogOptions{
		Parent: a.win, Title: locales.ConversionLocal(),
		Filters: []mygo.FileFilter{{Name: locales.ConversionFiles(), Extensions: extensions}},
	}
	a.run(func() {
		files, err := mygo.Dialog.Open(options)
		a.post(func() {
			if a.loadGen != generation || a.loading || a.anyDialog() {
				return
			}
			if err != nil {
				a.toastError(err)
			} else if len(files) > 0 && a.busy == "" {
				a.openLocalConversion(files[0])
			}
		})
	})
}

func (a *App) openLocalConversion(file string) {
	format := strings.ToUpper(strings.TrimPrefix(filepath.Ext(file), "."))
	routes := a.refreshConversionRoutes()
	if len(routes.OutputFormats(format)) == 0 {
		a.toastError(errors.New(locales.ConversionUnsupported()))
		return
	}
	a.openConversion(&conversionSession{
		routes: routes, local: file,
		form: conversionDialogState{open: true, title: filepath.Base(file), sources: []string{format}, pages: "1"},
	})
}

func (a *App) openConversion(s *conversionSession) {
	if a.conversion != nil {
		a.conversion.cancelWorkspaceLoad()
	}
	a.conversion = s
	if s.form.selectedSource() == "PDF" {
		a.refreshConversionWorkspace(s)
	}
}

func (s *conversionSession) pdfPath() (string, error) {
	if s.lib == nil {
		return s.local, nil
	}
	b, err := s.lib.Book(s.book)
	if err != nil {
		return "", err
	}
	details, err := s.lib.Details(b)
	if err != nil {
		return "", err
	}
	for _, file := range details.Files {
		if file.Format == "PDF" {
			return s.lib.ResolveLibraryFile(file.Path)
		}
	}
	return "", os.ErrNotExist
}

// The original path and version select a checkpoint across app restarts.
// The worker verifies the PDF's content digest before reusing any page.
func conversionWorkspace(home, source string) (string, error) {
	info, err := os.Stat(source)
	if err != nil {
		return "", err
	}
	file, err := filepath.Abs(source)
	if err != nil {
		return "", err
	}
	key := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%d", strings.ToLower(file), info.Size(), info.ModTime().UnixNano()))
	return filepath.Join(home, "pdf", fmt.Sprintf("%x", key)), nil
}

func conversionRequestWorkspace(home, source string, req bookconvert.Request) (string, error) {
	workspace, err := conversionWorkspace(home, source)
	options := req.PDFRecognition()
	if err != nil || req.PDFAI == nil && options == (bookconvert.Request{}).PDFRecognition() {
		return workspace, err
	}
	backend, endpoint, model := "local", "", ""
	if req.PDFAI != nil {
		backend, endpoint, model = "ai", req.PDFAI.Endpoint, req.PDFAI.Model
	}
	key := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%s\x00%s\x00%t",
		endpoint, model, options.Layout, options.Language, options.ForceOCR))
	return filepath.Join(workspace, fmt.Sprintf("%s-%x", backend, key)), nil
}

func (a *App) conversionPDFRequest(s *conversionSession, target string) (bookconvert.Request, error) {
	req := s.form.requestOptions(target)
	if s.form.selectedSource() == "PDF" && s.form.pdfAI {
		cfg, err := a.pdfAccess().config()
		if err != nil {
			return req, errors.New(locales.ConversionPdfAIConfigure())
		}
		req.PDFAI = &cfg
	}
	return req, nil
}

func (a *App) refreshConversionWorkspace(s *conversionSession) {
	s.cancelWorkspaceLoad()
	s.form.reviewAvailable = false
	s.pdfSource, s.workspace, s.pdf.summary = "", "", bookconvert.PDFWorkspaceSummary{}
	s.workGen++
	home := a.conversionHome
	gen := s.workGen
	req, err := a.conversionPDFRequest(s, "")
	if err != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.loadWorkspace = cancel
	a.run(func() {
		defer cancel()
		source, err := s.pdfPath()
		if err != nil {
			return
		}
		workspace, err := conversionRequestWorkspace(home, source, req)
		if err != nil {
			return
		}
		recognition := req.PDFRecognition()
		summary, err := bookconvert.ReadPDFWorkspace(ctx, workspace, recognition)
		if err != nil {
			return
		}
		a.post(func() {
			if a.conversion != s || s.workGen != gen {
				return
			}
			s.loadWorkspace = nil
			a.showConversionWorkspace(s, source, workspace, recognition, summary)
		})
	})
}

func (s *conversionSession) cancelWorkspaceLoad() {
	if s.loadWorkspace != nil {
		s.loadWorkspace()
		s.loadWorkspace = nil
	}
}

func (a *App) showConversionWorkspace(s *conversionSession, source, workspace string, recognition bookconvert.PDFRecognition, summary bookconvert.PDFWorkspaceSummary) {
	s.pdfSource, s.workspace = source, workspace
	s.recognition = recognition
	s.pdf.summary = summary
	s.form.reviewAvailable = summary.Total > 0
}

func (a *App) conversionDialogs(c *ui.Context) {
	s := a.conversion
	if s == nil {
		return
	}
	if !s.form.open && !s.pdf.open && !s.running && !s.picking {
		s.cancelWorkspaceLoad()
		a.conversion = nil
		return
	}
	if s.configuringAI && a.settingsOpen {
		return
	}
	s.configuringAI = false
	busy := s.running || s.picking
	progress := ""
	if s.running {
		progress = a.busy
		if a.busyTotal > 0 {
			progress = locales.MainBusyProgress(a.busy, a.busyDone, a.busyTotal)
		}
	}
	if s.pdf.open {
		pdfReviewDialog(c, &s.pdf, busy, progress, func(page int) { a.loadConversionPDFPage(s, page) },
			func(pages []int) { a.startConversion(s, "", "", pages) },
			func() { a.backToConversion(s) }, a.busyStop)
		return
	}
	model := ""
	if req, _ := a.conversionPDFRequest(s, ""); req.PDFAI != nil {
		model = req.PDFAI.Model
	}
	conversionDialog(c, &s.form, conversionDialogCallbacks{
		busy: busy, progress: progress, targets: s.routes.OutputFormats, cancelWork: a.busyStop,
		pdfAIModel: model, pdfAISaving: a.pdfAIEdit.saving,
		configureAI: func() {
			s.configuringAI = true
			a.openSettings(sectionPDFAI)
		},
		refreshPDF: func() { a.refreshConversionWorkspace(s) },
		submit:     func() { a.submitConversion(s) },
		preview: func() {
			if pages, err := s.form.selectedPages(); err == nil && len(pages) > 0 {
				a.startConversion(s, "", "", pages)
			}
		},
		review: func() { a.openConversionPDF(s) },
	})
}

func (a *App) submitConversion(s *conversionSession) {
	target := s.form.selectedTarget(s.routes.OutputFormats)
	if target == "" || s.running || s.picking || a.busy != "" {
		return
	}
	if _, err := a.conversionPDFRequest(s, target); err != nil {
		a.conversionError(s, err)
		return
	}
	if s.form.writesToLibrary(target) {
		a.startConversion(s, target, "", nil)
		return
	}
	ext := "." + strings.ToLower(target)
	name := strings.TrimSuffix(s.form.title, filepath.Ext(s.local))
	if s.form.selectedSource() == target {
		name += " - " + locales.ConversionCopySuffix()
	}
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	options := mygo.SaveDialogOptions{
		Parent: a.win, Title: locales.ConversionToCopy(), DefaultPath: name + ext,
		Filters: []mygo.FileFilter{{Name: target, Extensions: []string{strings.TrimPrefix(ext, ".")}}},
	}
	if s.local != "" {
		options.DefaultPath = filepath.Join(filepath.Dir(s.local), options.DefaultPath)
	}
	s.picking = true
	a.run(func() {
		output, err := mygo.Dialog.Save(options)
		a.post(func() {
			s.picking = false
			if a.conversion != s || !s.form.open {
				return
			}
			if err != nil {
				a.conversionError(s, err)
				return
			}
			if output == "" {
				return
			}
			if filepath.Ext(output) == "" {
				output += ext
			}
			if !strings.EqualFold(filepath.Ext(output), ext) {
				s.form.err = locales.ConversionExpectedExtension(ext)
				return
			}
			a.startConversion(s, target, output, nil)
		})
	})
}

func (a *App) startConversion(s *conversionSession, target, output string, pages []int) {
	if a.conversion != s || a.busy != "" || s.running || (s.lib != nil && (s.lib != a.lib || a.loading)) {
		return
	}
	source := s.form.selectedSource()
	if source == "PDF" && s.form.pdfAI && a.pdfAIEdit.saving {
		return
	}
	// Only a page-recognition job may omit the target format.
	pagesOnly := len(pages) > 0
	if pagesOnly != (target == "") || !a.refreshConversionRoutes().Supports(source, target) {
		a.conversionError(s, errors.New(locales.ConversionUnsupported()))
		return
	}
	req, err := a.conversionPDFRequest(s, target)
	if err != nil {
		a.conversionError(s, err)
		return
	}
	req.Input, req.Output, req.Pages = s.local, output, pages
	task, err := a.beginConversionActivity(s, source, target, "desktop", req)
	if err != nil {
		a.conversionError(s, err)
		return
	}
	s.taskID = task.id
	access := a.pdfAccess()
	reviewWorkspace := ""
	if s.pdf.open {
		reviewWorkspace = s.workspace
	}
	s.form.err = ""
	s.running = true
	s.workGen++
	s.cancelWorkspaceLoad()
	if s.loadPage != nil {
		s.loadPage()
		s.loadPage = nil
	}
	s.pageGen++
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.cancelJob, s.jobDone = cancel, done
	a.busy, a.busyDone, a.busyTotal, a.busyStop = locales.ConversionBusy(), 0, 0, cancel
	engine, home := a.conversionEngine, a.conversionHome
	progress := a.conversionReporter(s, task, nil)
	a.run(func() {
		defer cancel()
		var pdfFile string
		var err error
		if source == "PDF" {
			pdfFile, err = s.pdfPath()
			if err == nil {
				req.Workspace, err = conversionRequestWorkspace(home, pdfFile, req)
			}
			if err == nil && reviewWorkspace != "" && req.Workspace != reviewWorkspace {
				req.Workspace = ""
				err = errors.New(locales.ConversionPdfWorkspaceChanged())
			}
			if err == nil && req.PDFAI != nil {
				req.PDFAIKey, err = access.key()
			}
		}
		var out bookconvert.Result
		if err == nil {
			err = task.prepareConversion(s, &req, source)
		}
		if err == nil {
			if s.lib == nil {
				out, err = engine.Convert(ctx, req, progress)
			} else {
				out, err = engine.ConvertBook(ctx, s.lib, s.book, source, target, req, progress)
			}
		}
		var summary bookconvert.PDFWorkspaceSummary
		recognition := req.PDFRecognition()
		if req.Workspace != "" && (len(pages) > 0 || err != nil) {
			summary, _ = bookconvert.ReadPDFWorkspace(context.Background(), req.Workspace, recognition)
		}
		task.finishConversion(out, err, len(pages) > 0, errors.Is(err, context.Canceled))
		close(done)
		a.post(func() {
			s.running = false
			a.busy, a.busyDone, a.busyTotal, a.busyStop = "", 0, 0, nil
			if a.conversion != s {
				return
			}
			if summary.Total > 0 {
				a.showConversionWorkspace(s, pdfFile, req.Workspace, recognition, summary)
			}
			if err != nil {
				if errors.Is(err, context.Canceled) {
					a.toast("%s", locales.ErrorCancelled())
				} else {
					a.conversionError(s, err)
				}
				if s.pdf.open {
					a.loadConversionPDFPage(s, s.pdf.page)
				}
				return
			}
			if len(pages) > 0 {
				s.pdf.page = pages[0]
				a.openConversionPDF(s)
				return
			}
			a.completeConversion(s, target, output, out.Warnings)
		})
	})
}

// ShutdownConversion cancels native workers before the application exits.
// PDF pages already written by the worker are available on the next launch.
func (a *App) ShutdownConversion() {
	s := a.conversion
	if s == nil {
		return
	}
	s.cancelWorkspaceLoad()
	if s.loadPage != nil {
		s.loadPage()
	}
	if s.cancelJob != nil {
		s.cancelJob()
		select {
		case <-s.jobDone:
		case <-time.After(4 * time.Second):
		}
	}
}

func (a *App) conversionError(s *conversionSession, err error) {
	s.form.err = presentError(err)
	if s.pdf.open || s.form.err != err.Error() {
		a.toastErrorSummary(locales.ConversionFailed(), err)
	}
}

func (a *App) completeConversion(s *conversionSession, format, output string, warnings bool) {
	s.form.open, s.pdf.open = false, false
	message := locales.ConversionFinished(format)
	if warnings {
		message = locales.ConversionFinishedWarnings(format)
	}
	if output != "" {
		a.toasts = append(a.toasts, toastMsg{text: message, action: locales.CommonShowInFolder(), onAction: func() { revealPath(output) }})
		return
	}
	if a.lib == s.lib && format == "EPUB" && s.onEPUB != nil {
		a.reload(func() {
			a.toasts = append(a.toasts, toastMsg{text: message, action: locales.WeReadSendAction(), onAction: s.onEPUB})
		})
		return
	}
	a.toast("%s", message)
	if a.lib == s.lib {
		a.reload(nil)
	}
}

func (a *App) openConversionPDF(s *conversionSession) {
	if s.pdf.summary.Total == 0 {
		return
	}
	page := s.pdf.page
	if page < 1 || page > s.pdf.summary.Total {
		page = 1
		if saved := s.pdf.summary.Saved; len(saved) > 0 {
			page = saved[0]
		}
	}
	s.pdf.title, s.pdf.open, s.form.open = s.form.title, true, false
	a.loadConversionPDFPage(s, page)
}

func (a *App) backToConversion(s *conversionSession) {
	if s.loadPage != nil {
		s.loadPage()
		s.loadPage = nil
	}
	s.pageGen++
	s.pdf.open, s.form.open = false, true
}

func (a *App) loadConversionPDFPage(s *conversionSession, page int) {
	if page < 1 || page > s.pdf.summary.Total {
		return
	}
	if s.loadPage != nil {
		s.loadPage()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.loadPage = cancel
	s.pageGen++
	gen := s.pageGen
	s.pdf.page, s.pdf.loading = page, true
	s.pdf.preview = nil
	s.pdf.record, s.pdf.loadError, s.pdf.previewError = bookconvert.PDFPage{}, "", ""
	source, workspace, total := s.pdfSource, s.workspace, s.pdf.summary.Total
	recognition := s.recognition
	engine, home := a.conversionEngine, a.conversionHome
	a.run(func() {
		defer cancel()
		record, readErr := bookconvert.ReadPDFPage(workspace, page, total, recognition)
		current := func() bool { return a.conversion == s && s.pdf.open && s.pageGen == gen }
		publishText := func() {
			s.pdf.record = record
			if readErr != nil {
				s.pdf.loadError = presentError(readErr)
			}
		}
		preview := record.Preview
		previewErr := record.PreviewError
		if preview == nil && ctx.Err() == nil {
			a.post(func() {
				if current() {
					publishText()
				}
			})
			key, err := conversionWorkspace(home, source)
			if err != nil {
				previewErr = err
			} else if key != workspace && key != filepath.Dir(workspace) {
				previewErr = calibre.ErrBookChanged
			} else {
				preview, previewErr = engine.RenderPDFPreview(ctx, source, page)
			}
		}
		var bitmap *ui.Bitmap
		if preview != nil {
			bitmap = ui.NewBitmap(preview)
		}
		if ctx.Err() != nil {
			return
		}
		a.post(func() {
			if !current() {
				return
			}
			s.pdf.loading, s.pdf.preview = false, bitmap
			publishText()
			if previewErr != nil {
				s.pdf.previewError = locales.ConversionPDFPreviewUnavailable()
			}
		})
	})
}

type conversionProgress struct {
	line   []byte
	onPage func(done, total int)
}

func (a *App) conversionReporter(s *conversionSession, task *activityRun, report func(int, int)) *conversionProgress {
	job := s.workGen
	var uiUpdates progressThrottle
	return &conversionProgress{onPage: func(done, total int) {
		task.conversionProgress(done, total)
		if report != nil {
			report(done, total)
		}
		if uiUpdates.due(time.Now(), done, total) {
			a.post(func() {
				if a.conversion == s && s.running && s.workGen == job {
					a.busyDone, a.busyTotal = done, total
				}
			})
		}
	}}
}

func (p *conversionProgress) Write(data []byte) (int, error) {
	n := len(data)
	for len(data) > 0 {
		part, rest, end := bytes.Cut(data, []byte{'\n'})
		if len(p.line)+len(part) < 256 {
			p.line = append(p.line, part...)
		}
		if end {
			var done, total int
			if parsed, _ := fmt.Sscanf(string(p.line), "PDF %d/%d", &done, &total); parsed == 2 && done >= 1 && done <= total {
				p.onPage(done, total)
			}
			p.line = p.line[:0]
		}
		data = rest
	}
	return n, nil
}
