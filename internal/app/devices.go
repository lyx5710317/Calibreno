package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/calibre"
	"dalibre/internal/catalog"
	"dalibre/internal/device"
	"dalibre/internal/device/kindle"
	"dalibre/internal/device/mtp"
	"dalibre/internal/taskhistory"
)

// Readers plugged in (USB mass storage and read-only Windows MTP,
// see package device): each is a library of its own in the switcher. Its
// page shows its books on the same shelf and list as the library's, and
// books go to it from the library's book menu. The library stays open
// behind it, to send from and to tell which of the reader's books it has.

// devicesState is the readers connected.
type devicesState struct {
	watcher  *device.Watcher
	portable *mtp.Source
	stop     func()
	// list is the readers connected, as last told (main thread).
	list []device.Device
	// available are the readers plugged in but not mounted, offered in
	// the switcher; connecting is the one being mounted, by node.
	available  []device.Available
	connecting string
	// failed are the errors already said, so each is said once while the
	// watcher still reports it; one said again after a replug is new.
	failed map[string]bool
	// view is the reader whose page shows.
	view *deviceView
	// busy is the reader being written to, by Info().ID; "" for none.
	busy string
	// sending tracks a library or dropped-file upload to a USB reader.
	sending *usbTransfer
	// ejecting is the reader being ejected, which goes without a word.
	ejecting device.Device
	// remove is the removal from a reader being asked about.
	remove readerRemoval
	// lib indexes the library's books for matching a reader's; nil until
	// needed, and again whenever the library's books change.
	lib *libIndex
	// on is the reader each of the library's books is on, by its id; nil
	// until needed, and again whenever the readers or their books or the
	// library's change.
	on map[int64]device.Device
}

type usbTransfer struct {
	reader       device.Device
	cancel       context.CancelFunc
	done         chan struct{}
	disconnected bool // main thread only
}

// readerOf is the reader the library's book id is on, the first of them
// when it is on several; nil when it is on none, or no reader is plugged
// in.
func (a *App) readerOf(id int64) device.Device {
	ds := a.dev
	if ds == nil || len(ds.list) == 0 {
		return nil
	}
	if ds.on == nil {
		idx := a.libraryIndex()
		ds.on = map[int64]device.Device{}
		for _, d := range ds.list {
			for _, it := range d.Books() {
				if lid, ok := idx.match(it.UUID, it.Title, it.Authors); ok && ds.on[lid] == nil {
					ds.on[lid] = d
				}
			}
		}
	}
	return ds.on[id]
}

// readerName is the name of the reader the library's book id is on, ""
// for none.
func (a *App) readerName(id int64) string {
	if d := a.readerOf(id); d != nil {
		return d.Info().Name
	}
	return ""
}

// readerRemoval is books to remove from a reader, once the user says so.
type readerRemoval struct {
	open   bool
	dev    device.Device
	lpaths []string
	// title is the one book's, "" for many.
	title string
}

// libIndex finds the library's book of a reader's: by uuid, else by title
// and first author.
type libIndex struct {
	byUUID map[string]int64
	byKey  map[string]int64
}

// deviceView is a reader's page: its books, as the shelf shows them, and
// what is chosen and searched.
type deviceView struct {
	dev  device.Device
	info device.Info

	books   []*calibre.Book
	byID    map[int64]*calibre.Book
	items   map[int64]device.Book
	ids     map[string]int64 // by LPath, kept across reads so the selection holds
	nextID  int64
	counts  catalog.Counts
	version int
	at      time.Time
	// inLib maps the reader's books to the library's, by id.
	inLib map[int64]int64

	query     catalog.Query
	shown     []*calibre.Book
	shownKey  shownKey
	grid      ui.GridState
	table     ui.ListState
	tableSort ui.SortOrder
	// tableLayout is the column layout table was last given.
	tableLayout ui.TableLayout
	chosen      ui.Selection[int64]
	cur         int
	curID       int64

	covers  map[coverKey]*ui.Bitmap
	loading map[coverKey]bool

	free, total int64
}

// deviceDrivers are the kinds of readers Dalibre knows.
func (a *App) deviceDrivers() []device.Driver {
	return []device.Driver{
		kindle.Driver{LibraryUUID: a.deviceLibraryUUID, BackupDir: a.kindleBackupDir},
	}
}

// deviceLibraryUUID is the open library's id, recorded on the readers it
// sends to as calibre does; any goroutine.
func (a *App) deviceLibraryUUID() string {
	if lib := a.libShared.Load(); lib != nil {
		return lib.UUID()
	}
	return ""
}

