package readingstate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
)

const recentSchema = `CREATE TABLE IF NOT EXISTS reading_recent (
 library TEXT NOT NULL, book_id INTEGER NOT NULL, format TEXT NOT NULL,
 fingerprint TEXT NOT NULL, opened INTEGER NOT NULL, PRIMARY KEY(library,book_id)
);
CREATE INDEX IF NOT EXISTS reading_recent_time ON reading_recent(library,opened DESC);`

type RecentBook struct {
	Key
	Opened   int64
	Fraction float64
}

// Opening a second format moves the book, not both copies, to the top.
// Restore points and remote progress changes alone never count as opens.
func (s *Store) RecordOpen(ctx context.Context, key Key, now time.Time) error {
	k, err := key.normalized()
	if err != nil {
		return err
	}
	db, err := s.database()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO reading_recent(library,book_id,format,fingerprint,opened)
 VALUES(?,?,?,?,?) ON CONFLICT(library,book_id) DO UPDATE SET format=excluded.format,
 fingerprint=excluded.fingerprint,opened=excluded.opened WHERE excluded.opened>=reading_recent.opened`, k.Library, k.BookID, k.Format, k.Fingerprint, now.UnixNano())
	return err
}

func (s *Store) Recent(ctx context.Context, library string) ([]RecentBook, error) {
	// Loading the library sidebar must not create a database or keep a new
	// profile locked before its first read. RecordOpen will refresh the list.
	s.mu.Lock()
	unopened := s.db == nil && !s.closed
	s.mu.Unlock()
	if unopened {
		if s.root == "" {
			return nil, nil
		}
		if _, err := os.Stat(filepath.Join(s.root, "reading-positions.db")); errors.Is(err, os.ErrNotExist) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
	}
	db, err := s.database()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT r.book_id,r.format,r.fingerprint,r.opened,coalesce(p.fraction,0)
 FROM reading_recent r LEFT JOIN reading_positions p USING(library,book_id,format,fingerprint)
 WHERE r.library=? ORDER BY r.opened DESC,r.book_id LIMIT 100`, library)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RecentBook
	for rows.Next() {
		var b RecentBook
		b.Library = library
		if err := rows.Scan(&b.BookID, &b.Format, &b.Fingerprint, &b.Opened, &b.Fraction); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) ClearRecent(ctx context.Context, library string) error {
	if library == "" {
		return errors.New("missing library")
	}
	db, err := s.database()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "DELETE FROM reading_recent WHERE library=?", library)
	return err
}
