package app

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/calibre"
	"dalibre/internal/edition"
	"dalibre/internal/readerengine"
	"dalibre/internal/readerhost"
	"dalibre/internal/readingstate"
)

const (
	readerStarting = "starting"
	readerReady    = "ready"
	readerError    = "error"

	readerDefaultFont = 100
	readerMinFont     = 70
	readerMaxFont     = 200
)

type readerKey struct {
	library string
	bookID  int64
	format  string
}

func (k readerKey) writingPreferenceKey() string {
	return fmt.Sprintf("%s/%d/%s", k.library, k.bookID, k.format)
}

type appReaders struct {
	recent                      readingShelf
	archiveBusy, confirmRestore bool
	archiveMessage              string
	modelWindow                 *mygo.Window
	ai, dav                     serviceEditor
	windows                     map[readerKey]*bookReader
	store                       *readingstate.Store
	setupErr                    error
	offQuit                     func()
	quitting                    bool
}

type readerChapter struct {
	Label string `json:"label"`
	Href  string `json:"href"`
	Depth int    `json:"depth"`
}

type readerViewState struct {
	FindStep        int    `json:"findStep"`
	FindStepID      uint64 `json:"findStepID"`
	FindRequest     uint64 `json:"findRequest"`
	Locator         string `json:"locator"`
	CitationError   uint64 `json:"citationError"`
	InvalidBookmark string `json:"invalidBookmark"`
	SelectionAction string `json:"selectionAction"`
	SelectionColor  string `json:"selectionColor"`
	NoteSelection   bool   `json:"noteSelection"`
	NoteEvent       struct {
		Serial        uint64
		Action, Color string
		Range         string
		Invalid       bool
	} `json:"noteEvent"`
	SelectionID       uint64          `json:"selectionID"`
	CanReturn         bool            `json:"canReturn"`
	Status            string          `json:"status"`
	Error             string          `json:"error"`
	TOC               []readerChapter `json:"toc"`
	Progress          *float64        `json:"progress"`
	FontSize          int             `json:"fontSize"`
	FixedLayout       bool            `json:"fixedLayout"`
	ActiveHref        string          `json:"activeHref"`
	RightToLeft       bool            `json:"rightToLeft"`
	PageMode          string          `json:"pageMode"`
	WritingMode       string          `json:"writingMode"`
	CanSetWritingMode bool            `json:"canSetWritingMode"`
	DoubleSpread      bool            `json:"doubleSpread"`
}

type bookReader struct {
	find              bookFind
	notes             readerNotes
	quotes            readerQuotes
	tools             readerTools
	parked            *readerTools
	lastTab, tabFocus settingsSection
	unreadReply       bool
	drafts            []assistantState
	history           readerHistory
	bookmarks         readerBookmarks
	a                 *App
	key               readerKey
	book              *calibre.Book
	file              calibre.FormatFile
	format            string
	win               *mygo.Window
	web               *mygo.WebView
	evaluate          func(context.Context, string) (any, error)

	state                        readerViewState
	sidebarDrag                  float32 // Uncommitted width in logical pixels, local to this reader.
	showContents                 bool
	showLayout                   bool
	askDiscard, quitAfterDiscard bool
	session                      *readerhost.Session
	cancelOpen                   context.CancelFunc
	cancel                       context.CancelFunc
	commands                     chan string
	markUpdates                  chan string
	flushDone                    chan struct{}
	closing                      bool
	flushed                      bool
	closed                       bool
}

func (a *App) initReader(settingsPath string) {
	root := ""
	if settingsPath != "" {
		root = filepath.Join(filepath.Dir(settingsPath), "calibreno")
	}
	a.readers = appReaders{
		windows:  make(map[readerKey]*bookReader),
		store:    readingstate.NewStore(root),
		setupErr: readerhost.Register(),
	}
}

// ShutdownReader releases the store after the native window loop finishes.
func (a *App) ShutdownReader() {
	if a.readers.offQuit != nil {
		a.readers.offQuit()
	}
	if a.readers.store != nil {
		_ = a.readers.store.Close()
	}
}

