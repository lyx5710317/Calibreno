package calibre

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// recoveryBookDirectory verifies the actual folder belongs to the selected
// book. Aliases are unsuitable for writing or moving a recovery target.
func (l *Library) recoveryBookDirectory(b *Book) (string, error) {
	if b == nil || b.ID <= 0 || b.UUID == "" {
		return "", ErrBookChanged
	}
	dir, err := l.ResolveLibraryDirectory(l.Dir(b))
	if err != nil {
		return "", err
	}
	root, err := recoveryCanonicalRoot(l.Root)
	if err != nil {
		return "", err
	}
	expected := filepath.Join(root, filepath.FromSlash(b.Path))
	if !equalRecoveryPath(dir, expected) {
		return "", ErrLibraryFileOutside
	}
	return dir, nil
}

func equalRecoveryPath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func recoveryCanonicalRoot(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

func (l *Library) checkRecoveryBookFiles(b *Book) (string, *Details, error) {
	dir, err := l.recoveryBookDirectory(b)
	if err != nil {
		return "", nil, err
	}
	details, err := l.Details(b)
	if err != nil {
		return "", nil, err
	}
	for _, f := range details.Files {
		resolved, err := l.ResolveLibraryFile(f.Path)
		if err != nil {
			return "", nil, err
		}
		info, err := os.Lstat(f.Path)
		if err != nil {
			return "", nil, err
		}
		if !info.Mode().IsRegular() || !equalRecoveryPath(filepath.Dir(resolved), dir) {
			return "", nil, ErrLibraryFileOutside
		}
	}
	for _, name := range []string{"metadata.opf", "cover.jpg"} {
		if info, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			if !info.Mode().IsRegular() {
				return "", nil, ErrLibraryFileOutside
			}
		} else if !errors.Is(err, os.ErrNotExist) || name == "cover.jpg" && b.HasCover {
			return "", nil, err
		}
	}
	return dir, details, nil
}

