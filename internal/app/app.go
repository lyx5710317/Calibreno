package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/batch"
	"dalibre/internal/bookconvert"
	"dalibre/internal/calibre"
	"dalibre/internal/catalog"
	"dalibre/internal/kindleconvert"
	"dalibre/internal/localhandoff"
	"dalibre/internal/plugin"
	"dalibre/internal/settings"
	"dalibre/internal/taskhistory"
)

// App is the state the window shows. Every widgets.Field is read and written on
// the main thread; work on disk runs in goroutines that hand their results
// back through post.
const Name = "Calibreno"

type App struct {
	errorDetails     string
	errorDetailsOpen bool
	win              *mygo.Window
	post             func(func()) // runs fn on the main thread and rebuilds
	run              func(func()) // runs fn in the background
	// trash takes removed books' folders; nil keeps them in the library's
	// trash folder, as tests do.
	trash func(path string) error
	// open opens a library; tests open real libraries read-only.
	open func(root string) (*calibre.Library, error)

	kindleConverter kindleconvert.Converter
	kindleBackupDir string
	clipDir         string
	backups         *backupDialog
	clips           *clipDialog

	agentServices
	settings *settings.Settings

	lib     *calibre.Library
	libID   string // lib's id, as in its book links
	loading bool
	// linkWait is the book link waiting for its library to open.
	linkWait      bookRef
	inboxLinkWait bool
	// links are book links that came before the window.
	links []string
	// loadingRoot is the library being opened; loadGen tells an open the
	// user cancelled from the current one.
	loadingRoot        string
	loadGen            int
	libraryOpenWaiting bool // the requested library can open after pending book edits
	// loadErr says why the last library didn't open, loadErrDetail what to
	// do about it; the welcome screen shows them.
	loadErr, loadErrDetail func() string
	welcome                welcomeState
	imports                []importRequest
	batchKey               string
	batchStore             *batch.Store
	batchRecovery          batchRecoveryView
	batch                  batchView
	books                  []*calibre.Book
	byID                   map[int64]*calibre.Book
	ratingChanges          bookFieldChanges[int]
	statusChanges          bookFieldChanges[calibre.BookStatus]
	reloading              *libraryReload
	counts                 catalog.Counts
	bookTypes              []calibre.BookType
	version                int // identifies the snapshot used by reports and async details
	booksTime              time.Time

	query        catalog.Query
	listCache    catalog.View
	pickers      []filterPicker
	pickerLocale string
	// curID is the book the detail panel shows. cur is its row in shown,
	// which the grid and table move; curAt and curList are what cur was last
	// set to and for which rows, so a move is told from a stale index.
	curID      int64
	cur        int
	curAt      int
	curList    []*calibre.Book
	chosen     ui.Selection[int64]
	grid       ui.GridState
	gridBounds ui.Rect // where the grid stood in the last frame
	table      ui.ListState
	tableSort  ui.SortOrder
	// tableLayout is the column layout table was last given.
	tableLayout ui.TableLayout
	sectionsOn  map[string]bool
	// detailPanelOverride is the window's temporary visibility choice, if any.
	detailPanelOverride *bool
	// savingSettings is set while saveSettingsSoon waits to save.
	savingSettings bool

	details    map[int64]*calibre.Details
	detailsReq map[int64]error // present while loading or awaiting an explicit retry
	covers     *coverCache

	// dialogs
	editOpen        bool
	edit            editState
	fetch           fetchState // the Edit metadata dialog's Fetch metadata step
	deleteOpen      bool
	deleteIDs       []int64
	jobsOpen        bool
	taskHistory     *taskhistory.Store
	taskHistoryView taskHistoryView
	health          libraryHealthState
	healthOpen      bool
	healthFilter    healthFilter
	// sharingOpen shows the Sharing popover, agentsOpen the AI agents one.
	sharingOpen, agentsOpen bool
	// agentsCall is the call whose arguments the AI agents popover shows.
	agentsCall int64
	// agentsWake is when the AI agents button is next due to change.
	agentsWake time.Time
	// agentIcons are the agents' own icons, decoded, by agent name.
	agentIcons map[string]ui.ImageSource
	// pickerOpen is which filter's picker is open, by kind; pickerQuery
	// narrows its list.
	pickerOpen        [catalog.ByBookStatus + 1]bool
	pickerQuery       string
	tagPickerExpanded map[string]bool

	// plugins
	pluginDir string // "" loads none, as tests do
	// watchEvery is how often linked plugins' folders are looked at for
	// changes; 0, as in tests, doesn't watch. linkGen ends the watch of
	// plugins loaded before.
	watchEvery time.Duration
	linkGen    atomic.Int64
	plugins    []*plugin.Plugin
	// pluginSecrets are the loaded plugins' secret settings, as kept in
	// the credential store, by plugin id and key.
	pluginSecrets map[string]map[string]string
	pluginErrs    []error
	// pluginsPending are installed plugins waiting for the user to grant
	// their permissions; consent is the one the user is being asked about.
	pluginsPending []*plugin.Manifest
	pluginsKnown   []knownPlugin
	consent        *consentAsk
	downloads      []*download
	pluginsLoading bool
	// loadSeq counts the plugins' loads; loadWait is closed when the last
	// one started is done (afterPluginLoad).
	loadSeq  int
	loadWait []chan struct{}
	pl       pluginsState
	// plTab is the Plugins window's tab; mk the Marketplace's.
	plTab       int
	pluginsOpen bool // the Plugins window
	mk          marketState
	// marketURL is the Marketplace's index; plugin.MarketplaceURL when "".
	marketURL string
	// updates are newer versions of plugins installed from GitHub, by id.
	updates         map[string]*pluginUpdate
	updatesChecking bool
	github          *plugin.GitHub // nil is github.com
	ghi             ghInstall      // the Install from GitHub sheet
	tl              toolsState     // the plugins' tools
	// ghMD renders the README in Install from GitHub; ghMDFor is the
	// repository and version its links point at.
	ghMD    markdown.Options
	ghMDFor string
	// au is updating Dalibre itself.
	au appUpdateState
	// feedbackOpen is whether the sidebar's Feedback menu shows.
	feedbackOpen bool

	// settingsOpen shows the Settings window, on section.
	settingsOpen bool
	localBackup  libraryBackupState
	pdfAIEdit    pdfAIEdit
	section      settingsSection
	diagnostics  diagnostics
	transferTab  transferTarget
	catEdit      catalogEdit  // the Add or Edit catalog sheet
	shareEdit    shareEdit    // Settings › OPDS's sharing fields
	wirelessEdit wirelessEdit // Settings › Wireless devices' fields
	emailEdit    emailEdit    // Settings › Email's port and password

	// emailTestState is Settings › Email's last test email.
	emailTestState   emailTest
	readingTransfers readingTransfers
	weRead           weReadState

	// OPDS: the catalogs' sources, what checking each found (by catalog
	// id), the catalog page, and the server sharing the library.
	catalogs              []*plugin.Plugin
	catalogStatus         map[string]*catalogStatus
	catalogLoadGeneration uint64
	dirtyCatalogs         map[string]bool
	cp                    catalogPage
	share                 *shareState
	libShared             atomic.Pointer[calibre.Library]
	// device is the wireless connection readers connect to.
	device *deviceState
	// dev is the readers plugged in, each a library of its own; nil, as
	// in tests, watches for none.
	dev *devicesState
	// secrets keeps passwords: the system's credential store; nil in tests
	// until they set one.
	secrets secretStore

	// act is the plugins' actions: the one running, what it asks and found.
	act actionState

	// page is what the main column shows: the library or Get books.
	page page
	gb   getBooksState
	// idIndex maps the library's identifiers, "type:value", to books.
	idIndex map[string]int64
	// builtins loads the plugins that ship inside Dalibre; tests leave
	// it off and set plugins themselves.
	builtins bool
	// pluginTransport makes plugins' requests in tests; nil is the network.
	pluginTransport http.RoundTripper

	busy      string // a long action in progress, as an import
	busyDone  int
	busyTotal int
	// busyStop stops the long action in progress, when it can be.
	busyStop      func()
	duplicateScan *libraryDuplicateScan
	bin           recycleState
	reviewCopies  duplicateDialog
	toasts        []toastMsg
	// ex is the Export to folder dialog.
	ex               *exportState
	cloud            *cloudState
	conversion       *conversionSession
	conversionHome   string
	conversionEngine bookconvert.Engine
	conversionProbe  *conversionProbe
	editors          map[bookEditorKey]*bookEditor
	readers          appReaders
	searchFocus      ui.Handle
	mainBox          ui.Handle // the middle column, measured to fit the toolbar
	gridBox          ui.Handle // the Marketplace's grid, measured to fit its cards
}