// openBookReader creates or focuses a window for this library, book and format.
// The file is opened and fingerprinted away from the native window thread.
func (a *App) openBookReader(lib *calibre.Library, b *calibre.Book, file calibre.FormatFile) {
	if a.lib != lib || a.readers.quitting {
		return
	}
	library := a.batchKey
	if library == "" {
		library = lib.Root
	}
	format := strings.ToUpper(strings.TrimSpace(file.Format))
	key := readerKey{library: library, bookID: b.ID, format: format}
	if existing := a.readers.windows[key]; existing != nil {
		if existing.win.IsMinimized() {
			existing.win.Restore()
		}
		existing.win.Show()
		existing.win.Focus()
		if existing.state.Status == readerReady {
			existing.recordOpen()
		}
		return
	}

	fontSize := a.settings.ReaderFontSize
	if fontSize == 0 {
		fontSize = readerDefaultFont
	}
	fontSize = min(readerMaxFont, max(readerMinFont, fontSize))
	pageMode := a.settings.ReaderPageMode
	if !validReaderPageMode(pageMode) {
		pageMode = "single"
	}
	writingMode := a.settings.ReaderWritingModes[key.writingPreferenceKey()]
	if !validReaderWritingMode(writingMode) {
		writingMode = "original"
	}
	r := &bookReader{
		a: a, key: key, book: b, file: file, format: format,
		state:        readerViewState{Status: readerStarting, FontSize: fontSize, PageMode: pageMode, WritingMode: writingMode},
		showContents: !a.settings.ReaderContentsHidden,
		commands:     make(chan string, 16),
		markUpdates:  make(chan string, 1),
	}
	r.win = mygo.NewWindow(mygo.WindowOptions{
		Title:           b.Title,
		Width:           1120,
		Height:          820,
		MinWidth:        660,
		MinHeight:       460,
		StateKey:        "book-reader",
		TitleBarStyle:   mygo.TitleBarHiddenInset,
		TitleBarHeight:  56,
		BackgroundColor: "light-dark(#f9f9f8, #111110)",
		Content:         ui.View(r.view),
	})
	a.readers.windows[key] = r
	r.win.OnClose(r.beforeClose)
	r.win.OnClosed(r.onClosed)
	if a.readers.offQuit == nil {
		a.readers.offQuit = mygo.App.OnBeforeQuit(a.flushReadersBeforeQuit)
	}
	if a.readers.setupErr != nil {
		r.fail(a.readers.setupErr)
		return
	}
	if !mygo.WebViewAvailable() {
		r.fail(fmt.Errorf("the reader requires %s", webEngine()))
		return
	}

	source := readerhost.Source{
		Path: file.Path, Format: format, Library: library, BookID: b.ID,
		FontSize: fontSize, PageMode: pageMode, WritingMode: writingMode,
	}
	store := a.readers.store
	ctx, cancel := context.WithCancel(context.Background())
	r.cancelOpen = cancel
	a.run(func() {
		defer cancel()
		s, err := readerhost.Open(ctx, source, readerengine.Assets, store)
		attached := false
		mygo.RunOnMain(func() {
			if r.closed {
				return
			}
			r.cancelOpen = nil
			if err != nil {
				r.fail(err)
				return
			}
			attached = true
			r.attach(s)
		})
		// RunOnMain can drop the callback after the native loop ends.
		if !attached && s != nil {
			_ = s.Close()
		}
	})
}

func (r *bookReader) attach(s *readerhost.Session) {
	r.session = s
	web, err := r.win.NewWebView(mygo.WebViewOptions{
		Page:              mygo.PageOptions{Untrusted: true},
		BackgroundColor:   "#ffffff",
		ScrollToContainer: readerNativeWheel,
	})
	if err != nil {
		r.fail(err)
		return
	}
	r.web = web
	page := web.Page()
	r.evaluate = page.EvalContext
	start, err := s.Attach(page)
	if err != nil {
		r.fail(err)
		return
	}
	page.OnWillNavigate(func(event *mygo.NavigateEvent) {
		if event.URL != start {
			event.PreventDefault()
		}
	})
	page.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions { return nil })
	page.OnDidFailLoad(func(err *mygo.LoadError) {
		if !r.closed && !r.closing {
			r.fail(err)
		}
	})
	if err := page.LoadURL(start); err != nil {
		r.fail(err)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.win.Invalidate()
	ask := ""
	if !edition.Lite {
		ask = locales.ReadingAskAI()
	}
	label, _ := json.Marshal(ask)
	annotate, _ := json.Marshal(map[string]any{
		"note": locales.ReadingAnnotate(), "highlight": locales.ReadingHighlight(), "underline": locales.ReadingLineMark(),
		"more": locales.ReadingMore(), "copy": locales.ReadingCopySelected(), "clear": locales.ReadingClearMark(),
		"highlightColor": r.markColor("highlight"), "underlineColor": r.markColor("underline"), "colors": markColorLabels(),
	})
	go r.watch(ctx, page, string(label), string(annotate))
}

