package readingstate

import (
	"context"
	"database/sql"
	"errors"
	"math"
)

// Install tracking only when a book is explicitly paired. The local reader
// keeps using the same Save statement, including while another device syncs.
const createSync = `CREATE TABLE IF NOT EXISTS reading_sync (
	channel TEXT NOT NULL,
	library TEXT NOT NULL, book_id INTEGER NOT NULL, format TEXT NOT NULL, fingerprint TEXT NOT NULL,
	revision INTEGER NOT NULL DEFAULT 1,
	pending INTEGER NOT NULL DEFAULT 0,
	common BLOB, etag TEXT NOT NULL DEFAULT '',
	previous_locator TEXT, previous_fraction REAL,
	PRIMARY KEY (channel,library,book_id,format,fingerprint)
);
CREATE TRIGGER IF NOT EXISTS reading_sync_insert AFTER INSERT ON reading_positions
BEGIN
	UPDATE reading_sync SET revision=revision+1,pending=1
	WHERE library=NEW.library AND book_id=NEW.book_id AND format=NEW.format AND fingerprint=NEW.fingerprint;
END;
CREATE TRIGGER IF NOT EXISTS reading_sync_update AFTER UPDATE ON reading_positions
WHEN NEW.locator<>OLD.locator OR NEW.fraction<>OLD.fraction
BEGIN
	UPDATE reading_sync SET revision=revision+1,pending=1
	WHERE library=NEW.library AND book_id=NEW.book_id AND format=NEW.format AND fingerprint=NEW.fingerprint;
END;`

var ErrSyncChanged = errors.New("reading position or sync state changed")

type Checkpoint struct {
	Position, Previous *Position
	Common             []byte
	ETag               string
	Pending            bool
	channel            string
	key                Key
	owner              *Store
	revision           int64
}

func (c Checkpoint) SameRevision(other Checkpoint) bool {
	return c.owner == other.owner && c.channel == other.channel && c.key == other.key && c.revision == other.revision
}

func (s *Store) Checkpoint(ctx context.Context, key Key, channel string) (Checkpoint, error) {
	key, err := key.normalized()
	if err != nil {
		return Checkpoint{}, err
	}
	if channel == "" {
		return Checkpoint{}, errors.New("missing sync channel")
	}
	db, err := s.database()
	if err != nil {
		return Checkpoint{}, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Checkpoint{}, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, createSync); err != nil {
		return Checkpoint{}, err
	}
	args := []any{channel, key.Library, key.BookID, key.Format, key.Fingerprint}
	if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO reading_sync(channel,library,book_id,format,fingerprint,pending)
		VALUES (?1,?2,?3,?4,?5,EXISTS(SELECT 1 FROM reading_positions
			WHERE library=?2 AND book_id=?3 AND format=?4 AND fingerprint=?5))`, args...); err != nil {
		return Checkpoint{}, err
	}
	cp := Checkpoint{key: key, channel: channel, owner: s}
	var loc, prev sql.NullString
	var pct, prevPct sql.NullFloat64
	err = tx.QueryRowContext(ctx, `SELECT revision,pending,common,etag,previous_locator,previous_fraction,locator,fraction
		FROM reading_sync LEFT JOIN reading_positions USING(library,book_id,format,fingerprint)
		WHERE channel=? AND library=? AND book_id=? AND format=? AND fingerprint=?`, args...).
		Scan(&cp.revision, &cp.Pending, &cp.Common, &cp.ETag, &prev, &prevPct, &loc, &pct)
	if err != nil {
		return Checkpoint{}, err
	}
	if loc.Valid {
		cp.Position = &Position{loc.String, pct.Float64}
	}
	if prev.Valid {
		cp.Previous = &Position{prev.String, prevPct.Float64}
	}
	return cp, tx.Commit()
}

// CommitCheckpoint compares the revision inside the same transaction that
// installs the remote position and saves the previous position for recovery.
func (s *Store) CommitCheckpoint(ctx context.Context, cp Checkpoint, next Position, common []byte, etag string) error {
	return s.CommitResolved(ctx, cp, next, common, etag, nil)
}

// CommitResolved also remembers a cloud position displaced by an explicit
// "keep this device" choice, even though the local position did not change.
func (s *Store) CommitResolved(ctx context.Context, cp Checkpoint, next Position, common []byte, etag string, displaced *Position) error {
	if cp.owner != s {
		return ErrSyncChanged
	}
	if next.Locator == "" || math.IsNaN(next.Fraction) || next.Fraction < 0 || next.Fraction > 1 || len(common) == 0 {
		return errors.New("invalid synchronization result")
	}
	db, err := s.database()
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	k := cp.key
	args := []any{cp.channel, k.Library, k.BookID, k.Format, k.Fingerprint}
	// Claim the revision before touching the reader row. Save may have
	// changed it even when a reader returned to the same location.
	res, err := tx.ExecContext(ctx, `UPDATE reading_sync SET revision=revision+1
		WHERE channel=? AND library=? AND book_id=? AND format=? AND fingerprint=? AND revision=?`, append(args, cp.revision)...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrSyncChanged
	}
	if _, err = tx.ExecContext(ctx, `UPDATE reading_sync SET (previous_locator,previous_fraction)=
		(SELECT locator,fraction FROM reading_positions
		WHERE library=?2 AND book_id=?3 AND format=?4 AND fingerprint=?5)
		WHERE channel=?1 AND library=?2 AND book_id=?3 AND format=?4 AND fingerprint=?5
		AND EXISTS(SELECT 1 FROM reading_positions WHERE library=?2 AND book_id=?3 AND format=?4 AND fingerprint=?5
		AND (locator<>?6 OR fraction<>?7))`, append(args, next.Locator, next.Fraction)...); err != nil {
		return err
	}
	if displaced != nil {
		if _, err = tx.ExecContext(ctx, `UPDATE reading_sync SET previous_locator=?6,previous_fraction=?7
			WHERE channel=?1 AND library=?2 AND book_id=?3 AND format=?4 AND fingerprint=?5`, append(args, displaced.Locator, displaced.Fraction)...); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, putPosition, k.Library, k.BookID, k.Format, k.Fingerprint, next.Locator, next.Fraction); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE reading_sync SET common=?6,etag=?7,pending=0
		WHERE channel=?1 AND library=?2 AND book_id=?3 AND format=?4 AND fingerprint=?5`, append(args, common, etag)...); err != nil {
		return err
	}
	return tx.Commit()
}