// CheckRecoveryMetadataWrite finds the destination that UpdateMetadataChecked
// will use and rejects ambiguous or unsafe book layouts before any update.
func (l *Library) CheckRecoveryMetadataWrite(b *Book, m Metadata) (string, error) {
	dir, details, err := l.checkRecoveryBookFiles(b)
	if err != nil {
		return "", err
	}
	m.normalize()
	keepNames := l.keepNames.Load()
	path := BookPath(b.ID, m.Title, m.Authors[0], keepNames)
	fileName := BookFileName(m.Title, m.Authors[0], keepNames)
	root, err := recoveryCanonicalRoot(l.Root)
	if err != nil {
		return "", err
	}
	dst := filepath.Join(root, filepath.FromSlash(path))
	if !withinLibrary(root, dst) {
		return "", ErrLibraryFileOutside
	}
	if parent, err := os.Lstat(filepath.Dir(dst)); err == nil {
		if !parent.IsDir() {
			return "", ErrLibraryFileOutside
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if destInfo, err := os.Lstat(dst); err == nil {
		sourceInfo, sourceErr := os.Stat(dir)
		if sourceErr != nil {
			return "", sourceErr
		}
		if !destInfo.IsDir() || !os.SameFile(sourceInfo, destInfo) {
			return "", ErrBookChanged
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	// Renaming the folder preserves any unindexed files inside it. The
	// new format name must not overwrite one of those when a book moves.
	for _, file := range details.Files {
		target := filepath.Join(dir, fileName+"."+strings.ToLower(file.Format))
		if equalRecoveryPath(target, file.Path) {
			continue
		}
		if targetInfo, err := os.Lstat(target); err == nil {
			sourceInfo, sourceErr := os.Stat(file.Path)
			if sourceErr != nil {
				return "", sourceErr
			}
			if !targetInfo.Mode().IsRegular() || !os.SameFile(sourceInfo, targetInfo) {
				return "", ErrBookChanged
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	return path, nil
}

// CheckRecoveryMetadataResult checks both the database path and the files
// after an edit. A failed OPF refresh is visible in the recovery result.
func (l *Library) CheckRecoveryMetadataResult(b *Book, expectedPath string) error {
	if b == nil || expectedPath != "" && b.Path != expectedPath {
		return ErrBookChanged
	}
	dir, details, err := l.checkRecoveryBookFiles(b)
	if err != nil {
		return err
	}
	return l.checkRecoveryOPF(b, dir, details)
}

func (l *Library) checkRecoveryOPF(b *Book, dir string, details *Details) error {
	opf, err := os.ReadFile(filepath.Join(dir, "metadata.opf"))
	if err != nil {
		return fmt.Errorf("check metadata.opf: %w", err)
	}
	if !bytes.Equal(opf, l.OPF(b, details)) {
		return fmt.Errorf("metadata.opf does not match saved metadata: %w", ErrBookChanged)
	}
	return nil
}

// RecoveryCoverState identifies the exact on-disk cover. An empty SHA means
// both the file and the database's cover flag are absent.
type RecoveryCoverState struct {
	SHA  string
	Size int64
	Path string
}

func (l *Library) RecoveryCover(b *Book) (RecoveryCoverState, error) {
	dir, err := l.recoveryBookDirectory(b)
	if err != nil {
		return RecoveryCoverState{}, err
	}
	current, err := recoveryCoverAt(dir)
	if err == nil && b.HasCover != (current.SHA != "") {
		err = ErrBookChanged
	}
	return current, err
}

// RecoveryCoverFile reads only the cover file. The separate DB flag allows
// a known interrupted swap to be reconciled against a stored snapshot.
func (l *Library) RecoveryCoverFile(b *Book) (RecoveryCoverState, error) {
	dir, err := l.recoveryBookDirectory(b)
	if err != nil {
		return RecoveryCoverState{}, err
	}
	return recoveryCoverAt(dir)
}

func recoveryCoverAt(dir string) (RecoveryCoverState, error) {
	path := filepath.Join(dir, "cover.jpg")
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return RecoveryCoverState{}, nil
	case err != nil:
		return RecoveryCoverState{}, err
	case !info.Mode().IsRegular():
		return RecoveryCoverState{}, ErrBookChanged
	}
	digest, size, err := FileFingerprint(path)
	if err != nil {
		return RecoveryCoverState{}, err
	}
	return RecoveryCoverState{SHA: digest, Size: size, Path: path}, nil
}

// PrepareRecoveryCover returns the exact bytes that a batch will store.
func PrepareRecoveryCover(img []byte) ([]byte, error) {
	if bytes.HasPrefix(img, []byte{0xff, 0xd8, 0xff}) {
		_, _, err := image.DecodeConfig(bytes.NewReader(img))
		if err != nil {
			return nil, fmt.Errorf("decode JPEG cover: %w", err)
		}
		return img, nil
	}
	decoded, _, err := image.Decode(bytes.NewReader(img))
	if err != nil {
		return nil, fmt.Errorf("decode cover: %w", err)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, decoded, &jpeg.Options{Quality: 90}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func tmpRecoveryCover(root *os.Root, directory string, data []byte) (string, error) {
	path := filepath.Join(directory, ".calibreno-cover-"+newUUID())
	f, err := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	_, writeErr := f.Write(data)
	var syncErr error
	if writeErr == nil {
		syncErr = f.Sync()
	}
	if err := errors.Join(writeErr, syncErr, f.Close()); err != nil {
		_ = root.Remove(path)
		return "", err
	}
	return path, nil
}

// UpdateRecoveryCover changes only the saved cover after checking the book
// and its current cover. A nil image restores an originally absent cover.
// The new bytes are already prepared so the file can be verified by digest.
func (l *Library) UpdateRecoveryCover(b *Book, expected RecoveryCoverState, data []byte) error {
	return l.updateRecoveryCover(b, expected, data, false)
}

// RestoreRecoveryCover accepts a split cover flag and file only after the
// caller has matched the file against a durable snapshot.
func (l *Library) RestoreRecoveryCover(b *Book, expected RecoveryCoverState, data []byte) error {
	return l.updateRecoveryCover(b, expected, data, true)
}

func (l *Library) updateRecoveryCover(b *Book, expected RecoveryCoverState, data []byte, reconcile bool) error {
	dir, err := l.recoveryBookDirectory(b)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	relative := filepath.FromSlash(b.Path)
	target := filepath.Join(relative, "cover.jpg")
	if err := checkRecoveryOPFTarget(root, relative); err != nil {
		return err
	}
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := checkBookVersion(tx, b); err != nil {
		return err
	}
	var hasCover bool
	if err := tx.QueryRow("SELECT has_cover FROM books WHERE id = ?", b.ID).Scan(&hasCover); err != nil {
		return err
	}
	current, err := recoveryCoverAt(dir)
	if err != nil {
		return err
	}
	if hasCover != b.HasCover || !reconcile && hasCover != (current.SHA != "") ||
		current.SHA != expected.SHA || current.Size != expected.Size {
		return ErrBookChanged
	}
	var staged, saved string
	if data != nil {
		staged, err = tmpRecoveryCover(root, relative, data)
		if err != nil {
			return err
		}
		defer root.Remove(staged)
	}
	if current.SHA != "" {
		old, err := root.ReadFile(target)
		if err != nil {
			return err
		}
		check := sha256.Sum256(old)
		if hex.EncodeToString(check[:]) != current.SHA || int64(len(old)) != current.Size {
			return ErrBookChanged
		}
		saved, err = tmpRecoveryCover(root, relative, old)
		if err != nil {
			return err
		}
		defer func() {
			if saved != "" {
				_ = root.Remove(saved)
			}
		}()
	}
	if _, err := tx.Exec("UPDATE books SET has_cover = ?, last_modified = ? WHERE id = ?", data != nil, formatTime(time.Now()), b.ID); err != nil {
		return err
	}
	if _, err := tx.Exec("INSERT OR IGNORE INTO metadata_dirtied(book) VALUES(?)", b.ID); err != nil {
		return err
	}
	switch {
	case staged != "":
		err = root.Rename(staged, target)
	case saved != "":
		err = root.Remove(target)
	}
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		if saved != "" {
			restoreErr := root.Rename(saved, target)
			// Keep the rollback copy if rename failed.
			saved = ""
			return errors.Join(err, restoreErr)
		}
		if staged != "" {
			return errors.Join(err, root.Remove(target))
		}
		return err
	}
	_ = l.writeRecoveryCoverOPF(root, b.ID)
	return nil
}

func checkRecoveryOPFTarget(root *os.Root, dir string) error {
	info, err := root.Lstat(filepath.Join(dir, "metadata.opf"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return ErrLibraryFileOutside
	}
	return nil
}

func (l *Library) writeRecoveryCoverOPF(root *os.Root, id int64) error {
	book, err := l.Book(id)
	if err != nil {
		return err
	}
	if _, err := l.recoveryBookDirectory(book); err != nil {
		return err
	}
	details, err := l.Details(book)
	if err != nil {
		return err
	}
	dir := filepath.FromSlash(book.Path)
	if err := checkRecoveryOPFTarget(root, dir); err != nil {
		return err
	}
	tmp, err := tmpRecoveryCover(root, dir, l.OPF(book, details))
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	return root.Rename(tmp, filepath.Join(dir, "metadata.opf"))
}

// CheckRecoveryCoverResult verifies the restored OPF without requiring
// unrelated formats to be present.
func (l *Library) CheckRecoveryCoverResult(b *Book) error {
	dir, err := l.recoveryBookDirectory(b)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := checkRecoveryOPFTarget(root, filepath.FromSlash(b.Path)); err != nil {
		return err
	}
	details, err := l.Details(b)
	if err != nil {
		return err
	}
	return l.checkRecoveryOPF(b, dir, details)
}
