// Package usbms is calibre's library on a reader that is a storage of
// files (calibre's USBMS driver, which its Kindle and Kobo drivers build
// on): the book files in the reader's folder for them, and calibre's own
// record of them, metadata.calibre and driveinfo.calibre (cache.go).
// Drivers give a Config for their reader; Open reads the library.
package usbms

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"dalibre/internal/calibre"
	"dalibre/internal/device"
	"dalibre/internal/ebookmeta"
)

// Config is what a driver says of its reader.
type Config struct {
	// Info is the reader's kind, name, model and firmware; its ID comes
	// from driveinfo.calibre.
	Info device.Info
	// EbookDir is the folder books go in, as "documents"; "" for the
	// storage's root.
	EbookDir string
	// SubDirs lets books be in folders under EbookDir, as the template
	// makes them.
	SubDirs bool
	// Formats are the formats the reader takes, best first, upper case.
	// Files of other formats aren't the library's.
	Formats []string
	// Template places a sent book under EbookDir; DefaultTemplate when "".
	Template string
	// ThumbnailHeight is the height of the covers kept in
	// metadata.calibre.
	ThumbnailHeight int
	// Sidecars are the files and folders the reader keeps beside the book
	// at lpath (its notes, its page numbers), removed with it.
	Sidecars func(lpath string) []string
	// BackupDir stores verified local snapshots before sidecar removal.
	BackupDir string
	// SkipDir reports whether the folder name (a path from the storage's
	// root) holds no books, to leave it out of the scan.
	SkipDir func(name string) bool
	// AfterSend is called once a book's file is on the reader, for what
	// else the reader needs, as a Kindle's cover thumbnail. file is the
	// file sent, on this computer.
	AfterSend func(st device.Storage, b device.Book, file string, cover []byte)
	// LibraryUUID, when set, is called on sending to know the library
	// sending, recorded in driveinfo.calibre as calibre does.
	LibraryUUID func() string
}

// Device is a reader's library.
type Device struct {
	cfg  Config
	st   device.Storage
	info device.Info

	// File mutations and cache rebuilds are serialized. Book snapshots stay
	// available during a transfer under the shorter state lock.
	work    sync.Mutex
	mu      sync.Mutex
	entries []entry // as metadata.calibre lists them, after a scan
	books   []device.Book
	di      driveInfo
}

// Open reads the library on st: driveinfo.calibre (made when missing, as
// calibre makes it), metadata.calibre, and the book files, whose new ones
// it reads the metadata of. It writes metadata.calibre again when the
// files changed since.
func Open(ctx context.Context, st device.Storage, cfg Config) (*Device, error) {
	if cfg.Template == "" {
		cfg.Template = DefaultTemplate
	}
	if cfg.ThumbnailHeight == 0 {
		cfg.ThumbnailHeight = 500
	}
	d := &Device{cfg: cfg, st: st, info: cfg.Info}
	d.di = readDriveInfo(st)
	if d.di.str("device_store_uuid") == "" {
		d.di.set("device_store_uuid", newUUID())
	}
	if d.di.str("device_name") == "" {
		name := cfg.Info.Model
		if name == "" {
			name = cfg.Info.Name
		}
		d.di.set("device_name", name)
	}
	if _, ok := d.di["location_code"]; !ok {
		d.di.set("location_code", "main")
	}
	if _, ok := d.di["last_library_uuid"]; !ok {
		d.di.set("last_library_uuid", nil)
	}
	prefix := ""
	if p := st.LocalPath("."); p != "" {
		prefix = strings.TrimSuffix(filepath.ToSlash(p), "/") + "/"
	}
	d.di.set("prefix", prefix)
	d.di.set("date_last_connected", time.Now().UTC().Format(dateLayout))
	if err := d.di.write(st); err != nil {
		return nil, err
	}
	d.info.ID = d.di.str("device_store_uuid")
	if err := d.Refresh(ctx); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *Device) Info() device.Info       { return d.info }
func (d *Device) Storage() device.Storage { return d.st }
func (d *Device) Formats() []string       { return slices.Clone(d.cfg.Formats) }
func (d *Device) Close()                  {}

func (d *Device) Usage() (free, total int64, err error) { return d.st.Usage() }

func (d *Device) Books() []device.Book {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.books)
}

// takes reports whether the reader takes the file at lpath.
func (d *Device) takes(lpath string) bool {
	ext := strings.ToUpper(strings.TrimPrefix(path.Ext(lpath), "."))
	return ext != "" && slices.Contains(d.cfg.Formats, ext)
}

