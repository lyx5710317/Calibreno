// Package taskhistory stores operations outside the Calibre library.
package taskhistory

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

type State string

const (
	Queued      State = "queued"
	Sending     State = "sending"
	Written     State = "written"
	Transferred State = "transferred"
	Submitted   State = "submitted"
	Confirmed   State = "confirmed"
	Review      State = "review"
	Failed      State = "failed"
	Skipped     State = "skipped"
	Canceled    State = "canceled"
)

// Job identifies one operation. Retrying an item begins a new job linked by
// PreviousID so that the outcome of the first attempt stays in the history.
type Job struct {
	ID, Library, Kind, TargetID, Target, Origin, PreviousID string
	CreatedAt                                               time.Time
	Items                                                   []Item
}

type Item struct {
	BookID                                int64
	BookUUID, Title, SourceFormat, Format string
	Fingerprint, ProviderID               string
	Size                                  int64
	State                                 State
	Detail                                string
	UpdatedAt                             time.Time
	HasRetry                              bool
	Activity                              *Activity
}

// Result carries a new state and any newly known file or provider details.
// Detail is a stable, safe reason code to display through the UI's locale.
type Result struct {
	State                                         State
	SourceFormat, Format, Fingerprint, ProviderID string
	Size                                          int64
	Detail                                        string
	BookID                                        int64
	BookUUID                                      string
	Activity                                      *Activity
}

var (
	// ErrInFlight reports another attempt still queued or sending to this target.
	ErrInFlight = errors.New("a transfer for this book and target is already in progress")
	// ErrRetryUnavailable reports an attempt that already has a retry or cannot be retried.
	ErrRetryUnavailable = errors.New("this result is no longer eligible for retry")
	errState            = errors.New("invalid task state transition")
)

// Store uses a single database connection and serializes transitions. All
// transfer callers in an app instance should share the same store.
type Store struct {
	root   string
	mu     sync.Mutex
	db     *sql.DB
	closed bool
}

// New opens its database on first use. An empty root keeps records in memory.
func New(root string) *Store { return &Store{root: root} }

const schema = `
CREATE TABLE IF NOT EXISTS task_jobs (
	id TEXT PRIMARY KEY,
	library TEXT NOT NULL,
	kind TEXT NOT NULL,
	target_id TEXT NOT NULL,
	target TEXT NOT NULL,
	origin TEXT NOT NULL,
	previous_id TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS task_jobs_library ON task_jobs (library, created_at DESC);
CREATE INDEX IF NOT EXISTS task_jobs_target ON task_jobs (library, kind, target_id);
CREATE INDEX IF NOT EXISTS task_jobs_retry ON task_jobs (previous_id);
CREATE TABLE IF NOT EXISTS task_items (
	job_id TEXT NOT NULL REFERENCES task_jobs(id),
	position INTEGER NOT NULL,
	book_key TEXT NOT NULL,
	book_id INTEGER NOT NULL,
	book_uuid TEXT NOT NULL,
	title TEXT NOT NULL,
	source_format TEXT NOT NULL,
	format TEXT NOT NULL,
	fingerprint TEXT NOT NULL,
	provider_id TEXT NOT NULL,
	size INTEGER NOT NULL,
	state TEXT NOT NULL,
	detail TEXT NOT NULL,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY (job_id, position)
);
CREATE INDEX IF NOT EXISTS task_items_state ON task_items (state, job_id);
CREATE TABLE IF NOT EXISTS task_activities (
	job_id TEXT NOT NULL,
	position INTEGER NOT NULL,
	payload TEXT NOT NULL,
	PRIMARY KEY (job_id, position),
	FOREIGN KEY(job_id, position) REFERENCES task_items(job_id, position)
);
`

