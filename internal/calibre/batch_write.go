package calibre

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrBookChanged means a reviewed book or file needs a fresh comparison.
var ErrBookChanged = errors.New("the book or its format changed")

// ErrBatchFormatRollback signals that the displaced file remains in the backup.
var ErrBatchFormatRollback = errors.New("could not roll back the format replacement")

func readBookVersion(tx *sql.Tx, id int64, version *Book) error {
	var modified string
	err := tx.QueryRow("SELECT uuid, CAST(last_modified AS TEXT), path FROM books WHERE id = ?", id).Scan(&version.UUID, &modified, &version.Path)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrBookChanged
	}
	if err != nil {
		return err
	}
	version.ID, version.LastModified = id, parseTime(modified)
	return nil
}

func checkBookVersion(tx *sql.Tx, book *Book) error {
	var current Book
	if err := readBookVersion(tx, book.ID, &current); err != nil {
		return err
	}
	if book.UUID != current.UUID || book.Path != current.Path || !book.LastModified.Equal(current.LastModified) {
		return ErrBookChanged
	}
	return nil
}

// FileFingerprint returns the SHA-256 and the number of bytes read.
func FileFingerprint(path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hash.Sum(nil)), size, nil
}

func copyToTemp(source, dir string) (path string, size int64, err error) {
	temp, err := os.CreateTemp(dir, ".calibreno-*")
	if err != nil {
		return "", 0, err
	}
	path = temp.Name()
	if err := temp.Close(); err != nil {
		_ = os.Remove(path)
		return "", 0, err
	}
	size, err = copyFile(source, path)
	if err != nil {
		_ = os.Remove(path)
		return "", 0, err
	}
	return path, size, nil
}

func (l *Library) checkImportDir(rel string) error {
	if rel == "." || !filepath.IsLocal(rel) || filepath.Clean(rel) != rel {
		return ErrBookChanged
	}
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	if checkTrashPath(root, rel) != nil {
		return ErrBookChanged
	}
	return nil
}

func (l *Library) batchFormatPath(book *Book, name, extension string) (string, error) {
	dir := l.Dir(book)
	root, err := filepath.Abs(l.Root)
	if err != nil {
		return "", err
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, absolute)
	if err != nil || l.checkImportDir(rel) != nil || filepath.Base(name) != name {
		return "", ErrBookChanged
	}
	return filepath.Join(absolute, name+extension), nil
}