// startDevices watches for readers.
func (a *App) startDevices() {
	ctx, cancel := context.WithCancel(context.Background())
	w := &device.Watcher{
		Sources:  []device.Source{device.Volumes{}},
		Drivers:  a.deviceDrivers(),
		OnChange: func() { a.post(a.devicesChanged) },
	}
	portable := mtp.Start(ctx)
	if portable != nil {
		w.Sources = append(w.Sources, portable)
	}
	a.dev = &devicesState{watcher: w, portable: portable, stop: cancel, failed: map[string]bool{}}
	go w.Run(ctx, device.DefaultEvery)
}

// devicesChanged follows the readers connected: one that comes is said,
// one that goes closes its page.
func (a *App) devicesChanged() {
	ds := a.dev
	if ds == nil {
		return
	}
	before := ds.list
	ds.list, ds.on = ds.watcher.Devices(), nil
	ds.available = ds.watcher.Available()
	if job := ds.sending; job != nil && !job.disconnected && sameReader(ds.list, job.reader) == nil {
		job.disconnected = true
		job.cancel()
		if ds.view == nil || ds.view.dev != job.reader {
			a.toastError(errors.New(locales.WirelessLost(job.reader.Info().Name)))
		}
	}
	for _, d := range ds.list {
		// One the user asked to mount opens by itself, unannounced.
		if !slices.Contains(before, d) && ds.connecting == "" {
			name := d.Info().Name
			a.toasts = append(a.toasts, toastMsg{text: locales.DeviceConnected(name), action: locales.DeviceShow(), onAction: func() {
				a.post(func() { a.openDevice(d) })
			}})
		}
	}
	failed := map[string]bool{}
	for _, err := range ds.watcher.Errors() {
		name := ""
		var oe *device.OpenError
		if errors.As(err, &oe) {
			name = kindName(oe.Kind)
		}
		key := name + "\x00" + err.Error()
		failed[key] = true
		if !ds.failed[key] {
			a.toastError(errors.New(locales.DeviceOpenFailed(name, presentError(err))))
		}
	}
	ds.failed = failed
	if v := ds.view; v != nil && !slices.Contains(ds.list, v.dev) {
		// The same reader opened again keeps its page; one gone closes it.
		if d := sameReader(ds.list, v.dev); d != nil {
			v.dev, v.info = d, d.Info()
			a.loadDeviceBooks(v)
			return
		}
		ds.view = nil
		if a.page == pageDevice {
			a.page = pageLibrary
		}
		// One ejected is said by ejectReader.
		if v.dev != ds.ejecting {
			a.toastError(errors.New(locales.WirelessLost(v.info.Name)))
		}
	}
}

// kindName is what readers of a driver's kind are called.
func kindName(kind string) string {
	switch kind {
	case "kindle":
		return "Kindle"
	}
	return kind
}

// sameReader is the reader of list that is d, opened again: on the same
// storage, with the same id; nil when there is none.
func sameReader(list []device.Device, d device.Device) device.Device {
	for _, x := range list {
		if x.Info().ID == d.Info().ID && x.Storage().ID() == d.Storage().ID() {
			return x
		}
	}
	return nil
}

// availableName is what a reader that isn't mounted is called: its
// volume's label, else its kind's name.
func availableName(av device.Available) string {
	if av.Label != "" {
		return av.Label
	}
	if av.USB.Name != "" && av.Kind != "kindle" {
		return av.USB.Name
	}
	return kindName(av.Kind)
}

// connectReader mounts a reader plugged in but not mounted, and shows its
// page once it is read.
func (a *App) connectReader(av device.Available) {
	ds := a.dev
	if ds == nil || ds.connecting != "" {
		return
	}
	ds.connecting = av.Node
	name, w := availableName(av), ds.watcher
	a.run(func() {
		d, err := w.Connect(context.Background(), av.Node)
		a.post(func() {
			ds.connecting = ""
			ds.list, ds.available, ds.on = w.Devices(), w.Available(), nil
			if err != nil {
				a.toastError(errors.New(locales.DeviceMountFailed(name, presentError(err))))
				return
			}
			a.openDevice(d)
		})
	})
}

// devices are the readers connected.
func (a *App) devices() []device.Device {
	if a.dev == nil {
		return nil
	}
	return a.dev.list
}