type toastMsg struct {
	text     string
	error    bool
	action   string // a button, as Undo, which runs onAction
	onAction func()
	onClose  func()
}

type libraryReload struct {
	lib    *calibre.Library
	queued []func() // Non-nil when a fresh read is needed, even without callbacks.
}

// New returns the app with the settings at settingsPath ("" keeps them
// in memory, as tests do).
func New(settingsPath string) *App {
	batchPath := ""
	if settingsPath != "" {
		batchPath = filepath.Join(filepath.Dir(settingsPath), "calibreno")
	}
	a := &App{
		cur:              -1,
		curAt:            -1,
		byID:             map[int64]*calibre.Book{},
		details:          map[int64]*calibre.Details{},
		detailsReq:       map[int64]error{},
		sectionsOn:       map[string]bool{"formats": true},
		covers:           newCoverCache(),
		settings:         settings.Load(settingsPath),
		agentServices:    newAgentServices(batchPath),
		batchStore:       batch.NewStore(batchPath),
		taskHistory:      taskhistory.New(batchPath),
		gb:               newGetBooks(),
		readingTransfers: newReadingTransfers(),
		weRead:           newWeReadState(settingsPath),
	}
	if a.settings.RecoveryDirectory != "" {
		_ = a.batchStore.SetRecoveryDirectory(a.settings.RecoveryDirectory)
	}
	if settingsPath != "" {
		home := filepath.Dir(settingsPath)
		cache := filepath.Join(home, "conversion-tools")
		a.kindleConverter = kindleconvert.New(cache)
		a.kindleBackupDir = filepath.Join(batchPath, "kindle-backups")
		a.clipDir = filepath.Join(batchPath, "clippings")
		a.conversionHome = filepath.Join(home, "conversion")
		a.conversionEngine.KindleCache = cache
	}
	a.post = func(fn func()) { fn() }
	a.run = func(fn func()) { go fn() }
	a.trash = mygo.Shell.TrashItem
	a.au.version = mygo.App.Version()
	if !mygo.IsDev() {
		// Plugins needing a newer Dalibre are refused; a development
		// build runs them all.
		plugin.DalibreVersion = a.au.version
	}
	a.au.relaunch = func() {}
	a.open = calibre.Open
	a.query.Sort = catalog.SortKey(a.settings.Sort)
	a.query.Descending = a.settings.Descending
	a.initReader(settingsPath)
	return a
}