// Refresh scans the reader's books, as calibre's USBMS books() does: the
// files of the formats it takes under EbookDir; those metadata.calibre
// has keep its metadata, the new ones are read; the entries whose file is
// gone are dropped.
func (d *Device) Refresh(ctx context.Context) error {
	d.work.Lock()
	defer d.work.Unlock()
	cached, err := readCache(d.st)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		// A broken cache is calibre's to mend too: start afresh, as it does.
		cached = nil
	}
	files, err := d.scan(ctx)
	if err != nil {
		return err
	}
	changed := false
	var entries []entry
	seen := map[string]bool{}
	// Cached entries first, in their order, then the new files.
	for _, e := range cached {
		lp := e.str("lpath")
		size, ok := files[lp]
		if !ok || seen[lp] {
			changed = true
			continue
		}
		seen[lp] = true
		if int64(e.num("size")) != size {
			e.set("size", size)
			changed = true
		}
		entries = append(entries, e)
	}
	var fresh []string
	for lp := range files {
		if !seen[lp] {
			fresh = append(fresh, lp)
		}
	}
	slices.Sort(fresh)
	for _, lp := range fresh {
		if err := ctx.Err(); err != nil {
			return err
		}
		b := d.readBook(lp, files[lp])
		entries = append(entries, newEntry(b))
		changed = true
	}
	if changed {
		if err := writeCache(d.st, entries); err != nil {
			return err
		}
	}
	d.mu.Lock()
	d.entries = entries
	d.books = booksOf(entries)
	d.mu.Unlock()
	return nil
}

func booksOf(es []entry) []device.Book {
	out := make([]device.Book, len(es))
	for i, e := range es {
		out[i] = e.book()
	}
	return out
}

// scan lists the book files under EbookDir with their sizes, by lpath.
func (d *Device) scan(ctx context.Context) (map[string]int64, error) {
	root := d.cfg.EbookDir
	if root == "" {
		root = "."
	}
	files := map[string]int64{}
	err := fs.WalkDir(d.st, root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			if p == root && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll // no books yet
			}
			return nil // an unreadable folder is skipped, as calibre does
		}
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if e.IsDir() {
			if p == root {
				return nil
			}
			name := e.Name()
			if !d.cfg.SubDirs || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".sdr") ||
				(d.cfg.SkipDir != nil && d.cfg.SkipDir(p)) {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(e.Name(), ".") || !e.Type().IsRegular() || !d.takes(p) {
			return nil
		}
		fi, err := e.Info()
		if err != nil {
			return nil
		}
		files[p] = fi.Size()
		return nil
	})
	return files, err
}

// readBook reads the metadata of the file at lpath, which calibre hasn't
// seen: what the file says, else its name.
func (d *Device) readBook(lpath string, size int64) device.Book {
	file, done := d.localFile(lpath)
	defer done()
	m := ebookmeta.FromFileName(lpath)
	if file != "" {
		m, _ = ebookmeta.Read(file)
	}
	b := device.Book{
		LPath: lpath, UUID: newUUID(), Title: m.Title, Authors: m.Authors,
		Tags: m.Tags, Series: m.Series, SeriesIndex: m.SeriesIndex, Publisher: m.Publisher,
		Comments: m.Description, Pubdate: m.Pubdate, Size: size, Mime: mimeOf(lpath),
		Identifiers: map[string]string{},
	}
	if m.ISBN != "" {
		b.Identifiers["isbn"] = m.ISBN
	}
	if m.ASIN != "" {
		b.Identifiers["mobi-asin"] = m.ASIN
	}
	if code := calibre.LanguageCode(m.Language); code != "" {
		b.Languages = []string{code}
	}
	if b.Title == "" {
		b.Title = "Unknown"
	}
	if len(b.Authors) == 0 {
		b.Authors = []string{"Unknown"}
	}
	b.TitleSort = calibre.TitleSort(b.Title)
	b.AuthorSort = calibre.AuthorsSort(b.Authors)
	if fi, err := fs.Stat(d.st, lpath); err == nil {
		b.Timestamp, b.LastModified = fi.ModTime(), fi.ModTime()
	}
	if len(m.Cover) > 0 {
		b.Thumbnail = Thumbnail(m.Cover, d.cfg.ThumbnailHeight)
	}
	return b
}

// localFile is the file at lpath on this computer, copied there when the
// storage has no path for it; done removes the copy.
func (d *Device) localFile(lpath string) (string, func()) {
	if p := d.st.LocalPath(lpath); p != "" {
		return p, func() {}
	}
	src, err := d.st.Open(lpath)
	if err != nil {
		return "", func() {}
	}
	defer src.Close()
	tmp, err := os.CreateTemp("", "dalibre-device-*"+path.Ext(lpath))
	if err != nil {
		return "", func() {}
	}
	_, err = io.Copy(tmp, src)
	tmp.Close()
	if err != nil {
		os.Remove(tmp.Name())
		return "", func() {}
	}
	return tmp.Name(), func() { os.Remove(tmp.Name()) }
}

