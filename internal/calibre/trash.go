package calibre

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	ErrTrashConflict    = errors.New("the book, format or destination already exists")
	ErrTrashMissingBook = errors.New("restore the original book before restoring this format")
	ErrTrashInvalid     = errors.New("the recycle bin entry is incomplete or has changed")
	ErrTrashCustom      = errors.New("cannot safely archive this book's custom columns")
)

const trashBase = TrashDir + "/calibreno-v1"

type TrashItem struct {
	Key, Batch, Library, UUID, Title, Format string
	ID, Bytes                                int64
	Removed                                  time.Time
	Duplicate                                bool
}

type trashFormat struct {
	Name, Format string
	Size         int64
}

func (f trashFormat) file() string { return f.Name + "." + strings.ToLower(f.Format) }

type trashManifest struct {
	TrashItem
	Dir     string
	Formats []trashFormat
	Record  trashBook
	Hashes  map[string][sha256.Size]byte
}

func (m *trashManifest) folder() string  { return filepath.Join(trashBase, m.Key) }
func (m *trashManifest) payload() string { return filepath.Join(m.folder(), "content") }
func (m *trashManifest) source(dir string) string {
	if m.Format != "" {
		return filepath.Join(filepath.FromSlash(dir), m.Formats[0].file())
	}
	return filepath.FromSlash(dir)
}

func validTrashDir(dir string) bool {
	parts := strings.Split(dir, "/")
	return len(parts) >= 2 && !strings.HasPrefix(parts[0], ".") && fs.ValidPath(dir) && filepath.IsLocal(filepath.FromSlash(dir)) && !strings.ContainsAny(dir, "\\:")
}

func (m *trashManifest) valid() bool {
	if !validTrashDir(m.Dir) || m.UUID == "" || m.Library == "" || m.ID <= 0 || m.Hashes == nil {
		return false
	}
	if m.Format != "" && (len(m.Formats) != 1 || m.Formats[0].Format != m.Format) {
		return false
	}
	for _, f := range m.Formats {
		if !scanFileComponent(f.Name) || !scanFileComponent(f.Format) {
			return false
		}
	}
	return true
}

// Avoid following a link even to another directory inside this library.
func checkTrashPath(root *os.Root, name string) error {
	for name != "." {
		st, err := root.Lstat(name)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err == nil && st.Mode()&fs.ModeSymlink != 0 {
			return ErrTrashInvalid
		}
		name = filepath.Dir(name)
	}
	return nil
}

func trashHashes(root *os.Root, base string) (map[string][sha256.Size]byte, int64, error) {
	if err := checkTrashPath(root, base); err != nil {
		return nil, 0, err
	}
	hashes := map[string][sha256.Size]byte{}
	var size int64
	err := fs.WalkDir(root.FS(), filepath.ToSlash(base), func(name string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			return nil
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return ErrTrashInvalid
		}
		rel, err := filepath.Rel(base, filepath.FromSlash(name))
		if err != nil {
			return err
		}
		sum, err := scanLibraryFile(context.Background(), root, libraryScanFile{path: filepath.FromSlash(name), info: info}, true)
		if err != nil {
			return err
		}
		hashes[filepath.ToSlash(rel)] = sum
		size += info.Size()
		return nil
	})
	return hashes, size, err
}

func (m *trashManifest) verify(root *os.Root) error {
	hashes, size, err := trashHashes(root, m.payload())
	if err != nil {
		return err
	}
	if size != m.Bytes || !maps.Equal(hashes, m.Hashes) {
		return ErrTrashInvalid
	}
	return nil
}

func trashLibrary(tx *sql.Tx) (string, error) {
	var key string
	err := tx.QueryRow("SELECT uuid FROM library_id LIMIT 1").Scan(&key)
	if err == nil && key == "" {
		err = ErrTrashInvalid
	}
	return key, err
}