// WebView2 can take longer than a normal heartbeat to initialize a new profile.
// Apply the shorter silence budget only once the book is actually readable.
func readerTimedOut(status string, loading, silence time.Duration) bool {
	if status != readerReady {
		return loading >= time.Minute
	}
	return silence >= 15*time.Second
}

// watch synchronizes native controls with the WebView. Once read, the potentially
// large table of contents does not need to cross the bridge again.
func (r *bookReader) watch(ctx context.Context, page *mygo.Page, askLabel, annotateLabel string) {
	// Detect the first usable page promptly without increasing idle polling.
	tick := time.NewTicker(35 * time.Millisecond)
	defer tick.Stop()
	starting := true
	var last readerViewState
	var lastCompact string
	full := fmt.Sprintf("globalThis.calibrenoReader?.snapshot(true,%s,%s)", askLabel, annotateLabel)
	compact := fmt.Sprintf("globalThis.calibrenoReader?.snapshot(false,%s,%s)", askLabel, annotateLabel)
	started := time.Now()
	lastResponse := started
	for {
		if ctx.Err() != nil {
			return
		}
		includeTOC := last.Status != readerReady
		var state readerViewState
		js := compact
		if includeTOC {
			js = full
		}
		evalCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		raw, err := page.EvalContext(evalCtx, js)
		cancel()
		if jsonString, ok := raw.(string); err == nil && ok {
			if !includeTOC && lastCompact != "" && jsonString == lastCompact {
				// A successful unchanged poll is still a heartbeat. Continue
				// to the command select below, without decoding it again.
				lastResponse = time.Now()
			} else {
				err = json.Unmarshal([]byte(jsonString), &state)
				if !includeTOC && err == nil && state.Status == readerReady {
					lastCompact = jsonString
				} else {
					lastCompact = ""
				}
			}
		}
		if err == nil && state.Status != "" {
			lastResponse = time.Now()
			if !includeTOC {
				state.TOC = last.TOC
			}
			if !reflect.DeepEqual(state, last) {
				last = state
				r.win.Update(func() {
					if !r.closed && !r.closing {
						r.rememberLayout(state)
						previous := r.state
						r.state = state
						if state.Status == readerReady {
							if previous.Status != readerReady {
								r.recordOpen()
								r.refreshNotes()
								r.loadBookmarks()
							}
							if state.FindStepID != 0 && state.FindStepID != previous.FindStepID && r.find.active && r.tools.panel == 0 {
								r.stepFind(state.FindStep)
							}
							if state.FindRequest != 0 && state.FindRequest != previous.FindRequest {
								r.openFind()
							}
							if state.CitationError != previous.CitationError && state.CitationError != 0 {
								if r.find.active && r.tools.panel == 0 {
									r.find.problem = locales.ReadingNoCitation()
								} else {
									r.reportCitationError()
								}
							}
							if state.InvalidBookmark != previous.InvalidBookmark {
								r.bookmarks.invalid = state.InvalidBookmark
							}
							if state.NoteEvent.Serial != previous.NoteEvent.Serial {
								evt := state.NoteEvent
								if evt.Action != "" && !evt.Invalid {
									r.modifyMark(evt.Range, evt.Action, evt.Color)
								} else {
									r.noteEvent(evt.Range, evt.Invalid)
								}
							}
							if state.SelectionID != 0 && previous.SelectionID != state.SelectionID {
								if state.SelectionAction != "" {
									r.quickMark(state.SelectionID, state.SelectionAction, state.SelectionColor)
								} else if state.NoteSelection {
									r.annotateSelection(state.SelectionID)
								} else if !edition.Lite {
									r.askSelection(state.SelectionID)
								}
							}
						}
						if state.Status == readerError {
							if state.Error == "Book is protected by DRM" {
								r.state.Error = locales.ErrorDRM()
							}
							r.releaseResources()
						}
					}
				})
			}
			if state.Status == readerError {
				return
			}
		}
		now := time.Now()
		if starting && (last.Status == readerReady || now.Sub(started) > 3*time.Second) {
			tick.Reset(350 * time.Millisecond)
			starting = false
		}
		if readerTimedOut(last.Status, now.Sub(started), now.Sub(lastResponse)) {
			r.win.Update(func() {
				if !r.closed && !r.closing {
					r.fail(context.DeadlineExceeded)
				}
			})
			return
		}
		var command string
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			continue
		case command = <-r.commands:
		case command = <-r.markUpdates:
		}
		if ctx.Err() != nil {
			return
		}
		call, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, _ = page.EvalContext(call, command)
		cancel()
	}
}