// openDevice shows the reader's page.
func (a *App) openDevice(d device.Device) {
	if a.dev == nil || d == nil {
		return
	}
	if !slices.Contains(a.dev.list, d) {
		if d = sameReader(a.dev.list, d); d == nil {
			return
		}
	}
	a.closeResults()
	if v := a.dev.view; v == nil || v.dev != d {
		v = &deviceView{dev: d, info: d.Info(), ids: map[string]int64{}, cur: -1,
			covers: map[coverKey]*ui.Bitmap{}, loading: map[coverKey]bool{}}
		v.query.Sort, v.query.Descending = a.query.Sort, a.query.Descending
		a.dev.view = v
		a.loadDeviceBooks(v)
	}
	a.page = pageDevice
}

// deviceView is the reader whose page shows, nil when none does.
func (a *App) deviceView() *deviceView {
	if a.dev == nil || a.page != pageDevice {
		return nil
	}
	return a.dev.view
}

func (a *App) refreshPortable(v *deviceView) {
	if a.dev == nil || a.dev.busy != "" || a.busy != "" || !device.IsMTP(v.dev) {
		return
	}
	ds, d := a.dev, v.dev
	ds.busy = v.info.ID
	a.run(func() {
		err := d.Refresh(context.Background())
		a.post(func() {
			ds.busy = ""
			if a.dev != ds || ds.view != v || v.dev != d {
				return
			}
			if err != nil {
				a.toastError(errors.New(locales.MtpRetry()))
				return
			}
			ds.on = nil
			a.loadDeviceBooks(v)
		})
	})
}

// loadDeviceBooks takes the reader's books as it last read them.
func (a *App) loadDeviceBooks(v *deviceView) {
	v.info = v.dev.Info()
	items := v.dev.Books()
	v.books = make([]*calibre.Book, 0, len(items))
	v.byID = make(map[int64]*calibre.Book, len(items))
	v.items = make(map[int64]device.Book, len(items))
	for _, it := range items {
		id, ok := v.ids[it.LPath]
		if !ok {
			v.nextID++
			id = v.nextID
			v.ids[it.LPath] = id
		}
		b := shelfBook(id, it)
		v.books = append(v.books, b)
		v.byID[id] = b
		v.items[id] = it
	}
	v.at = time.Now()
	v.counts = catalog.Tally(v.books, v.at)
	v.version++
	for id := range v.chosen.All() {
		if v.byID[id] == nil {
			v.chosen.Remove(id)
		}
	}
	if v.byID[v.curID] == nil {
		v.curID = 0
	}
	a.matchDeviceBooks(v)
	dev := v.dev
	a.run(func() {
		free, total, err := dev.Usage()
		if err == nil {
			a.post(func() { v.free, v.total = free, total })
		}
	})
}

// shelfBook is a reader's book as the shelf shows books.
func shelfBook(id int64, it device.Book) *calibre.Book {
	ts := it.Timestamp
	if ts.IsZero() {
		ts = it.LastModified
	}
	return &calibre.Book{
		ID: id, UUID: it.UUID, Title: it.Title, Sort: it.TitleSort,
		Authors: it.Authors, AuthorSort: it.AuthorSort, Series: it.Series, SeriesIndex: it.SeriesIndex,
		Rating: it.Rating, Tags: it.Tags, Publisher: it.Publisher, Languages: it.Languages,
		Formats: []string{it.Format()}, Size: it.Size, Timestamp: ts, Pubdate: it.Pubdate,
		LastModified: it.LastModified, HasCover: len(it.Thumbnail) > 0, Path: it.LPath,
	}
}

// matchKey tells books apart by title and first author, as calibre
// matches a reader's books without a uuid it knows.
func matchKey(title string, authors []string) string {
	k := strings.ToLower(strings.Join(strings.Fields(title), " "))
	if len(authors) > 0 {
		k += "\x00" + strings.ToLower(strings.Join(strings.Fields(authors[0]), " "))
	}
	return k
}

// matchDeviceBooks finds the library's book of each of the reader's: by
// uuid, else by title and author.
func (a *App) matchDeviceBooks(v *deviceView) {
	idx := a.libraryIndex()
	v.inLib = map[int64]int64{}
	for id, b := range v.byID {
		if lid, ok := idx.match(b.UUID, b.Title, b.Authors); ok {
			v.inLib[id] = lid
		}
	}
}

// libraryIndex is the library's books indexed for matching a reader's.
func (a *App) libraryIndex() *libIndex {
	if a.dev != nil && a.dev.lib != nil {
		return a.dev.lib
	}
	idx := &libIndex{byUUID: make(map[string]int64, len(a.books)), byKey: make(map[string]int64, len(a.books))}
	for _, b := range a.books {
		if b.UUID != "" {
			idx.byUUID[b.UUID] = b.ID
		}
		idx.byKey[matchKey(b.Title, b.Authors)] = b.ID
	}
	if a.dev != nil {
		a.dev.lib = idx
	}
	return idx
}