// Attach shows the app in win: work done in the background hands its
// results to the window's main thread. It opens the startup library.
func (a *App) Attach(win *mygo.Window) {
	a.win = win
	// What finishes in the background can change the book editors too, as
	// a cover loading: they draw again with the main window.
	a.post = func(fn func()) {
		win.Update(func() {
			fn()
			for _, ed := range a.editors {
				ed.win.Invalidate()
			}
		})
	}
	a.startReadingBackup()
	registerBookScheme()
	a.pluginDir = plugin.DefaultDir()
	a.watchEvery = defaultWatchEvery
	a.builtins = true
	a.secrets = systemSecrets{}
	a.loadPlugins()
	a.loadCatalogs()
	a.welcome.coversNet = true
	a.findCalibreLibrary()
	a.openLibrary(a.startupLibrary())
	for _, l := range a.links {
		a.openLink(l)
	}
	a.links = nil
	a.applyShare()
	a.applyMCP()
	a.applyDevice()
	a.startDevices()
	a.checkUpdates(false)
	if mygo.Updater.Enabled() {
		a.au.updater = mygoUpdater{}
		a.au.relaunch = mygo.App.Relaunch
		a.watchAppUpdates()
	}
}

// View builds the window from the state, every frame.
func (a *App) View(c *ui.Context) { a.view(c) }

func (a *App) saveSettings() {
	a.settings.Sort, a.settings.Descending = int(a.query.Sort), a.query.Descending
	_ = a.settings.Save()
}

// saveSettingsSoon saves the settings once a drag, as of the list's
// columns, rests, rather than on every move.
func (a *App) saveSettingsSoon() {
	if a.win == nil {
		a.saveSettings()
		return
	}
	if a.savingSettings {
		return
	}
	a.savingSettings = true
	time.AfterFunc(400*time.Millisecond, func() {
		a.win.Update(func() {
			a.savingSettings = false
			a.saveSettings()
		})
	})
}

func (a *App) toast(format string, args ...any) {
	a.toasts = append(a.toasts, toastMsg{text: fmt.Sprintf(format, args...)})
}

func (a *App) toastError(err error) {
	if err == nil {
		return
	}
	a.toastErrorSummary(presentError(err), err)
}

func (a *App) toastErrorSummary(summary string, err error) {
	toast := toastMsg{text: summary, error: true}
	if summary != err.Error() {
		details := errorDetailsText(err)
		toast.action = locales.ErrorDetails()
		toast.onAction = func() { a.errorDetails, a.errorDetailsOpen = details, true }
	}
	a.toasts = append(a.toasts, toast)
}

// startupLibrary picks the library to open: DALIBRE_LIBRARY, then the
// one used last. With neither, the welcome screen offers calibre's own.
func (a *App) startupLibrary() string {
	if p := os.Getenv("DALIBRE_LIBRARY"); p != "" {
		return p
	}
	return a.settings.Library
}

