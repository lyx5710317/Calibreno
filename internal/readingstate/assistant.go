package readingstate

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const assistantSchema = `
CREATE TABLE IF NOT EXISTS assistant_items (
    scope TEXT NOT NULL, kind TEXT NOT NULL, id TEXT NOT NULL,
    title TEXT NOT NULL, content BLOB NOT NULL, updated INTEGER NOT NULL,
    PRIMARY KEY(scope,kind,id)
);
CREATE INDEX IF NOT EXISTS assistant_recent ON assistant_items(scope,kind,updated DESC);`

type ItemKind string

const (
	Conversation ItemKind = "conversation"
	Note         ItemKind = "note"
	Prompt       ItemKind = "prompt"
)

type Item struct {
	ID, Title string
	Updated   int64
}

func itemScope(key Key, kind ItemKind) (string, error) {
	switch kind {
	case Prompt:
		return "global", nil
	case Conversation, Note:
		key, err := key.normalized()
		if err != nil {
			return "", err
		}
		b, err := json.Marshal(key)
		return string(b), err
	}
	return "", errors.New("unknown assistant item")
}

// A zero ID inserts. A stale session cannot resurrect a deleted conversation
// or replace a newer revision from another window.
func (s *Store) SaveItem(ctx context.Context, key Key, kind ItemKind, item Item, content []byte) (Item, error) {
	return s.saveItem(ctx, key, kind, item, content, "")
}

func (s *Store) saveItem(ctx context.Context, key Key, kind ItemKind, item Item, content []byte, insertID string) (Item, error) {
	scope, err := itemScope(key, kind)
	if err != nil {
		return Item{}, err
	}
	if strings.TrimSpace(item.Title) == "" || !json.Valid(content) {
		return Item{}, errors.New("invalid assistant item")
	}
	db, err := s.database()
	if err != nil {
		return Item{}, err
	}
	now := time.Now().UnixNano()
	if item.ID == "" {
		item.ID = insertID
		if item.ID == "" {
			item.ID = rand.Text()
		}
		var res sql.Result
		res, err = db.ExecContext(ctx, `INSERT INTO assistant_items(scope,kind,id,title,content,updated) VALUES(?,?,?,?,?,?) ON CONFLICT(scope,kind,id) DO NOTHING`, scope, kind, item.ID, item.Title, content, now)
		if err == nil {
			if n, e := res.RowsAffected(); e != nil {
				return Item{}, e
			} else if n != 1 {
				return Item{}, sql.ErrNoRows
			}
		}
	} else {
		now = max(now, item.Updated+1)
		var res sql.Result
		res, err = db.ExecContext(ctx, `UPDATE assistant_items SET title=?,content=?,updated=? WHERE scope=? AND kind=? AND id=? AND updated=?`, item.Title, content, now, scope, kind, item.ID, item.Updated)
		if err == nil {
			if n, e := res.RowsAffected(); e != nil {
				return Item{}, e
			} else if n != 1 {
				return Item{}, sql.ErrNoRows
			}
		}
	}
	if err != nil {
		return Item{}, err
	}
	item.Updated = now
	return item, nil
}

// ListItems reads only short labels, never the bodies of all past chats.
func (s *Store) ListItems(ctx context.Context, key Key, kind ItemKind) ([]Item, error) {
	scope, err := itemScope(key, kind)
	if err != nil {
		return nil, err
	}
	db, err := s.database()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id,title,updated FROM assistant_items WHERE scope=? AND kind=? ORDER BY updated DESC`, scope, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		var item Item
		if err := rows.Scan(&item.ID, &item.Title, &item.Updated); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) LoadItem(ctx context.Context, key Key, kind ItemKind, item Item) ([]byte, error) {
	scope, err := itemScope(key, kind)
	if err != nil {
		return nil, err
	}
	db, err := s.database()
	if err != nil {
		return nil, err
	}
	var content []byte
	err = db.QueryRowContext(ctx, `SELECT content FROM assistant_items WHERE scope=? AND kind=? AND id=? AND updated=?`, scope, kind, item.ID, item.Updated).Scan(&content)
	return content, err
}

func (s *Store) DeleteItem(ctx context.Context, key Key, kind ItemKind, item Item) error {
	scope, err := itemScope(key, kind)
	if err != nil {
		return err
	}
	db, err := s.database()
	if err != nil {
		return err
	}
	res, err := db.ExecContext(ctx, `DELETE FROM assistant_items WHERE scope=? AND kind=? AND id=? AND updated=?`, scope, kind, item.ID, item.Updated)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return sql.ErrNoRows
	}
	return err
}

// Only return the first question and a short local excerpt for history search.
type ConversationLabel struct {
	Question, Chapter, Excerpt string
	Document                   bool
}

func (s *Store) ConversationLabels(ctx context.Context, key Key) (map[string]ConversationLabel, error) {
	scope, err := itemScope(key, Conversation)
	if err != nil {
		return nil, err
	}
	db, err := s.database()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id,
 COALESCE(json_extract(doc,'$.Turns[0].Material.Scope')='document',0),
 COALESCE(json_extract(doc,'$.Turns[0].question'),''),
 COALESCE(json_extract(doc,'$.Turns[0].Sources[0].Chapter'),json_extract(doc,'$.Sources[0].Chapter'),''),
 substr(COALESCE(json_extract(doc,'$.Turns[0].Sources[0].Text'),json_extract(doc,'$.Sources[0].Text'),''),1,100)
 FROM (SELECT id, CAST(content AS TEXT) AS doc FROM assistant_items WHERE scope=? AND kind=?) WHERE json_valid(doc)`, scope, Conversation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]ConversationLabel{}
	for rows.Next() {
		var id string
		var label ConversationLabel
		if err := rows.Scan(&id, &label.Document, &label.Question, &label.Chapter, &label.Excerpt); err != nil {
			return nil, err
		}
		result[id] = label
	}
	return result, rows.Err()
}
