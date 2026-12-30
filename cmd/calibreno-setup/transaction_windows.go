// Calibreno's Windows installer and uninstaller run this helper from NSIS's
// private temporary directory. Only these package entries may change. The
// settings folder, library and arbitrary adjacent files are never traversed.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
)

const (
	exe         = "Calibreno.exe"
	runtimeDir  = "book-conversion"
	uninstall   = "Uninstall.exe"
	transaction = ".calibreno-setup"
	owner       = "org.randynamic.dalibre/setup-v1"
)

var managed = []string{exe, ".mygo-files", "icon.png", runtimeDir, uninstall}
var errForeign = errors.New("not a managed Calibreno installation")

// During replacement the old executable goes away first and the new one
// becomes visible last. The journal is committed before the first rename.
type journal struct {
	Before []string
	After  []string
}

// inspect emits a subset of managed in canonical order. An empty list means
// first installation or removal. Reject incomplete or ambiguous journals
// before renaming anything in an existing installation.
func validJournal(data []byte) (journal, bool) {
	var work journal
	if json.Unmarshal(data, &work) != nil || len(work.Before)+len(work.After) == 0 {
		return journal{}, false
	}
	for _, entries := range [][]string{work.Before, work.After} {
		if len(entries) == 0 {
			continue
		}
		if !slices.Contains(entries, exe) || !slices.Contains(entries, ".mygo-files") || !slices.Contains(entries, uninstall) {
			return journal{}, false
		}
		last := -1
		for _, name := range entries {
			i := slices.Index(managed, name)
			if i <= last {
				return journal{}, false
			}
			last = i
		}
	}
	return work, true
}

func exists(root *os.Root, name string) (bool, error) {
	_, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func start(root *os.Root) error {
	if err := root.Mkdir(transaction, 0700); err != nil {
		return err
	}
	if err := root.WriteFile(transaction+"/owner", []byte(owner), 0600); err != nil {
		return err
	}
	for _, d := range []string{"new", "old"} {
		if err := root.Mkdir(transaction+"/"+d, 0700); err != nil {
			return err
		}
	}
	return nil
}

// Only the fixed staging directories are disposable. Refuse to treat an
// arbitrary pre-existing folder as our scratch space.
func cleanup(root *os.Root) error {
	for _, name := range []string{"old", "new", "pending", "committed"} {
		if err := root.RemoveAll(transaction + "/" + name); err != nil {
			return err
		}
	}
	if err := root.Remove(transaction + "/owner"); err != nil {
		return err
	}
	return root.Remove(transaction)
}

func recoverInstall(root *os.Root) error {
	ok, err := exists(root, transaction)
	if err != nil || !ok {
		return err
	}
	if !plainEntry(root, transaction, true) {
		return errForeign
	}
	marker, err := root.ReadFile(transaction + "/owner")
	// A crash just after mkdir or between the last two cleanup operations
	// leaves an empty directory. Remove can never delete a non-empty one.
	if errors.Is(err, fs.ErrNotExist) && root.Remove(transaction) == nil {
		return nil
	}
	if err != nil || string(marker) != owner {
		return errForeign
	}
	for _, name := range []string{transaction + "/old", transaction + "/new"} {
		if present, err := exists(root, name); err != nil || (present && !plainEntry(root, name, true)) {
			return errForeign
		}
	}
	data, err := root.ReadFile(transaction + "/journal")
	if errors.Is(err, fs.ErrNotExist) {
		// A missing journal alone is not proof of a successful commit. Preserve
		// the previous program if its backup is the only surviving copy.
		previous, readErr := fs.ReadDir(root.FS(), transaction+"/old")
		if readErr != nil && !errors.Is(readErr, fs.ErrNotExist) {
			return readErr
		}
		if len(previous) > 0 {
			committed, err := root.ReadFile(transaction + "/committed")
			work, valid := validJournal(committed)
			if err != nil || !valid {
				return errForeign
			}
			for _, entry := range previous {
				if !slices.Contains(work.Before, entry.Name()) {
					return errForeign
				}
			}
		}
		return cleanup(root)
	}
	if err != nil {
		return err
	}
	work, valid := validJournal(data)
	if !valid {
		return errForeign
	}
	// Never trust paths from a journal. A file in old/ still needs restoring.
	// If a new entry was already installed, move it back to new/ first. This
	// is idempotent if recovery itself was interrupted.
	for _, name := range managed {
		next := transaction + "/new/" + name
		old := transaction + "/old/" + name
		hasOld, err := exists(root, old)
		if err != nil {
			return err
		}
		hasNext, err := exists(root, next)
		if err != nil {
			return err
		}
		if !hasNext && slices.Contains(work.After, name) && (hasOld || !slices.Contains(work.Before, name)) {
			if err := root.Rename(name, next); err != nil {
				return err
			}
		}
	}
	for i := len(managed) - 1; i >= 0; i-- {
		name := managed[i]
		old := transaction + "/old/" + name
		if ok, err := exists(root, old); err != nil {
			return err
		} else if ok {
			if ok, err := exists(root, name); err != nil || ok {
				return fmt.Errorf("restore blocked for %s", name)
			}
			if err := root.Rename(old, name); err != nil {
				return err
			}
		}
	}
	if err := root.Remove(transaction + "/journal"); err != nil {
		return err
	}
	return cleanup(root)
}

func replace(root *os.Root, work journal) error {
	data, err := json.Marshal(work)
	if err != nil {
		return err
	}
	pending := transaction + "/pending"
	f, err := root.OpenFile(pending, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := root.Rename(pending, transaction+"/journal"); err != nil {
		return err
	}
	for _, name := range work.Before {
		if err := root.Rename(name, transaction+"/old/"+name); err != nil {
			return err
		}
	}
	for i := len(work.After) - 1; i >= 0; i-- {
		name := work.After[i]
		if ok, err := exists(root, name); err != nil || ok {
			return fmt.Errorf("destination occupied: %s", name)
		}
		if err := root.Rename(transaction+"/new/"+name, name); err != nil {
			return err
		}
	}
	return root.Rename(transaction+"/journal", transaction+"/committed")
}
