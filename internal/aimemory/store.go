// Package aimemory stores user-confirmed AI memories and pending suggestions.
// Its local database is separate from the Calibre library and ebook files.
package aimemory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

type Kind string

const (
	Preference Kind = "preference"
	Rule       Kind = "rule"
	Decision   Kind = "decision"
)

type Source string

const (
	Manual Source = "manual"
	Agent  Source = "agent"
)

const (
	MaxTextRunes       = 1000
	defaultSearchLimit = 10
	maxSearchLimit     = 50
)

var (
	ErrInvalid   = errors.New("invalid AI memory")
	ErrNotFound  = errors.New("AI memory not found")
	ErrDuplicate = errors.New("this AI memory already exists")
)

type Entry struct {
	ID        string
	LibraryID string
	Kind      Kind
	Text      string
	Source    Source
	Confirmed bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

type Store struct {
	root   string
	mu     sync.Mutex
	db     *sql.DB
	closed bool
}

// NewStore opens its database on first use. An empty root keeps an isolated
// in-memory database until Close.
func NewStore(root string) *Store { return &Store{root: root} }

func (s *Store) database(ctx context.Context) (*sql.DB, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("AI memory store is closed")
	}
	if s.db != nil {
		return s.db, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dsn := ":memory:"
	if s.root != "" {
		path, err := filepath.Abs(filepath.Join(s.root, "ai-memory.db"))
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
		query := url.Values{"_pragma": {"busy_timeout(10000)"}, "_txlock": {"immediate"}}
		dsn = (&url.URL{Scheme: "file", Path: filepath.ToSlash(path), OmitHost: true, RawQuery: query.Encode()}).String()
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := initialize(ctx, db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initialize AI memories: %w", err)
	}
	s.db = db
	return db, nil
}

// Acquire the SQLite write lock before reading the schema. Different Store
// instances have separate mutexes and may open the same new profile together.
func initialize(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ai_memories (
		id TEXT PRIMARY KEY,
		library_id TEXT NOT NULL,
		kind TEXT NOT NULL CHECK (kind IN ('preference', 'rule', 'decision')),
		text TEXT NOT NULL,
		normalized_text TEXT NOT NULL,
		source TEXT NOT NULL CHECK (source IN ('manual', 'agent')),
		confirmed INTEGER NOT NULL CHECK (confirmed IN (0, 1)),
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL,
		UNIQUE (library_id, kind, normalized_text)
	)`)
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

const columns = "id, library_id, kind, text, source, confirmed, created_at, updated_at"

// List returns the library's suggestions first, followed by its confirmed
// memories. Each group is ordered from most recently updated.
func (s *Store) List(ctx context.Context, libraryID string) ([]Entry, error) {
	if err := validateLibrary(libraryID); err != nil {
		return nil, err
	}
	db, err := s.database(ctx)
	if err != nil {
		return nil, err
	}
	return readEntries(ctx, db, "SELECT "+columns+` FROM ai_memories WHERE library_id = ?
		ORDER BY confirmed, updated_at DESC, id`, libraryID)
}

// Search returns only confirmed entries from the requested library. All terms
// must occur in the text. An empty query lists the most recent matches.
func (s *Store) Search(ctx context.Context, libraryID string, query string, kind Kind, limit int) ([]Entry, error) {
	if err := validateLibrary(libraryID); err != nil {
		return nil, err
	}
	if kind != "" && !validKind(kind) {
		return nil, fmt.Errorf("%w: unknown memory kind", ErrInvalid)
	}
	if !utf8.ValidString(query) || strings.ContainsRune(query, 0) || utf8.RuneCountInString(query) > MaxTextRunes {
		return nil, fmt.Errorf("%w: search text must be valid UTF-8 and at most %d characters", ErrInvalid, MaxTextRunes)
	}
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	limit = min(limit, maxSearchLimit)
	var statement strings.Builder
	statement.WriteString("SELECT " + columns + " FROM ai_memories WHERE library_id = ? AND confirmed = 1")
	args := []any{libraryID}
	if kind != "" {
		statement.WriteString(" AND kind = ?")
		args = append(args, kind)
	}
	if terms := strings.Fields(normalize(query)); len(terms) != 0 {
		encoded, err := json.Marshal(terms)
		if err != nil {
			return nil, err
		}
		statement.WriteString(` AND NOT EXISTS (
			SELECT 1 FROM json_each(?) AS term WHERE instr(ai_memories.normalized_text, term.value) = 0
		)`)
		args = append(args, string(encoded))
	}
	statement.WriteString(" ORDER BY updated_at DESC, id LIMIT ?")
	args = append(args, limit)
	db, err := s.database(ctx)
	if err != nil {
		return nil, err
	}
	return readEntries(ctx, db, statement.String(), args...)
}

// Add confirms a manual entry and leaves an agent suggestion pending. Repeated
// submissions reuse the same entry. A manual save can confirm a suggestion.
func (s *Store) Add(ctx context.Context, libraryID string, kind Kind, text string, source Source) (Entry, error) {
	if err := validateLibrary(libraryID); err != nil {
		return Entry{}, err
	}
	text, err := validateText(kind, text)
	if err != nil {
		return Entry{}, err
	}
	if source != Manual && source != Agent {
		return Entry{}, fmt.Errorf("%w: unknown memory source", ErrInvalid)
	}
	db, err := s.database(ctx)
	if err != nil {
		return Entry{}, err
	}
	now := time.Now().UnixNano()
	row := db.QueryRowContext(ctx, `INSERT INTO ai_memories (`+columns+`, normalized_text)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (library_id, kind, normalized_text) DO UPDATE SET
			text = CASE WHEN excluded.confirmed > ai_memories.confirmed THEN excluded.text ELSE ai_memories.text END,
			confirmed = max(ai_memories.confirmed, excluded.confirmed),
			updated_at = CASE WHEN excluded.confirmed > ai_memories.confirmed THEN excluded.updated_at ELSE ai_memories.updated_at END
		RETURNING `+columns, uuid.NewString(), libraryID, kind, text, source, source == Manual, now, now, normalize(text))
	entry, err := scanEntry(row)
	if err != nil {
		return Entry{}, fmt.Errorf("save AI memory: %w", err)
	}
	return entry, nil
}

// Update edits one memory or suggestion. A true confirm value confirms it;
// a false value preserves the existing confirmation status.
func (s *Store) Update(ctx context.Context, libraryID, id string, kind Kind, text string, confirm bool) (Entry, error) {
	if err := validateLibrary(libraryID); err != nil {
		return Entry{}, err
	}
	text, err := validateText(kind, text)
	if err != nil {
		return Entry{}, err
	}
	db, err := s.database(ctx)
	if err != nil {
		return Entry{}, err
	}
	row := db.QueryRowContext(ctx, `UPDATE ai_memories SET
		kind = ?, text = ?, normalized_text = ?, confirmed = max(confirmed, ?), updated_at = ?
		WHERE library_id = ? AND id = ?
		RETURNING `+columns, kind, text, normalize(text), confirm, time.Now().UnixNano(), libraryID, id)
	entry, err := scanEntry(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Entry{}, ErrNotFound
	}
	var constraint *sqlite.Error
	if errors.As(err, &constraint) && constraint.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE {
		return Entry{}, ErrDuplicate
	}
	if err != nil {
		return Entry{}, fmt.Errorf("update AI memory: %w", err)
	}
	return entry, nil
}

// Delete removes a memory or suggestion only from its owning library.
func (s *Store) Delete(ctx context.Context, libraryID, id string) error {
	if err := validateLibrary(libraryID); err != nil {
		return err
	}
	db, err := s.database(ctx)
	if err != nil {
		return err
	}
	result, err := db.ExecContext(ctx, "DELETE FROM ai_memories WHERE library_id = ? AND id = ?", libraryID, id)
	if err != nil {
		return fmt.Errorf("delete AI memory: %w", err)
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if deleted == 0 {
		return ErrNotFound
	}
	return nil
}

func validateLibrary(id string) error {
	if strings.TrimSpace(id) == "" || !utf8.ValidString(id) || strings.ContainsRune(id, 0) {
		return fmt.Errorf("%w: a library ID is required", ErrInvalid)
	}
	return nil
}

func validKind(kind Kind) bool {
	return kind == Preference || kind == Rule || kind == Decision
}

func validateText(kind Kind, text string) (string, error) {
	if !validKind(kind) {
		return "", fmt.Errorf("%w: unknown memory kind", ErrInvalid)
	}
	text = strings.TrimSpace(text)
	if text == "" || !utf8.ValidString(text) || strings.ContainsRune(text, 0) || utf8.RuneCountInString(text) > MaxTextRunes {
		return "", fmt.Errorf("%w: memory text must contain 1–%d valid characters", ErrInvalid, MaxTextRunes)
	}
	return text, nil
}

func normalize(text string) string {
	return strings.Join(strings.Fields(cases.Fold().String(norm.NFKC.String(text))), " ")
}

func readEntries(ctx context.Context, db *sql.DB, statement string, args ...any) ([]Entry, error) {
	rows, err := db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, fmt.Errorf("read AI memories: %w", err)
	}
	defer rows.Close()
	entries := []Entry{}
	for rows.Next() {
		entry, err := scanEntry(rows)
		if err != nil {
			return nil, fmt.Errorf("read AI memory: %w", err)
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

func scanEntry(row interface{ Scan(...any) error }) (Entry, error) {
	var entry Entry
	var created, updated int64
	err := row.Scan(&entry.ID, &entry.LibraryID, &entry.Kind, &entry.Text, &entry.Source, &entry.Confirmed, &created, &updated)
	if err != nil {
		return Entry{}, err
	}
	entry.CreatedAt = time.Unix(0, created).UTC()
	entry.UpdatedAt = time.Unix(0, updated).UTC()
	return entry, nil
}