// RecoverBatchFormat registers a file moved into place before an interrupted
// transaction. The exact content must match the persisted write intent.
func (l *Library) RecoverBatchFormat(book *Book, format, digest string, size int64) (bool, error) {
	tx, err := l.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if err := checkBookVersion(tx, book); err != nil {
		return false, err
	}
	name := BookFileName(book.Title, firstOr(book.Authors, "Unknown"), l.keepNames.Load())
	dst, err := l.batchFormatPath(book, name, "."+strings.ToLower(format))
	if err != nil {
		return false, err
	}
	hash, bytes, err := FileFingerprint(dst)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if hash != digest || bytes != size {
		return false, ErrBookChanged
	}
	if _, err := tx.Exec("INSERT INTO data(book, format, uncompressed_size, name) VALUES(?, ?, ?, ?)", book.ID, format, size, name); err != nil {
		return false, err
	}
	if _, err := tx.Exec("UPDATE books SET last_modified = ? WHERE id = ?", formatTime(time.Now()), book.ID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// PutBatchFormat adds an absent format, or replaces the reviewed version.
// For replacement, backup stays available until the batch confirms completion.
func (l *Library) PutBatchFormat(book *Book, source, before, backup string) error {
	return l.putBatchFormat(book, source, before, backup, "", 0)
}

// PutVerifiedBatchFormat replaces a reviewed file with a verified revision.
// It checks the bytes copied into the library, not just the source path.
func (l *Library) PutVerifiedBatchFormat(book *Book, source, before, backup, digest string, size int64) error {
	if before == "" || digest == "" {
		return ErrBookChanged
	}
	return l.putBatchFormat(book, source, before, backup, digest, size)
}

func (l *Library) putBatchFormat(book *Book, source, before, backup, expected string, expectedSize int64) error {
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := checkBookVersion(tx, book); err != nil {
		return err
	}
	ext := strings.ToLower(filepath.Ext(source))
	format := strings.ToUpper(strings.TrimPrefix(ext, "."))
	var name string
	err = tx.QueryRow("SELECT name FROM data WHERE book = ? AND format = ?", book.ID, format).Scan(&name)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if exists != (before != "") {
		return ErrBookChanged
	}
	if !exists {
		name = BookFileName(book.Title, firstOr(book.Authors, "Unknown"), l.keepNames.Load())
	}
	dst, err := l.batchFormatPath(book, name, ext)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if exists {
		if expected != "" {
			if _, err := l.ResolveLibraryFile(dst); err != nil {
				return err
			}
		}
		digest, _, err := FileFingerprint(dst)
		if err != nil {
			return err
		}
		if digest != before || backup == "" {
			return ErrBookChanged
		}
		saved, _, err := FileFingerprint(backup)
		switch {
		case errors.Is(err, os.ErrNotExist):
			tmp, _, err := copyToTemp(dst, filepath.Dir(backup))
			if err != nil {
				return err
			}
			if expected != "" {
				digest, _, err := FileFingerprint(tmp)
				if err != nil || digest != before {
					_ = os.Remove(tmp)
					if err != nil {
						return err
					}
					return ErrBookChanged
				}
			}
			if err := os.Rename(tmp, backup); err != nil {
				_ = os.Remove(tmp)
				return err
			}
		case err != nil:
			return err
		case saved != before:
			return ErrBookChanged
		}
	} else if _, err := os.Lstat(dst); err == nil {
		return ErrBookChanged
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp, size, err := copyToTemp(source, filepath.Dir(dst))
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if expected != "" {
		digest, n, err := FileFingerprint(tmp)
		if err != nil {
			return err
		}
		if digest != expected || n != expectedSize {
			return ErrBookChanged
		}
	}
	if _, err := tx.Exec("INSERT INTO data(book, format, uncompressed_size, name) VALUES(?, ?, ?, ?) ON CONFLICT(book, format) DO UPDATE SET uncompressed_size = excluded.uncompressed_size, name = excluded.name", book.ID, format, size, name); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE books SET last_modified = ? WHERE id = ?", formatTime(time.Now()), book.ID); err != nil {
		return err
	}
	if expected != "" {
		actual, _, err := FileFingerprint(dst)
		if err != nil {
			return err
		}
		if actual != before {
			return ErrBookChanged
		}
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		if !exists {
			return errors.Join(err, os.Remove(dst))
		}
		return errors.Join(err, restoreBatchFormatBackup(backup, dst))
	}
	return nil
}

func restoreBatchFormatBackup(backup, dst string) error {
	restore, _, err := copyToTemp(backup, filepath.Dir(dst))
	if err == nil {
		defer os.Remove(restore)
		err = os.Rename(restore, dst)
	}
	if err != nil {
		return fmt.Errorf("%w (saved copy: %s): %w", ErrBatchFormatRollback, backup, err)
	}
	return nil
}

// ConfirmBatchReplacement reconciles a file that reached its final location
// before the process could commit its file size to the library database.
func (l *Library) ConfirmBatchReplacement(book *Book, format, digest string, size int64) error {
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := checkBookVersion(tx, book); err != nil {
		return err
	}
	var name string
	var recorded int64
	if err := tx.QueryRow("SELECT name, uncompressed_size FROM data WHERE book = ? AND format = ?", book.ID, format).Scan(&name, &recorded); err != nil {
		return err
	}
	file, err := l.batchFormatPath(book, name, "."+strings.ToLower(format))
	if err != nil {
		return err
	}
	file, err = l.ResolveLibraryFile(file)
	if err != nil {
		return err
	}
	actual, n, err := FileFingerprint(file)
	if err != nil {
		return err
	}
	if actual != digest || n != size {
		return ErrBookChanged
	}
	if recorded == size {
		return nil
	}
	if _, err := tx.Exec("UPDATE data SET uncompressed_size = ? WHERE book = ? AND format = ?", size, book.ID, format); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE books SET last_modified = ? WHERE id = ?", formatTime(time.Now()), book.ID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	l.writeOPFBestEffort(book.ID)
	return nil
}
