package clippings

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

// Archive lives outside the Calibre database. Reading a preview never creates it.
type Archive struct{ Dir, Library string }

// A saved empty UUID means explicitly unlinked. Only a user edit may replace
// a saved choice, even when the related book is currently unavailable.
type Link struct {
	UUID   string
	Edited bool
}

func (a Archive) open(create bool) (*sql.DB, error) {
	if a.Dir == "" || a.Library == "" {
		return nil, ErrInvalid
	}
	name := filepath.Join(a.Dir, fmt.Sprintf("%x.db", sha256.Sum256([]byte(a.Library))))
	if create {
		if err := os.MkdirAll(a.Dir, 0700); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}
		if err = f.Close(); err != nil {
			return nil, err
		}
	} else {
		// On Windows, a regular file in place of the parent directory
		// also makes Stat(name) return "path not found".
		dir, err := os.Stat(a.Dir)
		if err != nil {
			return nil, err
		}
		if !dir.IsDir() {
			return nil, ErrInvalid
		}
		file, err := os.Stat(name)
		if err != nil {
			return nil, err
		}
		if !file.Mode().IsRegular() {
			return nil, ErrInvalid
		}
	}
	db, err := sql.Open("sqlite", name)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// Load optionally skips the archived text when matching a fresh device export.
func (a Archive) Load(includeEntries bool) (Preview, map[string]string, error) {
	db, err := a.open(false)
	if errors.Is(err, fs.ErrNotExist) {
		return Preview{}, nil, nil
	}
	if err != nil {
		return Preview{}, nil, err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return Preview{}, nil, err
	}
	defer tx.Rollback()
	rows, err := tx.Query("SELECT source,uuid FROM links")
	if err != nil {
		return Preview{}, nil, err
	}
	defer rows.Close()
	links := map[string]string{}
	for rows.Next() {
		var source, uuid string
		if err := rows.Scan(&source, &uuid); err != nil {
			return Preview{}, nil, err
		}
		links[source] = uuid
	}
	if err := rows.Err(); err != nil {
		return Preview{}, nil, err
	}
	if !includeEntries {
		return Preview{}, links, nil
	}
	// Archives created before editing support have no revisions table.
	var hasEdits bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='revisions')").Scan(&hasEdits); err != nil {
		return Preview{}, nil, err
	}
	query := "SELECT raw,fingerprint,'' FROM entries ORDER BY seq"
	if hasEdits {
		query = `SELECT raw,entries.fingerprint,COALESCE(revisions.body,'')
			FROM entries LEFT JOIN revisions USING(fingerprint) ORDER BY seq`
	}
	rows, err = tx.Query(query)
	if err != nil {
		return Preview{}, nil, err
	}
	defer rows.Close()
	p := newCollector()
	for rows.Next() {
		var raw, local string
		var hash []byte
		if err := rows.Scan(&raw, &hash, &local); err != nil {
			return Preview{}, nil, err
		}
		if len(hash) != sha256.Size || !validRaw(raw) || (local != "" && !validRaw(local)) {
			return Preview{}, nil, ErrInvalid
		}
		before := p.Count
		if p.add(raw, local) != [32]byte(hash) || p.Count == before {
			return Preview{}, nil, ErrInvalid
		}
	}
	if err := rows.Err(); err != nil {
		return Preview{}, nil, err
	}
	return p.Preview, links, nil
}

var ErrConflict = errors.New("clipping has changed since it was opened")

// Edit compares the displayed original and previous revision inside the
// transaction. Restoring the original removes just the local revision.
func (a Archive) Edit(c Clip, text string) error {
	if text != c.Text && !validRaw(text) {
		return ErrInvalid
	}
	db, err := a.open(false)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("CREATE TABLE IF NOT EXISTS revisions(fingerprint BLOB PRIMARY KEY,body TEXT NOT NULL)"); err != nil {
		return err
	}
	var raw, previous string
	err = tx.QueryRow(`SELECT raw, COALESCE(revisions.body,'') FROM entries LEFT JOIN revisions USING(fingerprint)
		WHERE entries.fingerprint=?`, c.Fingerprint[:]).Scan(&raw, &previous)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if raw != c.Raw || previous != c.Local {
		return ErrConflict
	}
	_, original := parse(raw)
	if original.Text != c.Text || original.Fingerprint != c.Fingerprint {
		return ErrInvalid
	}
	if text == original.Text {
		_, err = tx.Exec("DELETE FROM revisions WHERE fingerprint=?", c.Fingerprint[:])
	} else {
		_, err = tx.Exec(`INSERT INTO revisions(fingerprint,body) VALUES(?,?)
			ON CONFLICT(fingerprint) DO UPDATE SET body=excluded.body`, c.Fingerprint[:], text)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func validRaw(raw string) bool {
	return len(raw) <= MaxBytes && strings.TrimSpace(raw) != "" && utf8.ValidString(raw) && !strings.ContainsRune(raw, 0)
}

func saveLink(tx *sql.Tx, source string, link Link) error {
	if link.UUID == "" && !link.Edited {
		return nil
	}
	_, err := tx.Exec(`INSERT INTO links(source,uuid) VALUES(?,?)
		ON CONFLICT(source) DO UPDATE SET uuid=excluded.uuid WHERE ?`, source, link.UUID, link.Edited)
	return err
}

// SaveLinks only updates associations. It cannot reinsert text from a stale
// view if the archive has been removed since the dialog opened.
func (a Archive) SaveLinks(links map[string]Link) error {
	db, err := a.open(false)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for source, link := range links {
		if err := saveLink(tx, source, link); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Merge preserves the first original for each fingerprint. Entries and
// changes to book associations are committed together or not at all.
func (a Archive) Merge(p Preview, links map[string]Link) (int, error) {
	if p.Count == 0 {
		return 0, ErrInvalid
	}
	db, err := a.open(true)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`CREATE TABLE IF NOT EXISTS entries(seq INTEGER PRIMARY KEY, fingerprint BLOB NOT NULL UNIQUE, raw TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS links(source TEXT PRIMARY KEY,uuid TEXT NOT NULL);`); err != nil {
		return 0, err
	}
	stmt, err := tx.Prepare("INSERT INTO entries(fingerprint,raw) VALUES(?,?) ON CONFLICT(fingerprint) DO NOTHING")
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	added := 0
	for _, g := range p.Groups {
		for _, c := range g.Clips {
			if !validRaw(c.Raw) {
				return 0, ErrInvalid
			}
			source, parsed := parse(c.Raw)
			if !strings.Contains(c.Raw, "\n") {
				source = ""
			}
			if source != g.Source || parsed.Fingerprint != c.Fingerprint {
				return 0, ErrInvalid
			}
			result, err := stmt.Exec(c.Fingerprint[:], c.Raw)
			if err != nil {
				return 0, err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return 0, err
			}
			added += int(n)
		}
		if err := saveLink(tx, g.Source, links[g.Source]); err != nil {
			return 0, err
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return added, nil
}