// calibreLibraryPath reads the library calibre last used from its
// global.py.json, if calibre is installed.
func calibreLibraryPath() string {
	var dirs []string
	if d, err := os.UserConfigDir(); err == nil {
		dirs = append(dirs, filepath.Join(d, "calibre"))
	}
	if h, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(h, ".config", "calibre"), filepath.Join(h, "Library", "Preferences", "calibre"))
	}
	for _, d := range dirs {
		data, err := os.ReadFile(filepath.Join(d, "global.py.json"))
		if err != nil {
			continue
		}
		var g struct {
			LibraryPath string `json:"library_path"`
		}
		if json.Unmarshal(data, &g) == nil && g.LibraryPath != "" {
			return g.LibraryPath
		}
	}
	return ""
}

// openLibrary opens root in the background and shows it. A folder that
// is gone is said on the welcome screen; one without a library asks
// whether to make one there.
func (a *App) openLibrary(root string) {
	if root == "" {
		return
	}
	if a.localBackup.cancel != nil {
		a.toast("%s", locales.LocalBackupBusy())
		return
	}
	if a.bin.writing || a.batch.work || a.health.repairing || len(a.imports) > 0 {
		a.toast("%s", locales.BatchSwitchBusy())
		return
	}
	if s := a.conversion; s != nil && s.lib != nil && s.running {
		a.toast("%s", locales.ConversionSwitchBusy())
		return
	}
	if a.readingTransfers.sending {
		a.toast("%s", locales.BooxSwitchBusy())
		return
	}
	if a.weRead.busy || a.dev != nil && a.dev.sending != nil || a.device != nil && a.device.sending > 0 || a.agentTransferActive() {
		a.toast("%s", locales.DeviceTransferSwitchBusy())
		return
	}
	if a.duplicateScan != nil {
		a.duplicateScan.cancel()
	}
	a.resetLibraryHealth()
	a.healthOpen, a.jobsOpen = false, false
	a.batchRecovery = batchRecoveryView{}
	a.batch.clearPresence()
	a.taskHistoryView = taskHistoryView{}
	// A link can switch libraries even while the confirmation dialog is open.
	a.deleteIDs, a.deleteOpen = nil, false
	a.ex = nil
	if s := a.conversion; s != nil && s.lib != nil {
		s.cancelWorkspaceLoad()
		if s.loadPage != nil {
			s.loadPage()
		}
		a.conversion = nil
	}
	a.loadGen++
	a.loading, a.loadingRoot, a.loadErr, a.loadErrDetail = true, root, nil, nil
	a.libraryOpenWaiting = true
	a.syncAIMemoryLibrary()
	a.startLibraryOpen()
}

func (a *App) startLibraryOpen() {
	if !a.libraryOpenWaiting || a.ratingChanges.hasWrites() || a.statusChanges.hasWrites() {
		return
	}
	a.libraryOpenWaiting = false
	root, gen := a.loadingRoot, a.loadGen
	order := catalog.Query{Sort: a.query.Sort, Descending: a.query.Descending}
	a.run(func() {
		if _, err := os.Stat(root); err != nil {
			a.post(func() {
				if gen != a.loadGen {
					return
				}
				a.loading, a.linkWait = false, bookRef{}
				a.inboxLinkWait = false
				a.syncAIMemoryLibrary()
				a.loadErr = func() string { return locales.AppCouldntOpenLibrary(filepath.Base(root)) }
				a.loadErrDetail = func() string { return locales.AppLibraryGone(abbreviateHome(root)) }
				if a.lib != nil {
					a.toastErrorSummary(a.loadErr(), err)
				}
			})
			return
		}
		if backup := calibre.OfflineBackupRoot(root); backup != "" {
			a.post(func() {
				if gen != a.loadGen {
					return
				}
				a.loading, a.linkWait, a.inboxLinkWait = false, bookRef{}, false
				a.syncAIMemoryLibrary()
				a.openSettings(sectionLibrary)
				a.localBackup = libraryBackupState{source: backup, message: locales.LocalBackupDetected()}
			})
			return
		}
		lib, err := a.open(root)
		var recoveryErr error
		var snapshot librarySnapshot
		var uuid, batchKey string
		if err == nil {
			recoveryErr = lib.RecoverTrash()
			snapshot, err = readSnapshot(lib, order)
		}
		if err == nil {
			uuid = lib.UUID()
			batchKey = batch.LibraryKey(lib)
		}
		a.post(func() {
			if gen != a.loadGen { // cancelled, or another library asked for since
				if lib != nil {
					lib.Close()
				}
				return
			}
			a.loading = false
			defer a.syncAIMemoryLibrary()
			if err != nil {
				a.linkWait = bookRef{}
				a.inboxLinkWait = false
				if lib != nil {
					lib.Close()
				}
				if errors.Is(err, calibre.ErrNotLibrary) {
					a.askNotLibrary(root)
					return
				}
				a.loadErr = func() string { return locales.AppCouldntOpenLibrary(filepath.Base(root)) }
				a.loadErrDetail = func() string { return presentError(err) }
				if a.lib != nil {
					a.toastErrorSummary(a.loadErr(), err)
				}
				return
			}
			if a.lib != nil {
				a.lib.Close()
			}
			lib.SetKeepNames(a.settings.KeepNames)
			a.localBackup = libraryBackupState{}
			a.lib, a.libID = lib, uuid
			a.bin, a.reviewCopies = recycleState{}, duplicateDialog{}
			a.deleteOpen = false
			if recoveryErr != nil {
				a.binError(recoveryErr)
			}
			a.ratingChanges = nil
			a.statusChanges = nil
			a.reloading = nil
			a.batchKey, a.batch = batchKey, batchView{}
			if a.page == pageBatch {
				a.page = pageLibrary
			}
			a.libShared.Store(lib)
			a.curID, a.cur, a.curAt, a.curList = 0, -1, -1, nil
			a.chosen = ui.Selection[int64]{}
			a.covers.reset()
			a.grid, a.table, a.tableLayout = ui.GridState{}, ui.ListState{}, ui.TableLayout{}
			a.query.Filter, a.query.Search, a.query.Shelf = catalog.Filter{}, "", catalog.AllBooks
			a.query.Facets, a.query.MatchAnyTag = nil, false
			clear(a.pickerOpen[:])
			a.pickerQuery = ""
			a.tagPickerExpanded = nil
			a.edit, a.editOpen, a.fetch.open = editState{}, false, false
			a.weRead.duplicate, a.weRead.resend, a.weRead.manual = nil, weReadRequest{}, weReadRequest{}
			a.act.results, a.act.review = nil, nil
			a.setBooks(snapshot)
			a.readers.recent = readingShelf{}
			a.loadReadingShelf()
			a.settings.Opened(root, uuid)
			a.saveSettings()
			if a.win != nil {
				a.win.SetTitle(locales.AppWindowTitle(filepath.Base(root)))
			}
			a.linkedLibraryOpened(uuid)
			if a.inboxLinkWait {
				a.inboxLinkWait = false
				a.openZlibraryInboxLink()
			}
		})
	})
}