// match is the library's book of a reader's book: the one of its uuid,
// else, when the uuid is none of the library's, the one of its title and
// author.
func (idx *libIndex) match(uuid, title string, authors []string) (int64, bool) {
	if uuid != "" {
		if lid, ok := idx.byUUID[uuid]; ok {
			return lid, true
		}
	}
	lid, ok := idx.byKey[matchKey(title, authors)]
	return lid, ok
}

// visible are the reader's books the page's query selects.
func (v *deviceView) visible() []*calibre.Book {
	k := shownKey{v.query, v.version}
	if !k.equal(v.shownKey) || v.shown == nil {
		v.shown = catalog.Apply(v.books, v.query, v.at)
		v.shownKey = k
	}
	return v.shown
}

// current is the book the page's detail shows.
func (v *deviceView) current() *calibre.Book { return v.byID[v.curID] }

// selectedIDs are the books chosen, or the current one.
func (v *deviceView) selectedIDs() []int64 {
	var ids []int64
	for _, b := range v.visible() {
		if v.chosen.Has(b.ID) {
			ids = append(ids, b.ID)
		}
	}
	if len(ids) == 0 && v.current() != nil {
		ids = []int64{v.curID}
	}
	return ids
}

// deviceCover is a reader's book's cover, from the thumbnail calibre
// keeps, at about height pixels; nil while it loads or when there is none.
func (a *App) deviceCover(v *deviceView, b *calibre.Book, height int) *ui.Bitmap {
	it, ok := v.items[b.ID]
	if !ok || len(it.Thumbnail) == 0 {
		return nil
	}
	k := coverKey{b.ID, it.LastModified.UnixNano() ^ it.Size, height}
	if bmp := v.covers[k]; bmp != nil {
		return bmp
	}
	if v.loading[k] {
		return nil
	}
	v.loading[k] = true
	data := it.Thumbnail
	a.run(func() {
		var bmp *ui.Bitmap
		if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
			if r := img.Bounds(); r.Dy() > height && height > 0 {
				small := image.NewRGBA(image.Rect(0, 0, max(1, r.Dx()*height/r.Dy()), height))
				draw.CatmullRom.Scale(small, small.Bounds(), img, r, draw.Src, nil)
				img = small
			}
			bmp = ui.NewBitmap(img)
		}
		a.post(func() {
			if bmp != nil {
				v.covers[k] = bmp
			}
		})
	})
	return nil
}

// deviceFormat is the format of b to send to d: the first d takes of
// those b has; "" when it takes none.
func deviceFormat(d device.Device, formats []string) string {
	for _, f := range d.Formats() {
		if slices.Contains(formats, f) {
			return f
		}
	}
	return ""
}

func (a *App) beginUSBTransfer(d device.Device, total int) (context.Context, *usbTransfer) {
	ctx, cancel := context.WithCancel(context.Background())
	job := &usbTransfer{reader: d, cancel: cancel, done: make(chan struct{})}
	info := d.Info()
	a.dev.sending, a.dev.busy = job, info.ID
	a.busy, a.busyDone, a.busyTotal, a.busyStop = locales.DeviceSending(info.Name), 0, total, cancel
	return ctx, job
}

// finishUSBTransfer runs after the worker and its temporary files are done.
func (a *App) finishUSBTransfer(ctx context.Context, job *usbTransfer, report func()) {
	cancelled := ctx.Err() != nil
	job.cancel()
	close(job.done)
	a.post(func() {
		a.dev.sending, a.dev.busy = nil, ""
		a.busy, a.busyDone, a.busyTotal, a.busyStop = "", 0, 0, nil
		if cancelled && !job.disconnected {
			a.toast("%s", locales.ErrorCancelled())
		}
		report()
		if !job.disconnected {
			a.deviceWritten(job.reader)
		}
	})
}

// ShutdownUSBTransfer cancels a USB upload and gives the worker time to finish.
func (a *App) ShutdownUSBTransfer() {
	if a.dev == nil || a.dev.sending == nil {
		return
	}
	job := a.dev.sending
	job.cancel()
	timer := time.NewTimer(4 * time.Second)
	defer timer.Stop()
	select {
	case <-job.done:
	case <-timer.C:
	}
}

// sendToReader sends the library's books of ids to d, with their metadata
// and cover. For a Kindle that takes none of a book's formats, an EPUB
// can be converted to a temporary AZW3 for this transfer.
func (a *App) sendToReader(d device.Device, ids []int64) {
	a.sendToReaderAttempt(d, ids, "")
}

