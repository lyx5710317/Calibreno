package readingstate

import (
	"bufio"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"dalibre/internal/readingtext"
)

// Only export user records. Never copy the database, provider file handles,
// service credentials, library contents or WebDAV synchronization checkpoints.
const backupHeader = "Calibreno reading archive v1\n"
const maxArchive = 512 << 20
const maxRecord = 32 << 20

var ErrArchive = errors.New("invalid or oversized reading archive")

type backupRecord struct {
	Opened   int64 `json:",omitempty"`
	Kind     string
	Key      Key
	Position *Position       `json:",omitempty"`
	Bookmark *Bookmark       `json:",omitempty"`
	Item     *Item           `json:",omitempty"`
	Content  json.RawMessage `json:",omitempty"`
}

func (v backupRecord) valid() bool {
	if v.Kind != string(Prompt) {
		k, err := v.Key.normalized()
		if err != nil || k != v.Key {
			return false
		}
	} else if v.Key != (Key{}) {
		return false
	}
	if v.Kind == "recent" {
		return v.Opened > 0 && v.Position == nil && v.Bookmark == nil && v.Item == nil && v.Content == nil
	}
	if v.Opened != 0 {
		return false
	}
	switch v.Kind {
	case "position":
		return v.Position != nil && v.Item == nil && v.Bookmark == nil && v.Content == nil &&
			v.Position.Fraction >= 0 && v.Position.Fraction <= 1 && len(v.Position.Locator) <= 16384
	case "bookmark":
		b := v.Bookmark
		return b != nil && v.Item == nil && v.Position == nil && v.Content == nil &&
			b.Fraction >= 0 && b.Fraction <= 1 && readingtext.ValidLocator(b.Locator) && b.Created > 0
	case string(Note), string(Conversation), string(Prompt):
		return v.Position == nil && v.Bookmark == nil && v.Item != nil && v.Item.ID != "" && v.Item.Updated > 0 &&
			strings.TrimSpace(v.Item.Title) != "" && json.Valid(v.Content)
	}
	return false
}

func exportRecords(ctx context.Context, tx *sql.Tx, w io.Writer) error {
	if _, err := io.WriteString(w, backupHeader); err != nil {
		return err
	}
	remaining := maxArchive - len(backupHeader)
	for _, query := range []string{
		"SELECT library,book_id,format,fingerprint,opened FROM reading_recent",
		"SELECT library,book_id,format,fingerprint,locator,fraction FROM reading_positions",
		"SELECT library,book_id,format,fingerprint,locator,fraction,chapter,excerpt,created FROM reading_bookmarks",
		"SELECT scope,kind,id,title,updated,content FROM assistant_items WHERE kind IN ('note','conversation','prompt')",
	} {
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			return err
		}
		for rows.Next() {
			var v backupRecord
			k := &v.Key
			if len(cols) == 5 {
				v.Kind = "recent"
				if err = rows.Scan(&k.Library, &k.BookID, &k.Format, &k.Fingerprint, &v.Opened); err != nil {
					return err
				}
			} else if cols[0] == "scope" {
				var scope string
				var item Item
				var data []byte
				if err = rows.Scan(&scope, &v.Kind, &item.ID, &item.Title, &item.Updated, &data); err != nil {
					return err
				}
				if scope != "global" && json.Unmarshal([]byte(scope), k) != nil {
					return ErrArchive
				}
				v.Item, v.Content = &item, data
			} else {
				var b Bookmark
				dst := []any{&k.Library, &k.BookID, &k.Format, &k.Fingerprint, &b.Locator, &b.Fraction}
				v.Kind, v.Position = "position", &b.Position
				if len(cols) == 9 {
					v.Kind, v.Position, v.Bookmark = "bookmark", nil, &b
					dst = append(dst, &b.Chapter, &b.Excerpt, &b.Created)
				}
				if err = rows.Scan(dst...); err != nil {
					return err
				}
			}
			if !v.valid() {
				return ErrArchive
			}
			data, err := json.Marshal(v)
			remaining -= len(data) + 1
			if err != nil || remaining < 0 || len(data)+1 >= maxRecord {
				return ErrArchive
			}
			if _, err = w.Write(append(data, '\n')); err != nil {
				return err
			}
		}
		if err = rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

// Finish and sync the compressed stream before publishing a snapshot.
// Explicit exports never overwrite another file or a live database.
func (s *Store) Export(ctx context.Context, path string) error {
	db, err := s.database()
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".reading-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	z := gzip.NewWriter(f)
	if err = exportRecords(ctx, tx, z); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if err = z.Close(); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = os.Link(f.Name(), path); err == nil || errors.Is(err, os.ErrExist) {
		return err
	}
	// FAT and some network shares do not support hard links.
	src, err := os.Open(f.Name())
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if err = errors.Join(err, dst.Sync(), dst.Close()); err != nil {
		_ = os.Remove(path)
	}
	return err
}

func readArchive(ctx context.Context, path string, apply func(backupRecord) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return ErrArchive
	}
	defer z.Close()
	limit := &io.LimitedReader{R: z, N: maxArchive + 1}
	lines := bufio.NewScanner(limit)
	lines.Buffer(nil, maxRecord)
	if !lines.Scan() || lines.Text()+"\n" != backupHeader {
		return ErrArchive
	}
	for lines.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var v backupRecord
		if json.Unmarshal(lines.Bytes(), &v) != nil || !v.valid() {
			return ErrArchive
		}
		if err := apply(v); err != nil {
			return err
		}
	}
	// Reading to EOF checks the gzip checksum, including the final record.
	if lines.Err() != nil || limit.N == 0 {
		return ErrArchive
	}
	return ctx.Err()
}

