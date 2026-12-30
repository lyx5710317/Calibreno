package readingstate

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// File grants are independent of notes, the history shelf and WebDAV.
// The scope binds the exact format/revision. The account is an opaque tag.
const linksSchema = `
CREATE TABLE IF NOT EXISTS reader_uploads (
 account TEXT NOT NULL, scope TEXT NOT NULL, reference TEXT NOT NULL,
 title TEXT NOT NULL, format TEXT NOT NULL, uploaded INTEGER NOT NULL,
 PRIMARY KEY(account,reference)
);
CREATE INDEX IF NOT EXISTS reader_uploads_recent ON reader_uploads(account,scope,uploaded DESC);
CREATE TABLE IF NOT EXISTS reader_last_dialog (
 account TEXT NOT NULL,scope TEXT NOT NULL,book INTEGER NOT NULL,dialog TEXT NOT NULL,
 PRIMARY KEY(account,scope,book)
);`

type Upload struct {
	Account, Reference, Title, Format string
	Uploaded                          int64
}

func (s *Store) RecordUpload(ctx context.Context, key Key, u Upload) (Upload, error) {
	scope, e := itemScope(key, Conversation)
	if e != nil {
		return Upload{}, e
	}
	if u.Account == "" || u.Reference == "" || strings.TrimSpace(u.Title) == "" {
		return Upload{}, errors.New("incomplete upload record")
	}
	db, e := s.database()
	if e != nil {
		return Upload{}, e
	}
	u.Format, u.Uploaded = strings.ToUpper(key.Format), time.Now().UnixNano()
	_, e = db.ExecContext(ctx, `INSERT INTO reader_uploads(account,scope,reference,title,format,uploaded) VALUES(?,?,?,?,?,?)`, u.Account, scope, u.Reference, u.Title, u.Format, u.Uploaded)
	if e != nil {
		return Upload{}, e
	}
	return u, nil
}

// ListUploads never calls a provider's account-wide file listing.
func (s *Store) ListUploads(ctx context.Context, account string, key *Key) ([]Upload, error) {
	if account == "" {
		return nil, errors.New("no account")
	}
	query := `SELECT reference,title,format,uploaded FROM reader_uploads WHERE account=?`
	args := []any{account}
	if key != nil {
		scope, e := itemScope(*key, Conversation)
		if e != nil {
			return nil, e
		}
		query += " AND scope=?"
		args = append(args, scope)
	}
	db, e := s.database()
	if e != nil {
		return nil, e
	}
	rows, e := db.QueryContext(ctx, query+" ORDER BY uploaded DESC", args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []Upload
	for rows.Next() {
		u := Upload{Account: account}
		if e := rows.Scan(&u.Reference, &u.Title, &u.Format, &u.Uploaded); e != nil {
			return nil, e
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) ForgetUpload(ctx context.Context, u Upload) error {
	db, e := s.database()
	if e != nil {
		return e
	}
	_, e = db.ExecContext(ctx, `DELETE FROM reader_uploads WHERE account=? AND reference=?`, u.Account, u.Reference)
	return e
}

func (s *Store) RememberDialog(ctx context.Context, key Key, account string, book bool, item Item) error {
	if account == "" || item.ID == "" {
		return nil
	}
	scope, e := itemScope(key, Conversation)
	if e != nil {
		return e
	}
	db, e := s.database()
	if e != nil {
		return e
	}
	// A delayed callback for a removed or superseded revision must not
	// overwrite the pointer to a newer conversation.
	_, e = db.ExecContext(ctx, `INSERT INTO reader_last_dialog(account,scope,book,dialog)
 SELECT ?,scope,?,id FROM assistant_items WHERE scope=? AND kind=? AND id=? AND updated=?
 ON CONFLICT(account,scope,book) DO UPDATE SET dialog=excluded.dialog`, account, book, scope, Conversation, item.ID, item.Updated)
	return e
}

func (s *Store) LastDialog(ctx context.Context, key Key, account string, book bool) (Item, []byte, error) {
	var it Item
	var data []byte
	scope, e := itemScope(key, Conversation)
	if e != nil {
		return it, nil, e
	}
	db, e := s.database()
	if e != nil {
		return it, nil, e
	}
	e = db.QueryRowContext(ctx, `SELECT i.id,i.title,i.updated,i.content FROM reader_last_dialog d
 JOIN assistant_items i ON i.scope=d.scope AND i.id=d.dialog AND i.kind='conversation'
 WHERE d.account=? AND d.scope=? AND d.book=?`, account, scope, book).Scan(&it.ID, &it.Title, &it.Updated, &data)
	if errors.Is(e, sql.ErrNoRows) {
		return Item{}, nil, nil
	}
	return it, data, e
}
