// Package readingstate remembers local reading positions independently of the
// Calibre library and its ebook files.
package readingstate

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	_ "modernc.org/sqlite"
)

// Key identifies one revision of an ebook format in a library. Fingerprint
// should be computed from the bytes the reader opens.
type Key struct {
	Library     string
	BookID      int64
	Format      string
	Fingerprint string
}

// Position is an engine locator and a whole-book fraction for use when the
// locator cannot be restored. The fraction ranges from zero to one.
type Position struct {
	Locator  string  `json:"locator"`
	Fraction float64 `json:"fraction"`
}

// Store serializes operations on a local reading database. A Store should be
// shared between all reader windows in the app.
type Store struct {
	root   string
	mu     sync.Mutex
	db     *sql.DB
	closed bool
}

// NewStore opens its database on first use. An empty root keeps positions in
// memory until the store is closed.
func NewStore(root string) *Store { return &Store{root: root} }

func (s *Store) database() (*sql.DB, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("reading positions are closed")
	}
	if s.db != nil {
		return s.db, nil
	}

	dsn := ":memory:"
	if s.root != "" {
		path, err := filepath.Abs(filepath.Join(s.root, "reading-positions.db"))
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, err
		}
		if err := file.Close(); err != nil {
			return nil, err
		}
		// All explicit transactions in this store write, including sync
		// checkpoints. Acquire the writer slot before reading the schema.
		query := url.Values{"_pragma": {"busy_timeout(10000)"}, "_txlock": {"immediate"}}
		dsn = (&url.URL{Scheme: "file", Path: filepath.ToSlash(path), OmitHost: true, RawQuery: query.Encode()}).String()
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := initializeReadingStore(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initialize reading positions: %w", err)
	}
	s.db = db
	return db, nil
}

// Install the reader tables and index in one commit. Two windows opening
// the same new file must never observe a partially installed schema.
func initializeReadingStore(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`CREATE TABLE IF NOT EXISTS reading_positions (
		library TEXT NOT NULL,
		book_id INTEGER NOT NULL,
		format TEXT NOT NULL,
		fingerprint TEXT NOT NULL,
		locator TEXT NOT NULL,
		fraction REAL NOT NULL,
		PRIMARY KEY (library, book_id, format, fingerprint)
	);` + assistantSchema + bookmarkSchema + linksSchema + recentSchema)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Close releases the database and is safe to call more than once.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

func (k Key) normalized() (Key, error) {
	k.Format = strings.ToUpper(strings.TrimSpace(k.Format))
	if strings.TrimSpace(k.Library) == "" || k.BookID <= 0 || k.Format == "" || k.Fingerprint == "" {
		return Key{}, errors.New("incomplete ebook identity")
	}
	return k, nil
}

// Load returns the saved position if the exact ebook revision has been read.
func (s *Store) Load(key Key) (Position, bool, error) {
	key, err := key.normalized()
	if err != nil {
		return Position{}, false, err
	}
	db, err := s.database()
	if err != nil {
		return Position{}, false, err
	}
	var position Position
	err = db.QueryRow(`SELECT locator, fraction FROM reading_positions
		WHERE library = ? AND book_id = ? AND format = ? AND fingerprint = ?`,
		key.Library, key.BookID, key.Format, key.Fingerprint).Scan(&position.Locator, &position.Fraction)
	if errors.Is(err, sql.ErrNoRows) {
		return Position{}, false, nil
	}
	if err != nil {
		return Position{}, false, fmt.Errorf("load reading position: %w", err)
	}
	return position, true, nil
}

const putPosition = `INSERT INTO reading_positions (library, book_id, format, fingerprint, locator, fraction)
	VALUES (?, ?, ?, ?, ?, ?)
	ON CONFLICT (library, book_id, format, fingerprint) DO UPDATE SET
		locator = excluded.locator, fraction = excluded.fraction`

// Save atomically replaces the position for one ebook revision. Saving a
// different revision or format leaves this position intact.
func (s *Store) Save(key Key, position Position) error {
	key, err := key.normalized()
	if err != nil {
		return err
	}
	if math.IsNaN(position.Fraction) || position.Fraction < 0 || position.Fraction > 1 {
		return errors.New("reading fraction is outside zero to one")
	}
	db, err := s.database()
	if err != nil {
		return err
	}
	_, err = db.Exec(putPosition,
		key.Library, key.BookID, key.Format, key.Fingerprint, position.Locator, position.Fraction)
	if err != nil {
		return fmt.Errorf("save reading position: %w", err)
	}
	return nil
}