// Restore is a single insert-only transaction. Conflicts always keep the
// local copy, even if clocks disagree. Malformed/truncated input rolls back.
func (s *Store) Restore(ctx context.Context, path string) (int, error) {
	// Validate before rotating any snapshots. Preserve the selected archive if
	// it is itself the oldest recovery point in the rotation.
	if err := readArchive(ctx, path, func(backupRecord) error { return nil }); err != nil {
		return 0, err
	}
	if err := s.snapshot(ctx, "restore", time.Now(), path); err != nil {
		return 0, err
	}
	db, err := s.database()
	if err != nil {
		return 0, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	added := 0
	err = readArchive(ctx, path, func(v backupRecord) error {
		k := v.Key
		var result sql.Result
		var err error
		switch v.Kind {
		case "recent":
			result, err = tx.ExecContext(ctx, "INSERT INTO reading_recent(library,book_id,format,fingerprint,opened) VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING", k.Library, k.BookID, k.Format, k.Fingerprint, v.Opened)
		case "position":
			p := v.Position
			result, err = tx.ExecContext(ctx, "INSERT INTO reading_positions(library,book_id,format,fingerprint,locator,fraction) VALUES(?,?,?,?,?,?) ON CONFLICT DO NOTHING", k.Library, k.BookID, k.Format, k.Fingerprint, p.Locator, p.Fraction)
		case "bookmark":
			b := v.Bookmark
			result, err = tx.ExecContext(ctx, "INSERT INTO reading_bookmarks(library,book_id,format,fingerprint,locator,fraction,chapter,excerpt,created) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING", k.Library, k.BookID, k.Format, k.Fingerprint, b.Locator, b.Fraction, b.Chapter, b.Excerpt, b.Created)
		default:
			scope, e := itemScope(k, ItemKind(v.Kind))
			if e != nil {
				return e
			}
			result, err = tx.ExecContext(ctx, "INSERT INTO assistant_items(scope,kind,id,title,updated,content) VALUES(?,?,?,?,?,?) ON CONFLICT DO NOTHING", scope, v.Kind, v.Item.ID, v.Item.Title, v.Item.Updated, []byte(v.Content))
		}
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		added += int(count)
		return err
	})
	if err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return added, nil
}

func (s *Store) BackupDir() string {
	if s.root == "" {
		return ""
	}
	return filepath.Join(s.root, "reading-backups")
}

var snapshotName = regexp.MustCompile(`^(daily|update|restore|migration)-[0-9]{8}-[0-9]{6}-[0-9]{9}\.crbackup$`)
var snapshotLock sync.Mutex

// Keep independent retention pools so manual operations cannot evict the
// last pre-update snapshot. Never rotate exports outside our naming scheme.
func (s *Store) Snapshot(ctx context.Context, reason string, now time.Time) error {
	return s.snapshot(ctx, reason, now, "")
}
func (s *Store) snapshot(ctx context.Context, reason string, now time.Time, protect string) error {
	dir := s.BackupDir()
	if dir == "" {
		return nil
	}
	name := reason + "-" + now.Format("20060102-150405") + fmt.Sprintf("-%09d.crbackup", now.Nanosecond())
	if !snapshotName.MatchString(name) {
		return ErrArchive
	}
	snapshotLock.Lock()
	defer snapshotLock.Unlock()
	if _, err := os.Stat(filepath.Join(s.root, "reading-positions.db")); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	list, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var old []string
	for _, e := range list {
		if !e.Type().IsRegular() || !strings.HasPrefix(e.Name(), reason+"-") || !snapshotName.MatchString(e.Name()) {
			continue
		}
		if reason == "daily" && strings.HasPrefix(e.Name(), "daily-"+now.Format("20060102")+"-") {
			// A disconnected share may have left a partial fallback copy.
			// Its name alone is not evidence of a usable recovery point.
			err := readArchive(ctx, filepath.Join(dir, e.Name()), func(backupRecord) error { return nil })
			if err == nil {
				return nil
			}
			if !errors.Is(err, ErrArchive) {
				return err
			}
			if e.Name() == name {
				name = reason + "-" + now.Format("20060102-150405") + fmt.Sprintf("-%09d.crbackup", (now.Nanosecond()+1)%1_000_000_000)
			}
		}
		old = append(old, e.Name())
	}
	path := filepath.Join(dir, name)
	if err := s.Export(ctx, path); err != nil {
		return err
	}
	// Verify the final published bytes before dropping any prior snapshot.
	if err := readArchive(ctx, path, func(backupRecord) error { return nil }); err != nil {
		return err
	}
	slices.Reverse(old)
	keep := 3
	if reason == "daily" {
		keep = 7
	}
	for _, n := range old[min(len(old), keep-1):] {
		p := filepath.Join(dir, n)
		if protect != "" {
			source, e1 := os.Stat(protect)
			target, e2 := os.Stat(p)
			if e1 != nil || e2 != nil || os.SameFile(source, target) {
				continue
			}
		}
		if err := os.Remove(p); err != nil {
			return err
		}
	}
	return nil
}
