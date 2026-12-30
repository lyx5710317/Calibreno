package readingstate

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"
	"time"

	"dalibre/internal/readingtext"
)

// Bookmarks are local to an exact edition. They never change the automatic
// resume point or participate in progress synchronization.
type Bookmark struct {
	Position
	Chapter, Excerpt string
	Created          int64
}

const bookmarkSchema = `
CREATE TABLE IF NOT EXISTS reading_bookmarks (
 library TEXT NOT NULL, book_id INTEGER NOT NULL, format TEXT NOT NULL, fingerprint TEXT NOT NULL,
 locator TEXT NOT NULL, fraction REAL NOT NULL, chapter TEXT NOT NULL, excerpt TEXT NOT NULL,
 created INTEGER NOT NULL, PRIMARY KEY (library,book_id,format,fingerprint,locator)
);`

func (s *Store) Bookmarks(ctx context.Context, key Key) ([]Bookmark, error) {
	k, err := key.normalized()
	if err != nil {
		return nil, err
	}
	db, err := s.database()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT locator,fraction,chapter,excerpt,created FROM reading_bookmarks
 WHERE library=? AND book_id=? AND format=? AND fingerprint=? ORDER BY fraction,created`, k.Library, k.BookID, k.Format, k.Fingerprint)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Bookmark
	for rows.Next() {
		var b Bookmark
		if err := rows.Scan(&b.Locator, &b.Fraction, &b.Chapter, &b.Excerpt, &b.Created); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) AddBookmark(ctx context.Context, key Key, b Bookmark) error {
	k, err := key.normalized()
	if err != nil {
		return err
	}
	if !readingtext.ValidLocator(b.Locator) || math.IsNaN(b.Fraction) || b.Fraction < 0 || b.Fraction > 1 {
		return errors.New("invalid bookmark position")
	}
	if b.Created <= 0 {
		b.Created = time.Now().UnixNano()
	}
	db, err := s.database()
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO reading_bookmarks (library,book_id,format,fingerprint,locator,fraction,chapter,excerpt,created)
 VALUES (?,?,?,?,?,?,?,?,?) ON CONFLICT(library,book_id,format,fingerprint,locator) DO NOTHING`,
		k.Library, k.BookID, k.Format, k.Fingerprint, b.Locator, b.Fraction, b.Chapter, strings.TrimSpace(b.Excerpt), b.Created)
	return err
}

func (s *Store) RemoveBookmark(ctx context.Context, key Key, b Bookmark) error {
	k, err := key.normalized()
	if err != nil {
		return err
	}
	db, err := s.database()
	if err != nil {
		return err
	}
	result, err := db.ExecContext(ctx, `DELETE FROM reading_bookmarks WHERE library=? AND book_id=? AND format=? AND fingerprint=? AND locator=? AND created=?`, k.Library, k.BookID, k.Format, k.Fingerprint, b.Locator, b.Created)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
