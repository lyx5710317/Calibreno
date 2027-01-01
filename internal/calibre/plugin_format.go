package calibre

import (
	"database/sql"
	"errors"
	"os"
	"slices"
	"strings"
	"time"
)

// A blank before digest expects a new format. A blank source removes it.
type formatChange struct {
	format, source string
	before, after  string
}

// InstallPluginFormat saves a plugin's output and optional ORIGINAL_ copy
// together. The returned undo is valid only while the book and both files
// still match. The caller owns undoDir for the lifetime of the undo action.
func (l *Library) InstallPluginFormat(b *Book, format, source, undoDir string, keepOriginal bool) (func() error, error) {
	format = strings.ToUpper(format)
	if b == nil || b.UUID == "" || source == "" || format == "" || undoDir == "" {
		return nil, ErrBookChanged
	}
	var previous, digest string
	if slices.Contains(b.Formats, format) {
		d, err := l.Details(b)
		if err != nil {
			return nil, err
		}
		for _, f := range d.Files {
			if f.Format != format {
				continue
			}
			path, err := l.ResolveLibraryFile(f.Path)
			if err != nil {
				return nil, err
			}
			previous, _, err = copyToTemp(path, undoDir)
			if err != nil {
				return nil, err
			}
			digest, _, err = FileFingerprint(previous)
			if err != nil {
				return nil, err
			}
			break
		}
		if previous == "" {
			return nil, ErrBookChanged
		}
	}
	changes := []formatChange{{format: format, source: source, before: digest}}
	original := "ORIGINAL_" + format
	if previous != "" && keepOriginal && !slices.Contains(b.Formats, original) {
		changes = append(changes, formatChange{format: original, source: previous, after: digest})
	}
	if err := l.applyFormatChanges(b, changes, nil); err != nil {
		return nil, err
	}
	id, uuid := b.ID, b.UUID
	revert := []formatChange{{format: format, source: previous, before: changes[0].after, after: digest}}
	if len(changes) == 2 {
		revert = append(revert, formatChange{format: original, before: digest})
	}
	return func() error {
		// A metadata edit may have moved the book without changing its bytes.
		current, err := l.Book(id)
		if err != nil {
			return err
		}
		if current.UUID != uuid {
			return ErrBookChanged
		}
		return l.applyFormatChanges(current, revert, nil)
	}, nil
}

// Stage before taking the writer lock. A multi-book operation also verifies
// its source records and their files in the same transaction as the target.
func (l *Library) applyFormatChanges(b *Book, changes []formatChange, verify func(*sql.Tx) error) (err error) {
	type stagedFormat struct {
		tmp, dest, backup string
		size              int64
		installed         bool
	}
	files := make([]stagedFormat, len(changes))
	for i, c := range changes {
		if c.source == "" {
			continue
		}
		f := &files[i]
		f.tmp, f.size, err = copyToTemp(c.source, l.Root)
		if err != nil {
			return err
		}
		defer os.Remove(f.tmp)
		digest, _, err := FileFingerprint(f.tmp)
		if err != nil {
			return err
		}
		if c.after != "" && digest != c.after {
			return ErrBookChanged
		}
		changes[i].after = digest
	}
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := checkBookVersion(tx, b); err != nil {
		return err
	}
	if verify != nil {
		if err := verify(tx); err != nil {
			return err
		}
	}
	// Check every target before moving any file.
	for i, c := range changes {
		f := &files[i]
		dst, name, tracked, err := l.bookFormatTarget(tx, b.ID, c.format, c.source != "")
		if err != nil {
			return err
		}
		f.dest = dst
		if tracked != (c.before != "") {
			return ErrBookChanged
		}
		if tracked {
			info, err := os.Lstat(dst)
			if err != nil || !info.Mode().IsRegular() {
				return ErrBookChanged
			}
			digest, _, err := FileFingerprint(dst)
			if err != nil || digest != c.before {
				return ErrBookChanged
			}
		} else if _, err := os.Lstat(dst); !errors.Is(err, os.ErrNotExist) {
			return ErrBookChanged
		}
		var result sql.Result
		if c.source == "" {
			result, err = tx.Exec("DELETE FROM data WHERE book=? AND format=?", b.ID, c.format)
		} else {
			result, err = tx.Exec(`INSERT INTO data(book,format,uncompressed_size,name) VALUES(?,?,?,?)
				ON CONFLICT(book,format) DO UPDATE SET uncompressed_size=excluded.uncompressed_size`, b.ID, c.format, f.size, name)
		}
		if err := checkFormatChange(result, err); err != nil {
			return err
		}
	}
	if _, err := tx.Exec("UPDATE books SET last_modified=? WHERE id=?", formatTime(time.Now()), b.ID); err != nil {
		return err
	}
	defer func() {
		for _, f := range files {
			if err != nil && f.backup != "" {
				err = errors.Join(err, restoreFormat(f.backup, f.dest))
			} else if err != nil && f.installed {
				err = errors.Join(err, os.Remove(f.dest))
			} else if f.backup != "" {
				_ = os.Remove(f.backup)
			}
		}
	}()
	for i, c := range changes {
		f := &files[i]
		if c.before != "" {
			f.backup, err = parkFormat(f.dest)
			if err != nil {
				return err
			}
			if f.backup == "" {
				return ErrBookChanged
			}
		}
		if f.tmp != "" {
			if err := moveStagedFormat(f.tmp, f.dest); err != nil {
				return err
			}
			f.installed = true
		}
	}
	return tx.Commit()
}