// cancelOpen stops waiting for the library being opened.
func (a *App) cancelOpen() {
	a.loadGen++
	a.libraryOpenWaiting = false
	a.loading, a.linkWait = false, bookRef{}
	a.inboxLinkWait = false
	a.syncAIMemoryLibrary()
}

func (a *App) createLibrary(root string) {
	a.run(func() {
		lib, err := calibre.Create(root)
		if err == nil {
			lib.Close()
		}
		a.post(func() {
			if err != nil {
				a.toastError(err)
				return
			}
			a.openLibrary(root)
		})
	})
}

type librarySnapshot struct {
	books     []*calibre.Book
	byID      map[int64]*calibre.Book
	ids       map[string]int64
	bookTypes []calibre.BookType
	at        time.Time
	counts    catalog.Counts
	list      catalog.View
}

// Build the sidebar and initial ordering on the same worker as the DB read.
// A newer query can still filter or reorder these rows on the next frame.
func readSnapshot(lib *calibre.Library, order catalog.Query) (librarySnapshot, error) {
	books, byID, err := lib.BooksIndexed()
	if err != nil {
		return librarySnapshot{}, err
	}
	s := librarySnapshot{books: books, at: time.Now(), byID: byID}
	s.ids, _ = lib.Identifiers()
	s.bookTypes, _ = lib.BookTypes()
	s.counts = catalog.Tally(books, s.at)
	s.list.Apply(books, order, s.at)
	return s, nil
}

func (a *App) setBooks(s librarySnapshot) {
	a.listCache = s.list
	a.pickers = nil
	a.batch.clearPresence()
	a.details, a.detailsReq = map[int64]*calibre.Details{}, map[int64]error{}
	a.books, a.byID, a.booksTime = s.books, s.byID, s.at
	a.idIndex, a.bookTypes, a.counts = s.ids, s.bookTypes, s.counts
	// Books edited while a reader is connected reach it.
	a.syncDevice()
	if a.dev != nil {
		a.dev.lib, a.dev.on = nil, nil
		if a.dev.view != nil {
			a.matchDeviceBooks(a.dev.view)
		}
	}
	a.version++
}

// reload reads the books again after a change, keeping the selection.
func (a *App) reload(after func()) {
	lib := a.lib
	if lib == nil {
		return
	}
	if r := a.reloading; r != nil && r.lib == lib {
		if after != nil {
			r.queued = append(r.queued, after)
		} else if r.queued == nil {
			r.queued = []func(){}
		}
		return
	}
	a.readLibrary(lib, []func(){after})
}