// database must be called with s.mu held.
func (s *Store) database() (*sql.DB, error) {
	if s.closed {
		return nil, errors.New("task history is closed")
	}
	if s.db != nil {
		return s.db, nil
	}
	dsn := ":memory:"
	if s.root != "" {
		path, err := filepath.Abs(filepath.Join(s.root, "task-history.db"))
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
		query := url.Values{"_pragma": {"busy_timeout(5000)", "foreign_keys(ON)"}}
		dsn = (&url.URL{Scheme: "file", Path: filepath.ToSlash(path), OmitHost: true, RawQuery: query.Encode()}).String()
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := initialize(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initialize task history: %w", err)
	}
	s.db = db
	return db, nil
}

func initialize(db *sql.DB) error {
	if _, err := db.Exec(schema); err != nil {
		return err
	}
	// An interrupted network write may already have reached the destination.
	// A queued item did not begin sending and can be recovered separately.
	_, err := db.Exec(`
		UPDATE task_items
		SET state = CASE state WHEN ? THEN ? ELSE ? END,
			detail = CASE state WHEN ? THEN 'interrupted' ELSE 'interrupted_before_send' END,
			updated_at = ?
		WHERE state IN (?, ?)
	`, Sending, Review, Canceled, Sending, time.Now().UnixNano(), Queued, Sending)
	return err
}

// Close releases the database. It is safe to call more than once.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

// Start persists all books before their transfer begins. If any book overlaps
// an active transfer to the same target, the whole insertion is skipped.
func (s *Store) Start(job Job) (string, error) {
	if job.Library == "" || job.Kind == "" || job.TargetID == "" || len(job.Items) == 0 {
		return "", errors.New("task history requires a library, target, and books")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.database()
	if err != nil {
		return "", err
	}
	tx, err := db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	active, err := activeBooks(tx, job)
	if err != nil {
		return "", err
	}
	keys := make([]string, len(job.Items))
	for i, item := range job.Items {
		key := bookKey(item)
		if isActivity(job.Kind) {
			if item.Activity == nil || item.Activity.Key == "" {
				return "", errors.New("task activity requires a source identity")
			}
			key = "activity:" + item.Activity.Key
		}
		if key == "" {
			return "", errors.New("task history item has no book identity")
		}
		if job.PreviousID != "" {
			if err := validateRetry(tx, job, key); err != nil {
				return "", err
			}
		}
		if active[key] {
			return "", ErrInFlight
		}
		active[key] = true
		keys[i] = key
	}
	now := time.Now()
	created := job.CreatedAt
	if created.IsZero() {
		created = now
	}
	id := rand.Text()
	_, err = tx.Exec(`
		INSERT INTO task_jobs (id, library, kind, target_id, target, origin, previous_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, id, job.Library, job.Kind, job.TargetID, job.Target, job.Origin, job.PreviousID, created.UnixNano())
	if err != nil {
		return "", err
	}
	statement, err := tx.Prepare(`
		INSERT INTO task_items (job_id, position, book_key, book_id, book_uuid, title, source_format,
			format, fingerprint, provider_id, size, state, detail, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?)
	`)
	if err != nil {
		return "", err
	}
	defer statement.Close()
	for i, item := range job.Items {
		if _, err := statement.Exec(id, i, keys[i], item.BookID, item.BookUUID, item.Title,
			item.SourceFormat, item.Format, item.Fingerprint, item.ProviderID, item.Size, Queued, now.UnixNano()); err != nil {
			return "", err
		}
		if isActivity(job.Kind) {
			if err := writeActivity(tx, id, i, item.Activity); err != nil {
				return "", err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return id, nil
}

// linkedRetry matches any newer attempt for the book in the outer job and item.
const linkedRetry = `EXISTS (
	SELECT 1 FROM task_jobs retry JOIN task_items attempt ON attempt.job_id = retry.id
	WHERE retry.previous_id = j.id AND attempt.book_key = i.book_key
)`

func validateRetry(tx *sql.Tx, job Job, key string) error {
	var hasRetry bool
	err := tx.QueryRow(`
		SELECT `+linkedRetry+` FROM task_jobs j JOIN task_items i ON i.job_id = j.id
		WHERE j.id = ? AND j.library = ? AND j.kind = ? AND j.target_id = ?
		AND i.book_key = ? AND i.state = ?
	`, job.PreviousID, job.Library, job.Kind, job.TargetID, key, Failed).Scan(&hasRetry)
	if errors.Is(err, sql.ErrNoRows) || hasRetry {
		return ErrRetryUnavailable
	}
	return err
}

func activeBooks(tx *sql.Tx, job Job) (map[string]bool, error) {
	rows, err := tx.Query(`
		SELECT i.book_key FROM task_items i
		JOIN task_jobs j ON j.id = i.job_id
		WHERE j.library = ? AND j.kind = ? AND j.target_id = ?
		AND (i.state IN (?, ?) OR (j.kind = 'opds' AND i.state = ?))
	`, job.Library, job.Kind, job.TargetID, Queued, Sending, Review)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	active := make(map[string]bool)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		active[key] = true
	}
	return active, rows.Err()
}

func bookKey(item Item) string {
	if item.BookUUID != "" {
		return "uuid:" + item.BookUUID
	}
	if item.BookID > 0 {
		return "id:" + strconv.FormatInt(item.BookID, 10)
	}
	return ""
}

// Update records the result for one book. Empty file fields preserve values
// already known for this attempt.
func (s *Store) Update(jobID string, index int, result Result) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.database()
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var state State
	var kind string
	err = tx.QueryRow(`
		SELECT i.state, j.kind FROM task_items i JOIN task_jobs j ON j.id = i.job_id
		WHERE i.job_id = ? AND i.position = ?
	`, jobID, index).Scan(&state, &kind)
	if err != nil {
		return err
	}
	// Only file activities can prove that an interrupted operation wrote nothing.
	if !canUpdate(state, result.State) && !(isActivity(kind) && state == Review && result.State == Failed) {
		return fmt.Errorf("%w: %s to %s", errState, state, result.State)
	}
	_, err = tx.Exec(`
		UPDATE task_items SET state = ?, detail = ?, updated_at = ?,
			source_format = COALESCE(NULLIF(?, ''), source_format),
			format = COALESCE(NULLIF(?, ''), format),
			fingerprint = COALESCE(NULLIF(?, ''), fingerprint),
			provider_id = COALESCE(NULLIF(?, ''), provider_id),
			size = COALESCE(NULLIF(?, 0), size),
			book_id = COALESCE(NULLIF(?, 0), book_id),
			book_uuid = COALESCE(NULLIF(?, ''), book_uuid)
		WHERE job_id = ? AND position = ?
	`, result.State, result.Detail, time.Now().UnixNano(), result.SourceFormat,
		result.Format, result.Fingerprint, result.ProviderID, result.Size, result.BookID, result.BookUUID, jobID, index)
	if err != nil {
		return err
	}
	if isActivity(kind) {
		if err := writeActivity(tx, jobID, index, result.Activity); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func canUpdate(from, to State) bool {
	if from == to {
		return true
	}
	switch from {
	case Queued, Sending:
		switch to {
		case Sending, Written, Transferred, Submitted, Confirmed, Review, Failed, Skipped, Canceled:
			return true
		}
	case Written, Transferred, Submitted, Review:
		return to == Confirmed
	}
	return false
}

// ConfirmProvider completes the pending task linked to an exact provider
// record. Older provider records can exist without a matching task.
func (s *Store) ConfirmProvider(kind, providerID string) (bool, error) {
	if kind == "" || providerID == "" {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.database()
	if err != nil {
		return false, err
	}
	result, err := db.Exec(`
		UPDATE task_items SET state = ?, detail = '', updated_at = ?
		WHERE provider_id = ? AND state = ?
		AND job_id IN (SELECT id FROM task_jobs WHERE kind = ?)
	`, Confirmed, time.Now().UnixNano(), providerID, Review, kind)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

const recentJobs = 250

// List returns recent jobs and all jobs with outstanding transfers or
// results that need confirmation, newest first. Older history stays on disk.
func (s *Store) List(library string) ([]Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.database()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`
		WITH recent AS (
			SELECT id FROM task_jobs WHERE library = ? ORDER BY created_at DESC, rowid DESC LIMIT ?
		), visible AS (
			SELECT id FROM recent
			UNION
			SELECT j.id FROM task_jobs j JOIN task_items i ON i.job_id = j.id
			WHERE j.library = ? AND i.state IN (?, ?, ?)
		)
		SELECT j.id, j.library, j.kind, j.target_id, j.target, j.origin, j.previous_id, j.created_at,
			i.book_id, i.book_uuid, i.title, i.source_format, i.format, i.fingerprint, i.provider_id,
			i.size, i.state, i.detail, i.updated_at, `+linkedRetry+`, COALESCE(a.payload, '')
		FROM visible v JOIN task_jobs j ON j.id = v.id JOIN task_items i ON i.job_id = j.id
		LEFT JOIN task_activities a ON a.job_id = j.id AND a.position = i.position
		ORDER BY j.created_at DESC, j.rowid DESC, i.position
	`, library, recentJobs, library, Queued, Sending, Review)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []Job
	for rows.Next() {
		var job Job
		var item Item
		var created, updated int64
		var payload string
		if err := rows.Scan(&job.ID, &job.Library, &job.Kind, &job.TargetID, &job.Target, &job.Origin,
			&job.PreviousID, &created, &item.BookID, &item.BookUUID, &item.Title, &item.SourceFormat,
			&item.Format, &item.Fingerprint, &item.ProviderID, &item.Size, &item.State, &item.Detail, &updated, &item.HasRetry, &payload); err != nil {
			return nil, err
		}
		if len(jobs) == 0 || jobs[len(jobs)-1].ID != job.ID {
			job.CreatedAt = time.Unix(0, created)
			jobs = append(jobs, job)
		}
		if payload != "" {
			if err := json.Unmarshal([]byte(payload), &item.Activity); err != nil {
				return nil, err
			}
		}
		item.UpdatedAt = time.Unix(0, updated)
		last := &jobs[len(jobs)-1]
		last.Items = append(last.Items, item)
	}
	return jobs, rows.Err()
}