// Send copies the files to the reader where calibre would put them, and
// records them in metadata.calibre with their metadata and a thumbnail of
// their cover. Only a matching book UUID permits a replacement.
func (d *Device) Send(ctx context.Context, uploads []device.Upload, progress func(done int)) ([]device.Book, error) {
	return d.SendTracked(ctx, uploads, progress, nil, nil)
}

// SendTracked reports each file separately from the final device index
// update. A false start skips a book before anything is copied.
func (d *Device) SendTracked(ctx context.Context, uploads []device.Upload, progress func(done int), start func(index int) bool, finish func(index int, err error)) ([]device.Book, error) {
	d.work.Lock()
	defer d.work.Unlock()
	prefix := 0
	if p := d.st.LocalPath("."); p != "" {
		prefix = len(strings.TrimSuffix(filepath.ToSlash(p), "/")) + 1
	}
	var sent []device.Book
	var errs []error
	batch := map[string]device.Book{} // by case-folded lpath
	for i, up := range uploads {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		if start != nil && !start(i) {
			if progress != nil {
				progress(i + 1)
			}
			continue
		}
		b, err := d.sendOne(ctx, up, prefix, batch)
		if finish != nil {
			finish(i, err)
		}
		if err != nil {
			errs = append(errs, &SendError{Title: up.Book.Title, Index: i, Err: err})
		} else {
			sent = append(sent, b)
			batch[strings.ToLower(b.LPath)] = b
		}
		if progress != nil {
			progress(i + 1)
		}
	}
	if len(sent) > 0 {
		d.mu.Lock()
		for _, b := range sent {
			at := slices.IndexFunc(d.entries, func(e entry) bool { return e.str("lpath") == b.LPath })
			if at >= 0 {
				d.entries[at].update(b)
			} else {
				d.entries = append(d.entries, newEntry(b))
			}
		}
		err := writeCache(d.st, d.entries)
		d.books = booksOf(d.entries)
		d.mu.Unlock()
		if err != nil {
			errs = append(errs, err)
		}
		if d.cfg.LibraryUUID != nil {
			if id := d.cfg.LibraryUUID(); id != "" {
				d.mu.Lock()
				d.di.set("last_library_uuid", id)
				err := d.di.write(d.st)
				d.mu.Unlock()
				if err != nil {
					errs = append(errs, err)
				}
			}
		}
	}
	return sent, errors.Join(errs...)
}

// SendError is a file that couldn't be sent.
type SendError struct {
	Title string
	Index int // zero-based index in the submitted batch
	Err   error
}

func (e *SendError) Error() string { return e.Title + ": " + e.Err.Error() }
func (e *SendError) Unwrap() error { return e.Err }

// freePath is lp, or, when another book (by uuid) is there or was sent
// there in this batch, lp numbered as "Title - Author (2).azw3", so that
// sending a book never replaces a different one.
func (d *Device) freePath(ctx context.Context, lp, uuid string, batch map[string]device.Book) (string, error) {
	// Called under work, which also serializes Refresh and Delete. Avoid
	// holding the snapshot mutex while querying a slow mounted volume.
	ext := path.Ext(lp)
	base := strings.TrimSuffix(lp, ext)
	for n := 1; ; n++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		p := lp
		if n > 1 {
			p = fmt.Sprintf("%s (%d)%s", base, n, ext)
		}
		if b, ok := batch[strings.ToLower(p)]; ok {
			if b.UUID == uuid {
				return b.LPath, nil
			}
			continue
		}
		at := slices.IndexFunc(d.entries, func(e entry) bool { return strings.EqualFold(e.str("lpath"), p) })
		if at >= 0 {
			if d.entries[at].str("uuid") == uuid {
				return d.entries[at].str("lpath"), nil
			}
			continue
		}
		// The reader may have received files outside Calibreno since
		// the last scan. An unknown file is always a different book.
		if _, err := fs.Stat(d.st, p); errors.Is(err, fs.ErrNotExist) {
			return p, nil
		} else if err != nil {
			return "", err
		}
	}
}

