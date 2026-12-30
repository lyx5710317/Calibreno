package readingstate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"dalibre/internal/readingrecord"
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
	MarkStyle          string `json:",omitempty"`
	MarkColor          string `json:",omitempty"`
	Scope              string
	Part, Parts        int
	ChapterHref        string
	Summary            bool
	TemplateVersion    int
	Template           string
}

type NoteIndex struct {
	Item
	Marks                     []string
	SummaryHref               string
	MarkStyle, MarkColor      string
	Chapter, Locator, Preview string
	FromAI                    bool
	Excerpt, SearchText       string
	// Local search only. Never expose the editable copy as a book excerpt.
	noteText string
}

// MatchesText searches the full editable note independently of its short
// preview. The caller normalizes the query once for the entire list.
func (n NoteIndex) MatchesText(query string) bool {
	return query == "" || strings.Contains(n.SearchText, query) || strings.Contains(n.noteText, query) ||
		strings.Contains(strings.ToLower(n.Chapter), query) || strings.Contains(strings.ToLower(n.Preview), query)
}

var ErrInvalidNote = errors.New("invalid reading note")

func ValidMarkColor(name string) bool {
	switch name {
	case "yellow", "green", "blue", "orange", "purple":
		return true
	}
	return false
}

func (n NoteData) Valid() bool {
	if n.MarkStyle != "" && n.MarkStyle != "highlight" && n.MarkStyle != "underline" || n.MarkColor != "" && !ValidMarkColor(n.MarkColor) {
		return false
	}
	if len(n.Marks) == 0 && (n.MarkStyle != "" || n.MarkColor != "") {
		return false
	}
	if n.NoteVersion != 1 || len(n.Sources) > readingtext.MaxParts || len(n.Marks) > len(n.Sources) {
		return false
	}
	if n.Scope == string(readingrecord.Chat) || n.Scope == string(readingrecord.Document) {
		// A chat note preserves the original question and answer. It cannot
		// own an underline or become a regenerable chapter summary.
		exchange := readingrecord.Exchange{Mode: readingrecord.Ask, Question: n.Question, Answer: n.Answer}
		if len(n.Sources) != 0 || n.ChapterHref != "" || n.Part != 0 || n.Parts != 0 ||
			n.Edited || n.Sample || n.Partial || n.Summary || (n.Template != "" && n.Template != n.Question) || !exchange.ValidChat() {
			return false
		}
	} else if len(n.Sources) == 0 {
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
	if (n.Scope == string(readingrecord.Chat) || n.Scope == string(readingrecord.Document)) && len(n.Sources) == 0 {
		n.Sources = nil // JSON [] and null describe the same source-free reply.
	}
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

// Index original excerpts for local search, plus metadata for the TOC
// and the book overlay. Never send note bodies back to the WebView.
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
        CASE WHEN json_valid(body) THEN coalesce(json_extract(body,'$.MarkStyle'),'') ELSE '' END,
        CASE WHEN json_valid(body) THEN coalesce(json_extract(body,'$.MarkColor'),'') ELSE '' END,
        CASE WHEN json_valid(body) THEN coalesce(json_extract(body,'$.Sources[0].Chapter'),json_extract(body,'$.Turns[0].Sources[0].Chapter'),'') ELSE '' END,
        CASE WHEN json_valid(body) THEN coalesce(json_extract(body,'$.Sources[0].Range'),json_extract(body,'$.Sources[0].Locator'),json_extract(body,'$.Turns[0].Sources[0].Locator'),'') ELSE '' END,
        CASE WHEN json_valid(body) THEN substr(coalesce(nullif(json_extract(body,'$.Thoughts'),''),nullif(json_extract(body,'$.Body'),''),json_extract(body,'$.Answer'),''),1,160) ELSE '' END,
        CASE WHEN json_valid(body) THEN coalesce(json_extract(body,'$.Body'),'') || char(10) || coalesce(json_extract(body,'$.Thoughts'),'') ELSE '' END,
		CASE WHEN json_valid(body) AND json_extract(body,'$.Scope') IS NOT 'chat' AND json_extract(body,'$.NoteVersion')=1 THEN json_extract(body,'$.Marks') END,
		CASE WHEN json_valid(body) AND json_extract(body,'$.Scope') IS NOT 'chat' AND json_extract(body,'$.NoteVersion')=1 AND json_extract(body,'$.Summary')=1 THEN json_extract(body,'$.ChapterHref') END,
		CASE WHEN json_valid(body) THEN COALESCE(length(json_extract(body,'$.Answer')),length(json_extract(body,'$.Turns[0].answer')),0)>0 ELSE 0 END,
		CASE WHEN json_valid(body) AND json_extract(body,'$.Scope') IS NOT 'chat' THEN COALESCE((SELECT group_concat(COALESCE(NULLIF(json_extract(value,'$.Quote'),''),json_extract(value,'$.Text')),' ')
		  FROM json_each(CASE WHEN json_type(body,'$.Sources')='array' THEN json_extract(body,'$.Sources')
		   WHEN json_type(body,'$.Turns[0].Sources')='array' THEN json_extract(body,'$.Turns[0].Sources') ELSE '[]' END) WHERE type='object'),'') ELSE '' END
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
		if err := rows.Scan(&entry.ID, &entry.Title, &entry.Updated, &entry.MarkStyle, &entry.MarkColor, &entry.Chapter, &entry.Locator, &entry.Preview, &entry.noteText, &marks, &href, &entry.FromAI, &entry.SearchText); err != nil {
			return nil, err
		}
		if href != nil {
			entry.SummaryHref = *href
		}
		if marks != nil && json.Unmarshal([]byte(*marks), &entry.Marks) != nil {
			entry.Marks = nil
		}
		entry.Excerpt = strings.Join(strings.Fields(entry.SearchText), " ")
		if text := []rune(entry.Excerpt); len(text) > 80 {
			entry.Excerpt = string(text[:79]) + "…"
		}
		entry.noteText = strings.ToLower(entry.noteText)
		entry.SearchText = strings.ToLower(entry.Title + " " + entry.SearchText)
		out = append(out, entry)
	}
	return out, rows.Err()
}

// SelectionNote loads a single matching annotation without reading other notes.
func (s *Store) SelectionNote(ctx context.Context, key Key, n NoteData) (Item, []byte, error) {
	scope, err := itemScope(key, Note)
	if err != nil {
		return Item{}, nil, err
	}
	db, err := s.database()
	if err != nil {
		return Item{}, nil, err
	}
	var raw []byte
	var item Item
	err = db.QueryRowContext(ctx, `SELECT id,title,updated,content FROM assistant_items WHERE scope=? AND kind=? AND id=?`, scope, Note, n.Identity()).Scan(&item.ID, &item.Title, &item.Updated, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Item{}, nil, nil
	}
	return item, raw, err
}