func (r *bookReader) action(script string) {
	if r.closing || r.closed || r.state.Status != readerReady {
		return
	}
	select {
	case r.commands <- "globalThis.calibrenoReader?." + script:
	default:
		// The reader already has pending input from recent key repeats.
	}
}

func (r *bookReader) previous() { r.action("prev()") }
func (r *bookReader) next()     { r.action("next()") }

func (r *bookReader) goTo(href string) {
	if href == "" {
		return
	}
	arg, _ := json.Marshal(href)
	r.action("goTo(" + string(arg) + ")")
}

func (r *bookReader) visitSource(locator, rangeLocator string) {
	// A second citation starts a fresh attempt. Keep unrelated provider
	// and storage errors visible.
	if t := r.assistantTools(); t.bad && t.message == locales.ReadingNoCitation() {
		t.message, t.bad = "", false
	}
	arg, _ := json.Marshal(locator)
	if rangeLocator != "" {
		span, _ := json.Marshal(rangeLocator)
		arg = append(append(arg, ','), span...)
	}
	r.action("visitCitation(" + string(arg) + ")")
}

func (r *bookReader) changeFont(delta int) {
	if !r.state.FixedLayout {
		r.action(fmt.Sprintf("changeFont(%d)", delta))
	}
}

func (r *bookReader) resetFont() {
	if !r.state.FixedLayout {
		r.action(fmt.Sprintf("setFontSize(%d)", readerDefaultFont))
	}
}

func validReaderPageMode(mode string) bool {
	return mode == "single" || mode == "double" || mode == "scroll"
}

func validReaderWritingMode(mode string) bool {
	return mode == "original" || mode == "horizontal" || mode == "vertical"
}

func (r *bookReader) setPageMode(mode string) {
	if !r.state.FixedLayout && validReaderPageMode(mode) {
		r.action(fmt.Sprintf("setPageMode(%q)", mode))
	}
}

func (r *bookReader) setWritingMode(mode string) {
	if r.state.CanSetWritingMode && validReaderWritingMode(mode) {
		r.action(fmt.Sprintf("setWritingMode(%q)", mode))
	}
}

// Remember changes the renderer accepted. Receiving an unchanged setting from
// another open reader must not undo preferences made in this window.
func (r *bookReader) rememberLayout(state readerViewState) {
	if state.Status != readerReady || state.FixedLayout {
		return
	}
	settings := r.a.settings
	changed := false
	if size := state.FontSize; size >= readerMinFont && size <= readerMaxFont && size != r.state.FontSize && size != settings.ReaderFontSize {
		settings.ReaderFontSize = size
		changed = true
	}
	if mode := state.PageMode; validReaderPageMode(mode) && mode != r.state.PageMode && mode != settings.ReaderPageMode {
		settings.ReaderPageMode = mode
		changed = true
	}
	if mode := state.WritingMode; state.CanSetWritingMode && validReaderWritingMode(mode) && mode != r.state.WritingMode {
		key := r.key.writingPreferenceKey()
		if mode == "original" {
			delete(settings.ReaderWritingModes, key)
		} else {
			if settings.ReaderWritingModes == nil {
				settings.ReaderWritingModes = make(map[string]string)
			}
			settings.ReaderWritingModes[key] = mode
		}
		changed = true
	}
	if changed {
		_ = settings.Save()
	}
}

func (r *bookReader) openExternally() {
	path := r.file.Path
	r.a.run(func() {
		if err := mygo.Shell.OpenPath(path); err != nil {
			r.a.post(func() { r.a.toastError(err) })
		}
	})
}

func (r *bookReader) fail(err error) {
	r.state.Status, r.state.Error = readerError, presentError(err)
	r.releaseResources()
	r.win.Invalidate()
}

