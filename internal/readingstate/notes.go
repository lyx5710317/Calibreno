package readingstate

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"dalibre/internal/readingtext"
)

// NoteData belongs to the book, independent of any conversation or model.
// Sources and Answer are evidence. Body and Thoughts are the reader's copy.
type NoteData struct {
	Sample, Partial    bool
	NoteVersion        int
	Created, Generated int64
	Edited             bool
	Sources            []readingtext.Fragment
	Question, Answer   string
	Body, Thoughts     string
	Marks              []string
	Scope              string
	Part, Parts        int
	ChapterHref        string
	Summary            bool
	TemplateVersion    int
	Template           string
}

type NoteIndex struct {
	Item
	Marks       []string
	SummaryHref string
}

var ErrInvalidNote = errors.New("invalid reading note")

func (n NoteData) Valid() bool {
	if n.NoteVersion != 1 || len(n.Sources) == 0 || len(n.Sources) > readingtext.MaxParts || len(n.Marks) > len(n.Sources) {
		return false
	}
	if n.Summary && (n.Edited || n.ChapterHref == "" || n.TemplateVersion <= 0 || n.Scope != "chapter" || strings.TrimSpace(n.Answer) == "" || n.Parts > 1) {
		return false
	}
	for _, f := range n.Sources {
		if !f.Valid() {
			return false
		}
	}
	for i, mark := range n.Marks {
		if mark == "" || slices.Contains(n.Marks[:i], mark) || !slices.ContainsFunc(n.Sources, func(f readingtext.Fragment) bool { return f.Range == mark }) {
			return false
		}
	}
	return strings.TrimSpace(n.Body) != "" || strings.TrimSpace(n.Thoughts) != "" || len(n.Marks) > 0
}

// Identity is unaffected by subsequent edits. Re-saving the same selection
// or the same answer opens its local copy instead of overwriting it.
func (n NoteData) Identity() string {
	key, _ := json.Marshal([]any{n.Sources, n.Question, n.Answer, n.Scope, n.Summary})
	return fmt.Sprintf("note-%x", sha256.Sum256(key))
}

func (s *Store) SaveNote(ctx context.Context, key Key, item Item, n NoteData) (Item, error) {
	if !n.Valid() {
		return Item{}, ErrInvalidNote
	}
	if n.Created == 0 {
		n.Created = time.Now().UnixNano()
	}
	data, err := json.Marshal(n)
	if err != nil {
		return Item{}, err
	}
	return s.saveItem(ctx, key, Note, item, data, n.Identity())
}

// Index the small fields needed by the TOC and the book overlay. Never
// load every answer into the reader or expose note bodies to the WebView.
// Pre-versioned notes have no markers and remain visible in the list.
func (s *Store) NoteIndex(ctx context.Context, key Key) ([]NoteIndex, error) {
	scope, err := itemScope(key, Note)
	if err != nil {
		return nil, err
	}
	db, err := s.database()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id,title,updated,
		CASE WHEN json_valid(body) AND json_extract(body,'$.NoteVersion')=1 THEN json_extract(body,'$.Marks') END,
		CASE WHEN json_valid(body) AND json_extract(body,'$.NoteVersion')=1 AND json_extract(body,'$.Summary')=1 THEN json_extract(body,'$.ChapterHref') END
		FROM (SELECT id,title,updated,CAST(content AS TEXT) AS body FROM assistant_items WHERE scope=? AND kind=?)
		ORDER BY updated DESC`, scope, Note)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NoteIndex
	for rows.Next() {
		var entry NoteIndex
		var marks, href *string
		if err := rows.Scan(&entry.ID, &entry.Title, &entry.Updated, &marks, &href); err != nil {
			return nil, err
		}
		if href != nil {
			entry.SummaryHref = *href
		}
		if marks != nil && json.Unmarshal([]byte(*marks), &entry.Marks) != nil {
			entry.Marks = nil
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}