func describeTrash(tx *sql.Tx, id int64, format string) (*trashManifest, error) {
	m := &trashManifest{TrashItem: TrashItem{ID: id, Key: newUUID(), Removed: time.Now().UTC(), Format: strings.ToUpper(format)}, Hashes: make(map[string][sha256.Size]byte)}
	if err := tx.QueryRow("SELECT uuid,title,path FROM books WHERE id=?", id).Scan(&m.UUID, &m.Title, &m.Dir); err != nil {
		return nil, err
	}
	var err error
	m.Library, err = trashLibrary(tx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query("SELECT name,upper(format),uncompressed_size FROM data WHERE book=? AND (?='' OR format=?)", id, m.Format, m.Format)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var f trashFormat
		if err := rows.Scan(&f.Name, &f.Format, &f.Size); err != nil {
			return nil, err
		}
		m.Formats = append(m.Formats, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !m.valid() {
		return nil, ErrTrashInvalid
	}
	return m, nil
}

func (m *trashManifest) stage(tx *sql.Tx, root *os.Root) error {
	if m.Format == "" {
		if err := m.captureBook(tx); err != nil {
			return err
		}
	}
	src := m.source(m.Dir)
	st, err := root.Lstat(src)
	if err != nil {
		return err
	}
	if st.IsDir() != (m.Format == "") {
		return ErrTrashInvalid
	}
	m.Hashes, m.Bytes, err = trashHashes(root, src)
	if err != nil {
		return err
	}
	for i, f := range m.Formats {
		info, err := root.Lstat(filepath.Join(filepath.FromSlash(m.Dir), f.file()))
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return ErrTrashInvalid
		}
		m.Formats[i].Size = info.Size()
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := checkTrashPath(root, trashBase); err != nil {
		return err
	}
	if err := root.MkdirAll(trashBase, 0700); err != nil {
		return err
	}
	if err := root.Mkdir(m.folder(), 0700); err != nil {
		return err
	}
	staged := false
	defer func() {
		if !staged {
			_ = root.Remove(filepath.Join(m.folder(), "pending.json"))
			_ = root.Remove(m.folder())
		}
	}()
	pending := filepath.Join(m.folder(), "pending.json")
	file, err := root.OpenFile(pending, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if cerr := file.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	err = root.Rename(src, m.payload())
	staged = err == nil
	return err
}

func (m *trashManifest) detach(tx *sql.Tx) error {
	if m.Format != "" {
		if _, err := tx.Exec("DELETE FROM data WHERE book=? AND format=?", m.ID, m.Format); err != nil {
			return err
		}
		return touchTrashBook(tx, m.ID)
	}
	if _, err := tx.Exec("DELETE FROM books WHERE id=?", m.ID); err != nil {
		return err
	}
	for _, table := range []string{"books_pages_link", "metadata_dirtied", "annotations_dirtied", "book_storage"} {
		ok, err := hasTable(tx, table)
		if err != nil {
			return err
		}
		if ok {
			if _, err := tx.Exec("DELETE FROM "+table+" WHERE book=?", m.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *trashManifest) publish(root *os.Root) error {
	return root.Rename(filepath.Join(m.folder(), "pending.json"), filepath.Join(m.folder(), "item.json"))
}

func moveTrash(root *os.Root, from, to string) error {
	if err := checkTrashPath(root, to); err != nil {
		return err
	}
	if _, err := root.Lstat(to); err == nil {
		return ErrTrashConflict
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := root.MkdirAll(filepath.Dir(to), 0755); err != nil {
		return err
	}
	return root.Rename(from, to)
}

// TrashBooks moves all selected books as a single transaction.
func (l *Library) TrashBooks(ids []int64) error { return l.archive(ids, "", nil) }
func (l *Library) TrashFormat(id int64, format string) error {
	if format == "" {
		return ErrTrashInvalid
	}
	return l.archive([]int64{id}, format, nil)
}

func (l *Library) archive(ids []int64, format string, review *DuplicateReview) (err error) {
	if l.readOnly {
		return fs.ErrPermission
	}
	if len(ids) == 0 {
		return nil
	}
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if review != nil {
		if err := review.check(tx, root); err != nil {
			return err
		}
	}
	var staged []*trashManifest
	committed := false
	defer func() {
		if committed {
			return
		}
		for _, m := range staged {
			if e := moveTrash(root, m.payload(), m.source(m.Dir)); e != nil {
				err = errors.Join(err, e)
			} else {
				_ = root.Remove(filepath.Join(m.folder(), "pending.json"))
				_ = root.Remove(m.folder())
			}
		}
	}()
	batch := newUUID()
	for _, id := range ids {
		m, err := describeTrash(tx, id, format)
		if err != nil {
			return err
		}
		m.Batch = batch
		m.Duplicate = review != nil
		if err := m.stage(tx, root); err != nil {
			return err
		}
		staged = append(staged, m)
		if review != nil && m.Hashes["."] != review.Digest {
			return ErrBookChanged
		}
		if err := m.detach(tx); err != nil {
			return err
		}
	}
	if format == "" {
		if err := removeUnused(tx); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true
	for _, m := range staged {
		err = errors.Join(err, m.publish(root))
	}
	return err
}

func readTrash(root *os.Root, key, library, filename string) (*trashManifest, error) {
	if _, err := uuid.Parse(key); err != nil || len(key) != 36 {
		return nil, ErrTrashInvalid
	}
	path := filepath.Join(trashBase, key, filename)
	if err := checkTrashPath(root, path); err != nil {
		return nil, err
	}
	raw, err := root.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m trashManifest
	if json.Unmarshal(raw, &m) != nil || m.Key != key || m.Library != library || !m.valid() {
		return nil, ErrTrashInvalid
	}
	return &m, nil
}

// Reconcile a crash between the filesystem move and SQLite commit. Match the
// original UUID and format before putting anything back. Never replace a file.
func (m *trashManifest) recover(tx *sql.Tx, root *os.Root) error {
	var id int64
	err := tx.QueryRow("SELECT id FROM books WHERE uuid=?", m.UUID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) && m.Format == "" {
		return m.publish(root)
	}
	if err != nil {
		return err
	}
	if id != m.ID {
		return ErrTrashInvalid
	}
	if m.Format != "" {
		var count int
		if err := tx.QueryRow("SELECT count(*) FROM data WHERE book=? AND format=?", id, m.Format).Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			return m.publish(root)
		}
	}
	live, err := describeTrash(tx, id, m.Format)
	if err != nil {
		return err
	}
	dst := live.source(live.Dir)
	if dst != m.source(m.Dir) {
		return ErrTrashConflict
	}
	if _, err := root.Lstat(m.payload()); errors.Is(err, fs.ErrNotExist) {
		if _, err := root.Stat(dst); err != nil {
			return err
		}
	} else {
		if err := m.verify(root); err != nil {
			return err
		}
		if err := moveTrash(root, m.payload(), dst); err != nil {
			return err
		}
	}
	if err := root.Remove(filepath.Join(m.folder(), "pending.json")); err != nil {
		return err
	}
	return root.Remove(m.folder())
}

func (l *Library) TrashItems() ([]TrashItem, error) {
	return l.trashEntries(false)
}

func (l *Library) RecoverTrash() error {
	if l.readOnly {
		return nil
	}
	_, err := l.trashEntries(true)
	return err
}

func (l *Library) trashEntries(recoverOnly bool) ([]TrashItem, error) {
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := checkTrashPath(root, trashBase); err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(root.FS(), trashBase)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	tx, err := l.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	library, err := trashLibrary(tx)
	if err != nil {
		return nil, err
	}
	var out []TrashItem
	var issues []error
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		key := entry.Name()
		if l.readOnly {
			m, e := readTrash(root, key, library, "item.json")
			if e == nil {
				out = append(out, m.TrashItem)
			}
			continue
		}
		if _, err := root.Lstat(filepath.Join(trashBase, key, "restoring.json")); err == nil {
			m, e := readTrash(root, key, library, "item.json")
			if e == nil {
				e = m.recoverRestore(tx, root)
			}
			if e != nil {
				issues = append(issues, fmt.Errorf("%s: %w", key, e))
				continue
			}
			if _, e := root.Lstat(filepath.Join(trashBase, key)); errors.Is(e, fs.ErrNotExist) {
				continue
			}
		}
		if _, err := root.Lstat(filepath.Join(trashBase, key, "pending.json")); err == nil {
			m, e := readTrash(root, key, library, "pending.json")
			if e == nil {
				e = m.recover(tx, root)
			}
			if e != nil {
				issues = append(issues, fmt.Errorf("%s: %w", key, e))
				continue
			}
			if _, e := root.Lstat(filepath.Join(trashBase, key)); errors.Is(e, fs.ErrNotExist) {
				continue
			}
		}
		if recoverOnly {
			continue
		}
		m, e := readTrash(root, key, library, "item.json")
		if e == nil {
			_, e = root.Lstat(m.payload())
		}
		if e != nil {
			issues = append(issues, fmt.Errorf("%s: %w", key, e))
			continue
		}
		out = append(out, m.TrashItem)
	}
	slices.SortFunc(out, func(a, b TrashItem) int { return b.Removed.Compare(a.Removed) })
	return out, errors.Join(issues...)
}

// RestoreTrash restores a single entry or an entire reviewed batch. The
// database and all moved payloads are rolled back together on failure.
func (l *Library) RestoreTrash(keys []string) (err error) {
	if l.readOnly {
		return fs.ErrPermission
	}
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	library, err := trashLibrary(tx)
	if err != nil {
		return err
	}
	type moved struct {
		m      *trashManifest
		target string
	}
	var done []moved
	committed := false
	defer func() {
		if committed {
			return
		}
		// A restored format may be inside a directory restored earlier
		// in this transaction. Return the file before moving its parent.
		for _, v := range slices.Backward(done) {
			e := moveTrash(root, v.target, v.m.payload())
			if e == nil {
				e = root.Remove(v.m.intent())
			}
			err = errors.Join(err, e)
		}
	}()
	for _, key := range keys {
		m, err := readTrash(root, key, library, "item.json")
		if err != nil {
			return err
		}
		if err := m.verify(root); err != nil {
			return err
		}
		id, dir, err := m.restoreRecord(tx)
		if err != nil {
			return err
		}
		if !validTrashDir(dir) {
			return ErrTrashInvalid
		}
		dst := m.source(dir)
		if err := m.beginRestore(root, id, dir); err != nil {
			return err
		}
		if err := moveTrash(root, m.payload(), dst); err != nil {
			_ = root.Remove(m.intent())
			return err
		}
		done = append(done, moved{m, dst})
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	committed = true
	for _, v := range done {
		err = errors.Join(err, v.m.finishRestore(root))
	}
	return err
}

// PurgeTrash only removes the exact entries named in the confirmation.
func (l *Library) PurgeTrash(keys []string) error {
	if l.readOnly {
		return fs.ErrPermission
	}
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	library, err := trashLibrary(tx)
	if err != nil {
		return err
	}
	// A stale item must stop the whole confirmation before the first
	// irreversible deletion. Also recheck each item at the point of use
	// if other files were examined in between.
	checked := func(key string) (*trashManifest, error) {
		m, err := readTrash(root, key, library, "item.json")
		if err != nil {
			return nil, err
		}
		return m, m.verify(root)
	}
	if len(keys) > 1 {
		seen := make(map[string]bool, len(keys))
		for _, key := range keys {
			if seen[key] {
				return ErrTrashInvalid
			}
			seen[key] = true
			if _, err := checked(key); err != nil {
				return err
			}
		}
	}
	for _, key := range keys {
		m, err := checked(key)
		if err != nil {
			return err
		}
		if err := root.RemoveAll(m.payload()); err != nil {
			return err
		}
		if err := root.Remove(filepath.Join(m.folder(), "item.json")); err != nil {
			return err
		}
		if err := root.Remove(m.folder()); err != nil {
			return err
		}
	}
	return nil
}