func (d *Device) sendOne(ctx context.Context, up device.Upload, prefix int, batch map[string]device.Book) (device.Book, error) {
	ext := strings.ToLower(filepath.Ext(up.File))
	b := up.Book
	if !d.takes("x" + ext) {
		return b, ErrFormat
	}
	if b.UUID == "" {
		b.UUID = newUUID()
	}
	if len(b.Authors) == 0 {
		b.Authors = []string{"Unknown"}
	}
	if b.AuthorSort == "" {
		b.AuthorSort = calibre.AuthorsSort(b.Authors)
	}
	if b.TitleSort == "" {
		b.TitleSort = calibre.TitleSort(b.Title)
	}
	b.LPath = uploadPath(d.cfg.Template, d.cfg.EbookDir, d.cfg.SubDirs, b, ext, prefix)
	src, err := os.Open(up.File)
	if err != nil {
		return b, err
	}
	defer src.Close()
	before, err := src.Stat()
	if err != nil {
		return b, err
	}
	if !before.Mode().IsRegular() || before.Size() == 0 {
		return b, fs.ErrInvalid
	}
	// Written beside the book and moved over it once whole, so a copy that
	// fails leaves the book that was there. The dot keeps scans off it.
	part := path.Join(path.Dir(b.LPath), ".calibreno-"+newUUID()+".part")
	dst, err := d.st.Create(part)
	if err != nil {
		return b, err
	}
	n, err := io.Copy(dst, readerCtx{ctx, src})
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		b.LPath, err = d.freePath(ctx, b.LPath, b.UUID, batch)
	}
	if err == nil {
		// A removable volume may acknowledge a write but retain a short
		// file. Check the closed copy before replacing the previous book.
		if staged, statErr := fs.Stat(d.st, part); statErr != nil {
			err = statErr
		} else if !staged.Mode().IsRegular() || staged.Size() != n {
			err = fmt.Errorf("incomplete device copy of %s: expected %d bytes, got %d", b.LPath, n, staged.Size())
		}
	}
	if err == nil {
		after, statErr := os.Stat(up.File)
		switch {
		case statErr != nil:
			err = statErr
		case !os.SameFile(before, after) || n != before.Size() || n != after.Size() || !before.ModTime().Equal(after.ModTime()):
			err = fmt.Errorf("%s changed during transfer", up.File)
		case ctx.Err() != nil:
			err = ctx.Err()
		default:
			err = d.st.Rename(part, b.LPath)
		}
	}
	if err != nil {
		d.st.Remove(part)
		return b, err
	}
	b.Size = n
	b.Mime = mimeOf(b.LPath)
	now := time.Now()
	if b.Timestamp.IsZero() {
		b.Timestamp = now
	}
	if b.LastModified.IsZero() {
		b.LastModified = now
	}
	if len(up.Cover) > 0 {
		b.Thumbnail = Thumbnail(up.Cover, d.cfg.ThumbnailHeight)
	} else if m, err := ebookmeta.Read(up.File); err == nil && len(m.Cover) > 0 {
		b.Thumbnail = Thumbnail(m.Cover, d.cfg.ThumbnailHeight)
	}
	if d.cfg.AfterSend != nil {
		d.cfg.AfterSend(d.st, b, up.File, up.Cover)
	}
	return b, nil
}

// ErrFormat is a file of a format the reader doesn't take.
var ErrFormat = errors.New("the reader doesn’t take this format")

// readerCtx stops a copy when ctx is done.
type readerCtx struct {
	ctx context.Context
	r   io.Reader
}

func (r readerCtx) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// Delete removes the books' files from the reader, with what the reader
// keeps beside them, and the folders left empty, as calibre does; then
// their entries in metadata.calibre.
func (d *Device) Delete(ctx context.Context, lpaths []string) error {
	d.work.Lock()
	defer d.work.Unlock()
	var errs []error
	gone := map[string]bool{}
	for _, lp := range lpaths {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		if !fs.ValidPath(lp) || !d.takes(lp) {
			continue
		}
		cleanup, err := d.prepareRemoval(ctx, lp)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", lp, err))
			continue
		}
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		err = d.st.Remove(lp)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		gone[lp] = true
		if err == nil {
			for _, s := range cleanup {
				if err := d.st.Remove(s); err != nil && !errors.Is(err, fs.ErrNotExist) {
					errs = append(errs, fmt.Errorf("%s: %w", s, err))
				}
			}
		}
		d.removeEmptyDirs(path.Dir(lp))
	}
	if len(gone) > 0 {
		d.mu.Lock()
		d.entries = slices.DeleteFunc(d.entries, func(e entry) bool { return gone[e.str("lpath")] })
		err := writeCache(d.st, d.entries)
		d.books = booksOf(d.entries)
		d.mu.Unlock()
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// removeEmptyDirs removes dir and its parents while they are empty, up to
// EbookDir, which stays (os.removedirs in calibre).
func (d *Device) removeEmptyDirs(dir string) {
	inside := func(dir string) bool {
		if d.cfg.EbookDir == "" {
			return dir != "." && dir != "/"
		}
		return strings.HasPrefix(dir, d.cfg.EbookDir+"/")
	}
	for inside(dir) {
		ents, err := fs.ReadDir(d.st, dir)
		if err != nil || len(ents) > 0 {
			return
		}
		if d.st.Remove(dir) != nil {
			return
		}
		dir = path.Dir(dir)
	}
}
