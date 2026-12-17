package usbms

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

var (
	ErrBackupInvalid = errors.New("invalid reading data backup")
	ErrDeviceBook    = errors.New("the original reader and the same edition are required")
)

// ReadingBackup identifies the exact manifest shown in the preview.
type ReadingBackup struct {
	Key, Device, Book string
	Created           time.Time
	Count             int
	digest            [sha256.Size]byte
}

type RestorePlan struct {
	Backup    ReadingBackup
	Add, Keep []string
}

func loadBackup(root *os.Root, key string) (ReadingBackup, snapshot, error) {
	var m snapshot
	var b ReadingBackup
	if !fs.ValidPath(key) || key == "." || strings.ContainsAny(key, "/\\:") || strings.HasPrefix(key, ".") {
		return b, m, ErrBackupInvalid
	}
	name := filepath.Join(key, "manifest.json")
	st, err := root.Lstat(name)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 16<<20 {
		return b, m, ErrBackupInvalid
	}
	raw, err := root.ReadFile(name)
	if err != nil {
		return b, m, err
	}
	if json.Unmarshal(raw, &m) != nil || m.Version != 1 || m.Device == "" || len(m.Files) == 0 || !fs.ValidPath(m.Book.Path) || strings.ContainsAny(m.Book.Path, "\\:") {
		return b, m, ErrBackupInvalid
	}
	return ReadingBackup{key, m.Device, m.Book.Path, m.Created, len(m.Files), sha256.Sum256(raw)}, m, nil
}

func ReadingBackups(dir string) ([]ReadingBackup, error) {
	if dir == "" {
		return nil, nil
	}
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	var list []ReadingBackup
	var issue error
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		b, _, err := loadBackup(root, e.Name())
		if err != nil {
			issue = err
			continue
		}
		list = append(list, b)
	}
	slices.SortFunc(list, func(a, b ReadingBackup) int { return b.Created.Compare(a.Created) })
	return list, issue
}

// Check symlinks even within the mount. A sidecar must never redirect a
// restore to some other folder on this device.
func safeRestorePath(root *os.Root, name string) error {
	if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:") {
		return ErrBackupInvalid
	}
	local, err := filepath.Localize(name)
	if err != nil {
		return err
	}
	for local != "." {
		info, err := root.Lstat(local)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return ErrBackupInvalid
		}
		local = filepath.Dir(local)
	}
	return nil
}

func (d *Device) PreviewRestore(ctx context.Context, b ReadingBackup) (RestorePlan, error) {
	return d.readingRestore(ctx, b, nil)
}

// RestoreMissing revalidates the preview and never replaces an existing file.
// If unplugged, a new preview will offer only the files still missing.
func (d *Device) RestoreMissing(ctx context.Context, plan RestorePlan) error {
	_, err := d.readingRestore(ctx, plan.Backup, &plan)
	return err
}

func (d *Device) readingRestore(ctx context.Context, b ReadingBackup, expected *RestorePlan) (RestorePlan, error) {
	plan := RestorePlan{Backup: b}
	mount := d.st.LocalPath(".")
	if mount == "" || d.cfg.BackupDir == "" || d.cfg.Sidecars == nil || d.info.ID != b.Device || readDriveInfo(d.st).str("device_store_uuid") != b.Device {
		return plan, ErrDeviceBook
	}
	archive, err := os.OpenRoot(d.cfg.BackupDir)
	if err != nil {
		return plan, err
	}
	defer archive.Close()
	actual, m, err := loadBackup(archive, b.Key)
	if err != nil || actual != b {
		return plan, ErrBackupInvalid
	}
	if !strings.HasPrefix(b.Book, d.cfg.EbookDir+"/") || !d.takes(b.Book) {
		return plan, ErrBackupInvalid
	}
	src, err := archive.OpenRoot(b.Key)
	if err != nil {
		return plan, err
	}
	defer src.Close()
	dst, err := os.OpenRoot(mount)
	if err != nil {
		return plan, err
	}
	defer dst.Close()
	if err := safeRestorePath(dst, b.Book); err != nil {
		return plan, err
	}
	book, err := copyAndHash(ctx, dst.FS(), b.Book, io.Discard)
	if err != nil || book != m.Book {
		return plan, ErrDeviceBook
	}
	paths := d.cfg.Sidecars(b.Book)
	missing := map[string]snapshotFile{}
	for _, f := range m.Files {
		allowed := slices.ContainsFunc(paths, func(p string) bool {
			return strings.EqualFold(f.Path, p) || strings.HasSuffix(p, ".sdr") && len(f.Path) > len(p) && f.Path[len(p)] == '/' && strings.EqualFold(f.Path[:len(p)], p)
		})
		if !allowed || safeRestorePath(src, f.Path) != nil || safeRestorePath(dst, f.Path) != nil {
			return plan, ErrBackupInvalid
		}
		check, err := copyAndHash(ctx, src.FS(), f.Path, io.Discard)
		if err != nil || check != f {
			return plan, ErrBackupInvalid
		}
		_, err = dst.Lstat(filepath.FromSlash(f.Path))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			plan.Add = append(plan.Add, f.Path)
			missing[f.Path] = f
		case err != nil:
			return plan, err
		default:
			plan.Keep = append(plan.Keep, f.Path)
		}
	}
	if expected == nil {
		return plan, nil
	}
	if !slices.Equal(plan.Add, expected.Add) || !slices.Equal(plan.Keep, expected.Keep) {
		return plan, ErrBackupInvalid
	}
	for _, name := range plan.Add {
		if err := ctx.Err(); err != nil {
			return plan, err
		}
		if err := restoreOne(ctx, src, dst, missing[name]); err != nil {
			return plan, err
		}
	}
	return plan, nil
}

func restoreOne(ctx context.Context, src, dst *os.Root, f snapshotFile) error {
	dir := filepath.FromSlash(path.Dir(f.Path))
	if err := dst.MkdirAll(dir, 0755); err != nil {
		return err
	}
	if err := safeRestorePath(dst, f.Path); err != nil {
		return err
	}
	tmp := filepath.Join(dir, ".calibreno-"+rand.Text()+".tmp")
	out, err := dst.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer dst.Remove(tmp)
	check, err := copyAndHash(ctx, src.FS(), f.Path, out)
	if err == nil {
		err = out.Sync()
	}
	if e := out.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if check != f {
		return ErrBackupInvalid
	}
	check, err = copyAndHash(ctx, dst.FS(), filepath.ToSlash(tmp), io.Discard)
	if err != nil {
		return err
	}
	if check.Size != f.Size || check.SHA256 != f.SHA256 {
		return ErrBackupInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := safeRestorePath(dst, f.Path); err != nil {
		return err
	}
	return publishReadingFile(dst, tmp, filepath.FromSlash(f.Path))
}