func (a *App) sendToReaderAttempt(d device.Device, ids []int64, previous string) {
	lib := a.lib
	if lib == nil || d == nil || a.dev == nil || a.dev.busy != "" || a.busy != "" || a.loading {
		return
	}
	if d = sameReader(a.dev.list, d); d == nil || d.Info().ReadOnly {
		return
	}
	var books []*calibre.Book
	for _, id := range ids {
		if b := a.byID[id]; b != nil {
			books = append(books, b)
		}
	}
	if len(books) == 0 {
		return
	}
	info := d.Info()
	name := info.Name
	task, err := a.beginTransferHistory(lib, "kindle_usb", usbHistoryTargetID(info.ID, name), name, "desktop", previous, transferHistoryItems(books))
	if err != nil {
		a.toastError(err)
		return
	}
	converter := a.kindleConverter
	canConvert := converter != nil && d.Info().Kind == "kindle" && slices.Contains(d.Formats(), "AZW3")
	ctx, job := a.beginUSBTransfer(d, len(books))
	a.run(func() {
		var ups []device.Upload
		var indices []int
		var sources, sourceFormats []string
		var workdirs []string
		var unreadable, warnings []string
		type conversionFailure struct {
			title string
			err   error
		}
		var failures []conversionFailure
		for i, b := range books {
			if ctx.Err() != nil {
				break
			}
			format := deviceFormat(d, b.Formats)
			convert := format == "" && canConvert && slices.Contains(b.Formats, "EPUB")
			if convert {
				format = "EPUB"
			}
			up, ok := readerUpload(lib, b, format)
			if !ok {
				unreadable = append(unreadable, b.Title)
				detail := "unreadable"
				if format == "" {
					detail = "no_format"
				}
				task.finish(i, taskhistory.Failed, format, "", detail)
				continue
			}
			source := up.File
			if convert {
				a.post(func() { a.busy = locales.DeviceKindleConverting(b.Title) })
				work, err := os.MkdirTemp("", "calibreno-azw3-")
				var warned bool
				if err == nil {
					workdirs = append(workdirs, work)
					up.File, warned, err = converter(ctx, up.File, work)
				}
				if ctx.Err() != nil {
					break
				}
				if err != nil {
					failures = append(failures, conversionFailure{b.Title, err})
					task.finish(i, taskhistory.Failed, format, "AZW3", "conversion")
					continue
				}
				if warned {
					warnings = append(warnings, b.Title)
				}
			}
			ups = append(ups, up)
			indices = append(indices, i)
			sources, sourceFormats = append(sources, source), append(sourceFormats, format)
		}
		var sent []device.Book
		var err error
		if ctx.Err() == nil && len(ups) > 0 {
			start := func(i int) bool {
				output := strings.ToUpper(strings.TrimPrefix(filepath.Ext(ups[i].File), "."))
				return task.sending(indices[i], sources[i], sourceFormats[i], output)
			}
			progress := func(n int) { a.post(func() { a.busyDone = n }) }
			if tracked, ok := d.(trackedUSBUpload); ok {
				a.post(func() { a.busy, a.busyTotal = locales.DeviceSending(name), len(ups) })
				sent, err = tracked.SendTracked(ctx, ups, progress, start, func(i int, err error) {
					task.complete(indices[i], usbHistoryResult(err))
				})
				task.noteUSBIndexFailure(ups, indices, sent, err)
			} else {
				ready := 0
				for i, up := range ups {
					if start(i) {
						ups[ready], indices[ready] = up, indices[i]
						ready++
					}
				}
				if ready > 0 {
					a.post(func() { a.busy, a.busyTotal = locales.DeviceSending(name), ready })
					sent, err = d.Send(ctx, ups[:ready], progress)
					task.finishUSB(ups[:ready], indices[:ready], sent, err)
				}
			}
		}
		task.finishRemaining(ctx.Err() != nil)
		for _, work := range workdirs {
			_ = os.RemoveAll(work)
		}
		a.finishUSBTransfer(ctx, job, func() {
			a.sayDeviceErrors(err)
			for _, failure := range failures {
				a.toastErrorSummary(locales.DeviceKindleConversionFailed(failure.title), failure.err)
			}
			if len(warnings) > 0 {
				a.toast("%s", locales.DeviceKindleConversionWarnings(strings.Join(warnings, ", ")))
			}
			if len(unreadable) > 0 {
				a.toastError(errors.New(locales.WirelessNoFormat(strings.Join(unreadable, ", "), name)))
			}
			if len(sent) > 0 {
				a.toast("%s", locales.WirelessSent(len(sent), name))
			}
		})
	})
}

