package kindle

import (
	"context"
	"crypto/rand"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"dalibre/internal/calibre"
	"dalibre/internal/device"
)

// Opening a reader must not download its books or create/update any Calibre
// records. Embedded metadata is read locally only after an explicit copy.
type mtpReader struct {
	st        device.Storage
	target    bookTransfer
	enabled   atomic.Bool
	backupDir string
	ops       sync.Mutex
	sent      map[string]device.Book
	mu        sync.RWMutex
	books     []device.Book
}

type bookTransfer interface {
	SupportsTransfer() bool
	PutBook(context.Context, string, string) (int64, error)
	CanRemove(string) bool
	RemoveVerified(context.Context, string, string) error
}

func RemovedBooksDir(backups string) string {
	if backups == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(backups), "mtp-removed")
}

func openMTP(ctx context.Context, st device.Storage, backups string) (device.Device, error) {
	target, _ := st.(bookTransfer)
	d := &mtpReader{st: st, target: target, backupDir: RemovedBooksDir(backups), sent: map[string]device.Book{}}
	if err := d.scan(ctx); err != nil {
		return nil, err
	}
	return d, nil
}
func (d *mtpReader) Info() device.Info {
	return device.Info{ID: d.st.ID(), Kind: "kindle", Name: "Kindle (MTP)", Model: d.st.USB().Name, ReadOnly: !d.enabled.Load() || !d.SupportsTransfer()}
}
func (d *mtpReader) Storage() device.Storage      { return d.st }
func (d *mtpReader) Usage() (int64, int64, error) { return d.st.Usage() }
func (d *mtpReader) SupportsTransfer() bool       { return d.target != nil && d.target.SupportsTransfer() }
func (d *mtpReader) EnableTransfer(enable bool)   { d.enabled.Store(enable && d.SupportsTransfer()) }
func (d *mtpReader) CanRemove(lp string) bool {
	return d.backupDir != "" && !d.Info().ReadOnly && d.target.CanRemove(lp)
}
func (d *mtpReader) Formats() []string {
	if d.Info().ReadOnly {
		return nil
	}
	return slices.Clone(Formats)
}
func (d *mtpReader) Close() { d.enabled.Store(false) }
func (d *mtpReader) Send(ctx context.Context, items []device.Upload, progress func(int)) ([]device.Book, error) {
	d.ops.Lock()
	defer d.ops.Unlock()
	if d.Info().ReadOnly {
		return nil, fs.ErrPermission
	}
	var sent []device.Book
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return sent, err
		}
		ext := strings.ToLower(filepath.Ext(item.File))
		if !slices.Contains(d.Formats(), strings.ToUpper(strings.TrimPrefix(ext, "."))) {
			return sent, fs.ErrPermission
		}
		b := item.Book
		title := calibre.BookFileName(b.Title, strings.Join(b.Authors, " & "), true)
		for len(title) > 145 {
			_, n := utf8.DecodeLastRuneInString(title)
			title = title[:len(title)-n]
		}
		name := strings.TrimLeft(title, ". ") + "-" + rand.Text()[:12] + ext
		size, err := d.target.PutBook(ctx, name, item.File)
		if err != nil {
			return sent, err
		}
		b.LPath, b.Size = "documents/"+name, size
		d.sent[b.LPath] = b
		sent = append(sent, b)
		if err := d.scan(context.Background()); err != nil {
			return sent, err
		}
		if progress != nil {
			progress(len(sent))
		}
	}
	return sent, nil
}
func (d *mtpReader) Delete(ctx context.Context, paths []string) error {
	d.ops.Lock()
	defer d.ops.Unlock()
	if !device.CanRemove(d, paths) {
		return fs.ErrPermission
	}
	for _, lp := range paths {
		if err := d.target.RemoveVerified(ctx, lp, d.backupDir); err != nil {
			return err
		}
		delete(d.sent, lp)
		if err := d.scan(context.Background()); err != nil {
			return err
		}
	}
	return nil
}
func (d *mtpReader) Books() []device.Book {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return slices.Clone(d.books)
}
func (d *mtpReader) Refresh(ctx context.Context) error {
	d.ops.Lock()
	defer d.ops.Unlock()
	if reloader, ok := d.st.(interface{ Reload(context.Context) error }); ok {
		if err := reloader.Reload(ctx); err != nil {
			return err
		}
	}
	return d.scan(ctx)
}
func (d *mtpReader) scan(ctx context.Context) error {
	var books []device.Book
	err := fs.WalkDir(d.st, "documents", func(name string, item fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		base := item.Name()
		if item.IsDir() {
			if strings.HasPrefix(base, ".") || strings.HasSuffix(strings.ToLower(base), ".sdr") {
				return fs.SkipDir
			}
			return nil
		}
		if !item.Type().IsRegular() || strings.HasPrefix(base, ".") || strings.EqualFold(base, "My Clippings.txt") {
			return nil
		}
		b := device.Book{LPath: name}
		if !slices.Contains(Formats, b.Format()) && !slices.Contains(KOReaderFormats, b.Format()) {
			return nil
		}
		info, err := item.Info()
		if err != nil {
			return err
		}
		b.Size = info.Size()
		b.Title = strings.TrimSuffix(base, path.Ext(base))
		b.TitleSort = b.Title
		if sent, ok := d.sent[name]; ok && sent.Size == b.Size {
			b = sent
		}
		books = append(books, b)
		return nil
	})
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.books = books
	d.mu.Unlock()
	return nil
}