// readLibrary keeps at most one read in flight for the current library. Edits
// that request a reload during that read trigger a fresh snapshot afterwards.
func (a *App) readLibrary(lib *calibre.Library, completed []func()) {
	acceptRatings := a.ratingChanges.afterSnapshot()
	acceptStatuses := a.statusChanges.afterSnapshot()
	r := &libraryReload{lib: lib}
	a.reloading = r
	order := catalog.Query{Sort: a.query.Sort, Descending: a.query.Descending}
	a.run(func() {
		snapshot, err := readSnapshot(lib, order)
		a.post(func() {
			if lib != a.lib || a.reloading != r {
				return
			}
			if err != nil {
				a.toastError(err)
			} else {
				a.setBooks(snapshot)
				acceptRatings()
				acceptStatuses()
				for _, after := range completed {
					if lib != a.lib {
						return
					}
					if after != nil {
						after()
					}
				}
			}
			if a.reloading == r {
				a.reloading = nil
				if lib == a.lib && r.queued != nil {
					a.readLibrary(lib, r.queued)
				}
			}
		})
	})
}

// visible returns the books the query selects, recomputed only when the
// query or the books change.
func (a *App) visible() []*calibre.Book {
	if r := a.act.results; r != nil {
		// An action's results are the list, in the action's groups.
		r.build(a.byID, a.version)
		return r.shown
	}
	return a.listCache.Apply(a.books, a.query, a.booksTime)
}

// current is the book the detail panel shows: the last one chosen.
func (a *App) current() *calibre.Book {
	ids := a.selectedIDs()
	if len(ids) == 0 || !slices.Contains(ids, a.curID) {
		return nil
	}
	return a.byID[a.curID]
}

// adoptCur takes the row the grid or table moved cur to as the current book.
func (a *App) adoptCur() {
	if a.cur == a.curAt {
		return
	}
	a.curID = 0
	if a.cur >= 0 && a.cur < len(a.curList) {
		a.curID = a.curList[a.cur].ID
	}
	a.curAt = a.cur
}

// syncCur points cur at the current book's row in shown, wherever the
// query, the order or an edit moved it.
func (a *App) syncCur(shown []*calibre.Book) {
	a.adoptCur()
	a.cur, a.curID = visibleCursor(shown, a.cur, a.curID)
	a.curAt, a.curList = a.cur, shown
}

// Revalidate before actions as well as drawing. A reload can move a book
// out of a filter between the last frame and the next keyboard shortcut.
func visibleCursor(shown []*calibre.Book, row int, id int64) (int, int64) {
	if id != 0 {
		if row < 0 || row >= len(shown) || shown[row].ID != id {
			row = slices.IndexFunc(shown, func(b *calibre.Book) bool { return b.ID == id })
		}
		if row >= 0 {
			return row, id
		}
	}
	return -1, 0
}

// selectedIDs are the books chosen, or the current one.
func (a *App) selectedIDs() []int64 {
	if a.page != pageLibrary || a.lib == nil || a.loading {
		return nil
	}
	a.adoptCur()
	if a.curID == 0 && a.chosen.Len() == 0 {
		return nil
	}
	shown := a.visible()
	a.syncCur(shown)
	ids := visibleSelection(shown, &a.chosen, a.curID)
	if len(ids) == 1 && a.curID != ids[0] {
		// The last focused book may have left the filter. Keep edit
		// shortcuts on the one book still shown in the detail panel.
		a.curID = ids[0]
		a.syncCur(shown)
	} else if len(ids) == 0 {
		a.clearLibrarySelection()
	}
	return ids
}

func visibleSelection(shown []*calibre.Book, chosen *ui.Selection[int64], current int64) []int64 {
	if n := chosen.Len(); n > 0 && (n != 1 || !chosen.Has(current)) {
		ids := make([]int64, 0, min(n, len(shown)))
		for _, b := range shown {
			if chosen.Has(b.ID) {
				ids = append(ids, b.ID)
				if len(ids) == n {
					break
				}
			}
		}
		if len(ids) != n {
			chosen.Clear()
			for _, id := range ids {
				chosen.Add(id)
			}
		}
		return ids
	}
	if current != 0 {
		return []int64{current}
	}
	return nil
}

// Resolve an explicit list (including retries from task history) in its
// original order. Never send a book twice or silently skip a missing book.
func (a *App) booksForAction(ids []int64) []*calibre.Book {
	books := make([]*calibre.Book, 0, len(ids))
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		b := a.byID[id]
		if b == nil {
			a.toastError(calibre.ErrBookChanged)
			return nil
		}
		seen[id] = true
		books = append(books, b)
	}
	return books
}