func (r *bookReader) releaseResources() {
	if r.cancelOpen != nil {
		r.cancelOpen()
		r.cancelOpen = nil
	}
	r.stopWatching()
	r.evaluate = nil
	if web := r.web; web != nil {
		r.web = nil
		web.Destroy()
	}
	if r.session != nil {
		_ = r.session.Close()
		r.session = nil
	}
}

func (r *bookReader) stopWatching() {
	r.find.stop()
	r.quotes.reset()
	r.releaseBook()
	r.closeTools()
	if r.parked != nil {
		r.parked.stop()
		r.parked = nil
	}
	r.drafts, r.history, r.bookmarks = nil, readerHistory{}, readerBookmarks{}
	if r.notes.cancelIndex != nil {
		r.notes.cancelIndex()
	}
	r.notes = readerNotes{}
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	// Queued underlines can contain every saved locator. The watcher may
	// still be exiting, so drain its buffers without closing the channels.
	for {
		select {
		case <-r.commands:
		case <-r.markUpdates:
		default:
			return
		}
	}
}

func (r *bookReader) onClosed() {
	r.closed = true
	r.releaseResources()
	r.state.TOC = nil
	if r.a.readers.windows[r.key] == r {
		delete(r.a.readers.windows, r.key)
		if !r.a.readers.quitting {
			r.a.loadReadingShelf()
		}
	}
}

func (r *bookReader) canFlush() bool {
	return !r.closed && !r.flushed && r.web != nil && r.state.Status == readerReady
}

// Check every reader before starting any shutdown flush. Once flushing
// starts, the in-memory draft and its source can no longer be recovered.
func (r *bookReader) needsNoteDecision() bool {
	if r.closed || r.closing || r.tools.panel != sectionNotes || !r.notes.editing() {
		return false
	}
	r.tools.message, r.tools.bad = locales.ReadingNoteBusy(), true
	if r.win != nil {
		if r.win.IsMinimized() {
			r.win.Restore()
		}
		r.win.Show()
		r.win.Focus()
		r.win.Invalidate()
	}
	return true
}

func (r *bookReader) beforeClose(event *mygo.CloseEvent) {
	if r.needsNoteDecision() || r.needsDraftDecision(false) {
		event.PreventDefault()
		return
	}
	if !r.canFlush() {
		return
	}
	event.PreventDefault()
	r.beginCloseFlush()
}

func (r *bookReader) beginCloseFlush() <-chan struct{} {
	if r.flushDone != nil {
		return r.flushDone
	}
	r.closing = true
	r.stopWatching()
	page := r.web.Page()
	done := make(chan struct{})
	r.flushDone = done
	go func() {
		defer close(done)
		layout := flushReader(page)
		mygo.RunOnMain(func() { r.closeAfterFlush(layout) })
	}()
	return done
}

func (r *bookReader) closeAfterFlush(layout readerViewState) {
	if !r.closed {
		r.rememberLayout(layout)
		r.flushed = true
		r.win.Close()
	}
}

// flushReader waits briefly for the current page turn and its last write. Its
// return value captures a layout adjustment made just before closing.
func flushReader(page *mygo.Page) readerViewState {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	value, _ := page.EvalContext(ctx, "globalThis.calibrenoReader?.finish()")
	var layout readerViewState
	if encoded, ok := value.(string); ok {
		_ = json.Unmarshal([]byte(encoded), &layout)
	}
	return layout
}

// OnBeforeQuit fires before native window closure. Flush all open readers in
// parallel and then resume the quit through the rest of the app.
func (a *App) flushReadersBeforeQuit(event *mygo.QuitEvent) {
	if a.readers.quitting {
		event.PreventDefault()
		return
	}
	for _, r := range a.readers.windows {
		if r.needsNoteDecision() || r.needsDraftDecision(true) {
			event.PreventDefault()
			return
		}
	}
	var pending []<-chan struct{}
	for _, r := range a.readers.windows {
		if r.canFlush() {
			pending = append(pending, r.beginCloseFlush())
		}
	}
	if len(pending) == 0 {
		return
	}
	event.PreventDefault()
	a.readers.quitting = true
	go func() {
		for _, done := range pending {
			<-done
		}
		mygo.RunOnMain(func() {
			a.readers.quitting = false
			mygo.App.Quit()
		})
	}()
}
