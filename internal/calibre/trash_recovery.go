package calibre

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
)

type restoreIntent struct {
	ID  int64
	Dir string
}

func (m *trashManifest) intent() string { return filepath.Join(m.folder(), "restoring.json") }

func (m *trashManifest) beginRestore(root *os.Root, id int64, dir string) error {
	raw, err := json.Marshal(restoreIntent{id, dir})
	if err != nil {
		return err
	}
	f, err := root.OpenFile(m.intent(), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = root.Remove(m.intent())
	}
	return err
}

func (m *trashManifest) finishRestore(root *os.Root) error {
	if err := root.Remove(m.intent()); err != nil {
		return err
	}
	if err := root.Remove(filepath.Join(m.folder(), "item.json")); err != nil {
		return err
	}
	return root.Remove(m.folder())
}

// SQLite rolls back a transaction interrupted by a crash, but not its file
// moves. Locate the payload only at the recorded destination and only when
// the library identity, original path and all content hashes still agree.
func (m *trashManifest) recoverRestore(tx *sql.Tx, root *os.Root) error {
	if _, err := root.Lstat(m.payload()); err == nil {
		return root.Remove(m.intent())
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	raw, err := root.ReadFile(m.intent())
	if err != nil {
		return err
	}
	var target restoreIntent
	if json.Unmarshal(raw, &target) != nil || target.ID <= 0 || !validTrashDir(target.Dir) {
		return ErrTrashInvalid
	}
	var id int64
	var dir string
	err = tx.QueryRow("SELECT id,path FROM books WHERE uuid=?", m.UUID).Scan(&id, &dir)
	committed := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if committed && (id != target.ID || dir != target.Dir) {
		return ErrTrashConflict
	}
	if m.Format != "" {
		if !committed {
			return ErrTrashMissingBook
		}
		var name string
		err = tx.QueryRow("SELECT name FROM data WHERE book=? AND format=?", id, m.Format).Scan(&name)
		committed = err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if committed && name != m.Formats[0].Name {
			return ErrTrashConflict
		}
	} else {
		expected := m.Dir
		if m.ID != target.ID {
			expected = strings.TrimSuffix(m.Dir, fmt.Sprintf(" (%d)", m.ID)) + fmt.Sprintf(" (%d)", target.ID)
		}
		if target.Dir != expected {
			return ErrTrashInvalid
		}
		if !committed {
			var used bool
			if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM books WHERE path=? COLLATE NOCASE)", target.Dir).Scan(&used); err != nil {
				return err
			}
			if used {
				return ErrTrashConflict
			}
		}
	}
	dst := m.source(target.Dir)
	hashes, size, err := trashHashes(root, dst)
	if err != nil {
		return err
	}
	if size != m.Bytes || !maps.Equal(hashes, m.Hashes) {
		return ErrTrashConflict
	}
	if committed {
		return m.finishRestore(root)
	}
	if err := moveTrash(root, dst, m.payload()); err != nil {
		return err
	}
	return root.Remove(m.intent())
}