// detailsOf returns the book's comments and files, loading them once.
func (a *App) detailsOf(b *calibre.Book) *calibre.Details {
	if d := a.details[b.ID]; d != nil {
		return d
	}
	if _, requested := a.detailsReq[b.ID]; a.lib != nil && !requested {
		a.detailsReq[b.ID] = nil
		lib, version := a.lib, a.version
		a.run(func() {
			d, err := lib.Details(b)
			a.post(func() {
				if lib != a.lib || version != a.version {
					return
				}
				if err != nil {
					a.detailsReq[b.ID] = err
					return
				}
				delete(a.detailsReq, b.ID)
				a.details[b.ID] = d
			})
		})
	}
	return a.details[b.ID]
}

func ebookFilter() []mygo.FileFilter {
	return []mygo.FileFilter{
		{Name: locales.AppFilterEbooks(), Extensions: []string{"epub", "pdf", "mobi", "azw3", "azw", "fb2", "txt", "cbz", "djvu", "docx", "rtf"}},
		{Name: locales.AppFilterAllFiles(), Extensions: []string{"*"}},
	}
}

func (a *App) libraryReady() bool {
	return a.lib != nil && !a.loading && a.busy == ""
}

func (a *App) canChooseFiles() bool {
	return a.busy == "" && !a.loading && !a.anyDialog()
}

func (a *App) canChooseImport() bool {
	return a.lib != nil && a.canChooseFiles()
}

// chooseBooks asks for files and adds them.
func (a *App) chooseBooks() {
	a.chooseImport(false)
}

func (a *App) chooseImport(folders bool) {
	if a.canChooseImport() {
		a.chooseImportAt(folders, "")
	}
}

func (a *App) chooseImportAt(folders bool, defaultPath string) {
	lib := a.lib
	options := mygo.OpenDialogOptions{Parent: a.win, Title: locales.CommonAddBooks(), Multiple: true, Filters: ebookFilter()}
	if folders {
		options.Title, options.Directory, options.Filters = locales.BatchAddFolders(), true, nil
		if defaultPath != "" {
			options.DefaultPath, options.Multiple = defaultPath, false
			options.Title += " · " + filepath.Base(lib.Root)
		}
	}
	a.run(func() {
		paths, err := mygo.Dialog.Open(options)
		if err != nil || len(paths) == 0 {
			return
		}
		ordinary, inboxes := paths, []string(nil)
		if folders {
			ordinary, inboxes = splitHandoffFolders(paths)
		}
		a.post(func() {
			if a.lib != lib {
				return
			}
			for _, inbox := range inboxes {
				a.receiveZlibraryInbox(inbox)
			}
			a.importFiles(ordinary)
		})
	})
}

func splitHandoffFolders(paths []string) (ordinary, inboxes []string) {
	current, _ := localhandoff.DefaultRoot()
	legacy, _ := localhandoff.LegacyRoot()
	for _, selected := range paths {
		// The picker can return a path with different casing on Windows.
		known := ""
		for _, root := range []string{current, legacy} {
			if root != "" {
				if rel, err := filepath.Rel(root, selected); err == nil && rel == "." {
					known = root
					break
				}
			}
		}
		if known != "" {
			inboxes = append(inboxes, known)
		} else if localhandoff.RecognizesInbox(selected) {
			inboxes = append(inboxes, selected)
		} else if !localhandoff.IsPacketDirectory(selected) {
			ordinary = append(ordinary, selected)
		}
	}
	return ordinary, inboxes
}

// removeBooks moves the books to the Recycle Bin.
func (a *App) removeBooks(ids []int64) {
	lib := a.lib
	if lib == nil || len(ids) == 0 || a.bin.writing || a.loading {
		return
	}
	a.bin.writing = true
	a.run(func() {
		err := lib.TrashBooks(ids)
		a.post(func() {
			a.bin.writing = false
			if a.lib != lib {
				return
			}
			a.clearLibrarySelection()
			a.reload(func() {
				if err != nil {
					a.binError(err)
				}
				// Report only the books absent from the refreshed library.
				gone := 0
				for _, id := range ids {
					if a.byID[id] == nil {
						gone++
					}
				}
				if gone > 0 {
					a.toast("%s", locales.AppToastMovedToTrash(gone))
				}
			})
		})
	})
}

// addFormat asks for a file and adds it to the book.
func (a *App) addFormat(id int64) {
	lib := a.lib
	if lib == nil || a.loading {
		return
	}
	hooks, after := a.importPlugins(), a.hookPlugins()
	a.run(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Title: locales.AppAddFormatTitle(), Filters: ebookFilter()})
		if err != nil || len(paths) == 0 {
			return
		}
		file, done, warned := processImport(context.Background(), hooks, paths[0])
		err = lib.AddFormat(id, file)
		done()
		if err == nil {
			afterAdd(context.Background(), lib, after, id, strings.ToUpper(strings.TrimPrefix(filepath.Ext(file), ".")), false)
		}
		a.post(func() {
			if a.lib != lib {
				return
			}
			for _, e := range warned {
				a.toastError(e)
			}
			if err != nil {
				a.toastError(err)
				return
			}
			a.reload(func() {
				a.toast("%s", locales.AppToastAddedFormat(strings.ToUpper(strings.TrimPrefix(filepath.Ext(file), "."))))
			})
		})
	})
}

