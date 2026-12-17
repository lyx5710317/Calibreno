package usbms

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type snapshotFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type snapshot struct {
	Version int            `json:"version"`
	Created time.Time      `json:"created"`
	Device  string         `json:"device"`
	Book    snapshotFile   `json:"book"`
	Files   []snapshotFile `json:"files"`
}

// prepareRemoval returns only paths covered by the snapshot, children first.
// Use the live directory rather than metadata.calibre. Other readers can use
// formats we don't recognize and keep notes in the same directory.
func (d *Device) prepareRemoval(ctx context.Context, lp string) ([]string, error) {
	if d.cfg.Sidecars == nil {
		return nil, nil
	}
	dir := path.Dir(lp)
	entries, err := fs.ReadDir(d.st, dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	candidates := d.cfg.Sidecars(lp)
	stem := strings.TrimSuffix(lp, path.Ext(lp))
	var roots []string
	found := false
	for _, e := range entries {
		name := path.Join(dir, e.Name())
		if name == lp {
			if !e.Type().IsRegular() {
				return nil, fs.ErrInvalid
			}
			found = true
			continue
		}
		if !strings.EqualFold(strings.TrimSuffix(name, path.Ext(name)), stem) {
			continue
		}
		if !slices.ContainsFunc(candidates, func(s string) bool { return strings.EqualFold(s, name) }) {
			return nil, nil // A sibling format still needs the notes.
		}
		if e.Type()&fs.ModeSymlink != 0 {
			return nil, fs.ErrInvalid
		}
		roots = append(roots, name)
	}
	if !found || len(roots) == 0 {
		return nil, nil
	}
	if d.cfg.BackupDir == "" {
		return nil, errors.New("no local folder for reading data backup")
	}
	if err := os.MkdirAll(d.cfg.BackupDir, 0700); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(d.cfg.BackupDir, ".pending-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	m := snapshot{Version: 1, Created: time.Now().UTC(), Device: d.info.ID}
	m.Book, err = copyAndHash(ctx, d.st, lp, io.Discard)
	if err != nil {
		return nil, err
	}
	var cleanup []string
	for _, root := range roots {
		err = fs.WalkDir(d.st, root, func(name string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			cleanup = append(cleanup, name)
			if e.IsDir() {
				return nil
			}
			if !e.Type().IsRegular() {
				return fs.ErrInvalid
			}
			item, err := d.backupFile(ctx, tmp, name)
			if err != nil {
				return err
			}
			m.Files = append(m.Files, item)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	slices.Reverse(cleanup)
	if len(m.Files) == 0 {
		return cleanup, nil
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(tmp, "manifest.json"), data, 0600); err != nil {
		return nil, err
	}
	dst := filepath.Join(d.cfg.BackupDir, m.Created.Format("20060102T150405Z")+"-"+strings.TrimPrefix(filepath.Base(tmp), ".pending-"))
	if err := os.Rename(tmp, dst); err != nil {
		return nil, err
	}
	return cleanup, nil
}

func (d *Device) backupFile(ctx context.Context, tmp, name string) (snapshotFile, error) {
	rel, err := filepath.Localize(name)
	if err != nil {
		return snapshotFile{}, err
	}
	file := filepath.Join(tmp, rel)
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return snapshotFile{}, err
	}
	out, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return snapshotFile{}, err
	}
	item, err := copyAndHash(ctx, d.st, name, out)
	if err == nil {
		err = out.Sync()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return snapshotFile{}, err
	}
	check, err := copyAndHash(ctx, os.DirFS(tmp), name, io.Discard)
	if err != nil {
		return snapshotFile{}, err
	}
	if check != item {
		return snapshotFile{}, fmt.Errorf("%s: backup checksum mismatch", name)
	}
	return item, nil
}

func copyAndHash(ctx context.Context, source fs.FS, name string, out io.Writer) (snapshotFile, error) {
	f, err := source.Open(name)
	if err != nil {
		return snapshotFile{}, err
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return snapshotFile{}, err
	}
	if !before.Mode().IsRegular() {
		return snapshotFile{}, fs.ErrInvalid
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, hash), readerCtx{ctx, f})
	if err != nil {
		return snapshotFile{}, err
	}
	after, err := f.Stat()
	if err != nil {
		return snapshotFile{}, err
	}
	if n != before.Size() || n != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return snapshotFile{}, fmt.Errorf("%s: file changed during backup", name)
	}
	return snapshotFile{name, n, hex.EncodeToString(hash.Sum(nil))}, nil
}