// readerUpload puts the requested file, metadata and cover into an upload.
// Any goroutine.
func readerUpload(lib *calibre.Library, b *calibre.Book, format string) (device.Upload, bool) {
	if format == "" {
		return device.Upload{}, false
	}
	det, err := lib.Details(b)
	if err != nil {
		return device.Upload{}, false
	}
	file := ""
	for _, f := range det.Files {
		if f.Format == format {
			file, err = lib.ResolveLibraryFile(f.Path)
			if err != nil {
				return device.Upload{}, false
			}
			if !strings.EqualFold(filepath.Ext(file), filepath.Ext(f.Path)) {
				// The path's extension determines the format copied to the reader.
				file = f.Path
			}
			break
		}
	}
	if file == "" {
		return device.Upload{}, false
	}
	up := device.Upload{File: file, Book: device.Book{
		UUID: b.UUID, Title: b.Title, TitleSort: b.Sort, Authors: b.Authors, AuthorSort: b.AuthorSort,
		Tags: b.Tags, Series: b.Series, SeriesIndex: b.SeriesIndex, Publisher: b.Publisher,
		Languages: b.Languages, Comments: det.Comments, Rating: b.Rating, Identifiers: det.Identifiers,
		Pubdate: b.Pubdate, Timestamp: b.Timestamp, LastModified: b.LastModified, ApplicationID: b.ID,
	}}
	if b.HasCover {
		if cover, err := lib.ResolveLibraryFile(lib.CoverPath(b)); err == nil {
			up.Cover, _ = os.ReadFile(cover)
		}
	}
	return up, true
}

// sendFilesToReader sends files dropped on a reader's page, with the
// metadata they carry.
func (a *App) sendFilesToReader(d device.Device, paths []string) {
	if d == nil || a.dev == nil || a.dev.busy != "" || a.busy != "" || a.loading {
		return
	}
	if d = sameReader(a.dev.list, d); d == nil {
		return
	}
	if d.Info().ReadOnly {
		a.toast("%s", locales.MtpReadOnly())
		return
	}
	name := d.Info().Name
	ctx, job := a.beginUSBTransfer(d, 0)
	a.run(func() {
		var ups []device.Upload
		var unreadable []string
		for _, p := range expandFiles(ctx, paths) {
			if ctx.Err() != nil {
				break
			}
			pr := calibre.Prepare(p, calibre.Metadata{}, nil)
			if !slices.Contains(d.Formats(), pr.Format) {
				unreadable = append(unreadable, strings.TrimSuffix(fileBase(p), "."+strings.ToLower(pr.Format)))
				continue
			}
			m := pr.Metadata
			ups = append(ups, device.Upload{File: p, Cover: pr.Cover, Book: device.Book{
				Title: m.Title, Authors: m.Authors, AuthorSort: m.AuthorSort, Tags: m.Tags, Series: m.Series,
				SeriesIndex: m.SeriesIndex, Publisher: m.Publisher, Languages: m.Languages, Comments: m.Comments,
				Identifiers: m.Identifiers, Pubdate: m.Pubdate,
			}})
		}
		var sent []device.Book
		var err error
		if ctx.Err() == nil && len(ups) > 0 {
			a.post(func() { a.busyTotal = len(ups) })
			sent, err = d.Send(ctx, ups, func(n int) { a.post(func() { a.busyDone = n }) })
		}
		a.finishUSBTransfer(ctx, job, func() {
			a.sayDeviceErrors(err)
			if len(unreadable) > 0 {
				a.toastError(errors.New(locales.WirelessNoFormat(strings.Join(unreadable, ", "), name)))
			}
			if len(sent) > 0 {
				a.toast("%s", locales.WirelessSent(len(sent), name))
			}
		})
	})
}

// expandFiles is paths with the e-books in the folders among them.
func expandFiles(ctx context.Context, paths []string) []string {
	var out []string
	for _, p := range paths {
		if ctx.Err() != nil {
			break
		}
		filepath.WalkDir(p, func(path string, d os.DirEntry, err error) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err == nil && d.IsDir() && strings.EqualFold(d.Name(), calibre.TrashDir) {
				return filepath.SkipDir
			}
			if err == nil && !d.IsDir() && (path == p || isEbook(path)) {
				out = append(out, path)
			}
			return nil
		})
	}
	return out
}