func (a *App) removeFormat(id int64, format string) {
	lib := a.lib
	if lib == nil || a.bin.writing || a.loading {
		return
	}
	a.bin.writing = true
	after := a.hookPlugins()
	a.run(func() {
		err := lib.TrashFormat(id, format)
		if err == nil {
			runHooks(context.Background(), lib, after, plugin.HookPostDelete, id, format)
		}
		a.post(func() {
			a.bin.writing = false
			if a.lib != lib {
				return
			}
			if err != nil {
				a.binError(err)
				return
			}
			a.reload(func() { a.toast("%s", locales.AppToastRemovedFormat(format)) })
		})
	})
}

var readerFormats = []string{"EPUB", "AZW3", "MOBI"}

func isReaderFormat(format string) bool { return slices.Contains(readerFormats, format) }

func preferredBookFormat(formats []string) string {
	for _, format := range readerFormats {
		if slices.Contains(formats, format) {
			return format
		}
	}
	if slices.Contains(formats, "PDF") {
		return "PDF"
	}
	if len(formats) > 0 {
		return formats[0]
	}
	return ""
}

// openBook opens the preferred format in the built-in reader when supported.
func (a *App) openBook(b *calibre.Book, format string) {
	a.openBookFile(b, format, false)
}

func (a *App) openBookExternally(b *calibre.Book, format string) {
	a.openBookFile(b, format, true)
}

func (a *App) openBookFile(b *calibre.Book, format string, external bool) {
	if b == nil || a.lib == nil {
		return
	}
	if format == "" {
		format = preferredBookFormat(b.Formats)
	}
	if format == "" {
		a.toast("%s", locales.AppToastNoFiles(b.Title))
		return
	}
	lib := a.lib
	a.run(func() {
		f, err := lib.ReadingFile(b, format)
		if errors.Is(err, sql.ErrNoRows) {
			err = errNoFile
		}
		if err == nil {
			if !external && isReaderFormat(f.Format) {
				a.post(func() {
					if a.lib == lib {
						a.openBookReader(lib, b, f)
					}
				})
				return
			}
			err = mygo.Shell.OpenPath(f.Path)
		}
		if err != nil {
			a.post(func() { a.toastError(err) })
		}
	})
}

// shareMenu adds sharing a book's file to m: an item when the book has one
// format, a submenu of its formats when it has more.
func (a *App) shareMenu(m *ui.Menu, b *calibre.Book) {
	if !shareSupported || len(b.Formats) == 0 {
		return
	}
	icon := icons.Menu(icons.Share)
	if len(b.Formats) == 1 {
		if m.Item(locales.AppShareItem()).Icon(icon).Chosen() {
			a.shareBook(b, b.Formats[0])
		}
		return
	}
	m.Submenu(locales.AppShareMenu(), func(m *ui.Menu) {
		for _, f := range b.Formats {
			if m.Item(f).Chosen() {
				a.shareBook(b, f)
			}
		}
	}).Icon(icon)
}

// shareBook shows the system's share sheet for b's file of format.
func (a *App) shareBook(b *calibre.Book, format string) {
	if b == nil || a.lib == nil {
		return
	}
	lib, win := a.lib, a.win
	a.run(func() {
		d, err := lib.Details(b)
		if err != nil {
			a.post(func() { a.toastError(err) })
			return
		}
		for _, f := range d.Files {
			if f.Format == format {
				shareFiles(win, []string{f.Path})
				return
			}
		}
	})
}

func (a *App) revealBook(b *calibre.Book) {
	if b != nil && a.lib != nil {
		mygo.Shell.ShowItemInFolder(a.lib.Dir(b))
	}
}

func (a *App) chooseLibrary() { a.chooseLibraryFor(bookRef{}, false) }

// chooseLibraryFor asks for a library to open on behalf of a book link or inbox action.
func (a *App) chooseLibraryFor(link bookRef, receiveInbox bool) {
	a.run(func() {
		dirs, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Title: locales.AppOpenCalibreLibraryTitle(), Directory: true, CreateDirectories: true})
		if err != nil || len(dirs) == 0 {
			return
		}
		a.post(func() {
			a.linkWait = link
			a.inboxLinkWait = receiveInbox
			a.openLibrary(dirs[0])
		})
	})
}