func fileBase(p string) string { return filepath.Base(p) }

// sayDeviceErrors toasts each file a reader didn't take.
func (a *App) sayDeviceErrors(err error) {
	if err == nil {
		return
	}
	errs := []error{err}
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		errs = j.Unwrap()
	}
	for _, e := range errs {
		switch {
		case errors.Is(e, context.Canceled):
		case errors.Is(e, mtp.ErrProtected):
			a.toastError(errors.New(locales.MtpProtected()))
		case errors.Is(e, mtp.ErrSpace):
			a.toastError(errors.New(locales.MtpSpace()))
		case errors.Is(e, mtp.ErrBackup):
			a.toastError(errors.New(locales.MtpBackupFailed()))
		case errors.Is(e, mtp.ErrVerify):
			a.toastError(errors.New(locales.MtpVerifyFailed()))
		default:
			a.toastError(e)
		}
	}
}

// deviceWritten shows a reader's books again after it changed.
func (a *App) deviceWritten(d device.Device) {
	if a.dev == nil {
		return
	}
	a.dev.on = nil
	if v := a.dev.view; v != nil && v.dev == d {
		a.loadDeviceBooks(v)
	}
}

// readerBooksOf are the reader's books that are the library's books of
// ids, by LPath.
// A reader's book matches as on its page (libIndex.match), so a book whose
// uuid is another of the library's isn't taken for one of ids by its title.
func (a *App) readerBooksOf(d device.Device, ids []int64) []string {
	want := make(map[int64]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	idx := a.libraryIndex()
	var out []string
	for _, it := range d.Books() {
		if lid, ok := idx.match(it.UUID, it.Title, it.Authors); ok && want[lid] {
			out = append(out, it.LPath)
		}
	}
	return out
}

// askRemoveFrom asks before removing the reader's books at lpaths; title
// is the one book's, "" for many.
func (a *App) askRemoveFrom(d device.Device, lpaths []string, title string) {
	if a.dev == nil || !device.CanRemove(d, lpaths) {
		return
	}
	if len(lpaths) > 1 {
		title = ""
	}
	a.dev.remove = readerRemoval{open: true, dev: d, lpaths: lpaths, title: title}
}

// removeFromReader deletes the reader's books at lpaths.
func (a *App) removeFromReader(d device.Device, lpaths []string) {
	if a.dev == nil || a.dev.busy != "" || a.busy != "" || !device.CanRemove(d, lpaths) || !slices.Contains(a.dev.list, d) {
		return
	}
	name := d.Info().Name
	a.dev.busy = d.Info().ID
	a.run(func() {
		before := len(d.Books())
		err := d.Delete(context.Background(), lpaths)
		gone := before - len(d.Books())
		a.post(func() {
			a.dev.busy = ""
			a.sayDeviceErrors(err)
			if gone > 0 {
				a.toast("%s", locales.WirelessRemoved(gone, name))
			}
			a.deviceWritten(d)
		})
	})
}

// addReaderBooksToLibrary adds the reader's books of ids to the library,
// with the metadata the reader has of them, as calibre's Add books to
// library does.
func (a *App) addReaderBooksToLibrary(v *deviceView, ids []int64) {
	lib := a.lib
	if lib == nil || a.busy != "" || a.dev == nil || a.dev.busy != "" {
		return
	}
	var items []device.Book
	for _, id := range ids {
		if it, ok := v.items[id]; ok {
			items = append(items, it)
		}
	}
	if len(items) == 0 {
		return
	}
	st := v.dev.Storage()
	if device.IsMTP(v.dev) {
		a.copyPortableBooks(v, items)
		return
	}
	a.busy, a.busyDone, a.busyTotal = locales.DeviceAdding(), 0, len(items)
	a.run(func() {
		added := 0
		var errs []error
		for i, it := range items {
			file, done, err := readerFile(context.Background(), st, it.LPath, it.Size)
			if err == nil {
				over := calibre.Metadata{
					Title: it.Title, Authors: it.Authors, AuthorSort: it.AuthorSort, Tags: it.Tags,
					Series: it.Series, SeriesIndex: it.SeriesIndex, Publisher: it.Publisher, Languages: it.Languages,
					Comments: it.Comments, Pubdate: it.Pubdate, Rating: it.Rating, Identifiers: it.Identifiers,
				}
				_, err = lib.ImportWith(file, over, it.Thumbnail)
				done()
			}
			if err != nil {
				errs = append(errs, errors.New(it.Title+" · "+presentError(err)))
			} else {
				added++
			}
			a.post(func() { a.busyDone = i + 1 })
		}
		a.post(func() {
			a.busy = ""
			for _, e := range errs {
				a.toastError(e)
			}
			a.reload(func() {
				if added > 0 {
					a.toast("%s", locales.DeviceAdded(added))
				}
				if v := a.dev.view; v != nil {
					a.matchDeviceBooks(v)
				}
			})
		})
	})
}

// MTP has no Calibre cache. Only read embedded metadata after copying and
// compare the exact bytes to avoid creating duplicates after a reconnect.
func (a *App) copyPortableBooks(v *deviceView, items []device.Book) {
	if !a.beginBatchWork(locales.DeviceAdding()) {
		return
	}
	lib, dev := a.lib, v.dev
	ctx, cancel := context.WithCancel(context.Background())
	a.busyStop, a.busyTotal = cancel, len(items)
	a.run(func() {
		defer cancel()
		matched := map[string]int64{}
		added := 0
		var issue error
		for i, item := range items {
			if ctx.Err() != nil {
				break
			}
			file, done, err := readerFile(ctx, dev.Storage(), item.LPath, item.Size)
			if err == nil {
				var hash string
				var size int64
				hash, size, err = calibre.FileFingerprint(file)
				if err == nil {
					var existing *calibre.Book
					existing, err = lib.BookWithFormatFingerprint(ctx, item.Format(), hash, size)
					if err == nil && existing != nil {
						matched[item.LPath] = existing.ID
					} else if err == nil && ctx.Err() == nil {
						matched[item.LPath], err = lib.Import(file)
						if err == nil {
							added++
						}
					}
				}
			}
			done()
			if err != nil {
				issue = err
				break
			}
			a.post(func() { a.busyDone = i + 1 })
		}
		stopped := ctx.Err() != nil
		a.post(func() {
			a.endBatchWork()
			a.busyStop = nil
			if issue != nil && !stopped {
				a.toastErrorSummary(locales.MtpRetry(), issue)
			}
			if a.lib != lib {
				return
			}
			a.reload(func() {
				if added > 0 {
					a.toast("%s", locales.DeviceAdded(added))
				}
				if a.deviceView() == v && v.dev == dev {
					a.matchDeviceBooks(v)
					for name, id := range matched {
						if a.byID[id] != nil {
							v.inLib[v.ids[name]] = id
						}
					}
				}
			})
		})
	})
}

// readerFile is the reader's file at lpath on this computer: where it is
// for a mounted reader, else a copy that done removes.
func readerFile(ctx context.Context, st device.Storage, lpath string, size int64) (string, func(), error) {
	if p := st.LocalPath(lpath); p != "" {
		return p, func() {}, nil
	}
	base := path.Base(lpath)
	if size <= 0 || size == 1<<63-1 || !filepath.IsLocal(base) || filepath.Base(base) != base || strings.ContainsAny(base, "\\:\x00") {
		return "", func() {}, os.ErrInvalid
	}
	src, err := st.Open(lpath)
	if err != nil {
		return "", func() {}, err
	}
	stop := context.AfterFunc(ctx, func() { _ = src.Close() })
	defer func() {
		if stop() {
			_ = src.Close()
		}
	}()
	dir, err := os.MkdirTemp("", "dalibre-reader-")
	if err != nil {
		return "", func() {}, err
	}
	done := func() { os.RemoveAll(dir) }
	dst := filepath.Join(dir, base)
	out, err := os.Create(dst)
	if err == nil {
		var n int64
		n, err = io.Copy(out, io.LimitReader(src, size+1))
		if err == nil && n != size {
			err = io.ErrUnexpectedEOF
		}
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		done()
		return "", func() {}, err
	}
	return dst, done, nil
}

// ejectReader ejects d, so it can be unplugged.
func (a *App) ejectReader(d device.Device) {
	if d == nil || device.IsMTP(d) || d.Info().ReadOnly || a.dev == nil || a.dev.busy != "" {
		return
	}
	name := d.Info().Name
	w := a.dev.watcher
	a.dev.busy = d.Info().ID
	a.dev.ejecting = d
	a.run(func() {
		err := w.Eject(d)
		a.post(func() {
			a.dev.busy, a.dev.ejecting = "", nil
			if err != nil {
				a.toastError(err)
				return
			}
			a.dev.list, a.dev.on = w.Devices(), nil
			if v := a.dev.view; v != nil && v.dev == d {
				a.dev.view = nil
				if a.page == pageDevice {
					a.page = pageLibrary
				}
			}
			a.toast("%s", locales.DeviceEjected(name))
		})
	})
}
