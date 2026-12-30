package app

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

type overlayMark struct {
	Range string `json:"range"`
	Style string `json:"style"`
	Color string `json:"color"`
}

var markColorNames = []string{"yellow", "green", "blue", "orange", "purple"}

func markColorLabels() []string {
	return []string{locales.ReadingYellow(), locales.ReadingGreen(), locales.ReadingBlue(), locales.ReadingOrange(), locales.ReadingPurple()}
}

func (r *bookReader) markColor(style string) string {
	name := r.a.settings.ReaderMarkColor
	if style == "underline" {
		name = r.a.settings.ReaderLineColor
		if !readingstate.ValidMarkColor(name) {
			return "green"
		}
	}
	if !readingstate.ValidMarkColor(name) {
		return "yellow"
	}
	return name
}
func (r *bookReader) rememberMarkColor(style, color string) {
	if !readingstate.ValidMarkColor(color) {
		return
	}
	dest := &r.a.settings.ReaderMarkColor
	if style == "underline" {
		dest = &r.a.settings.ReaderLineColor
	}
	if *dest == color {
		return
	}
	*dest = color
	r.a.saveSettings()
	raw, _ := json.Marshal([]string{style, color})
	r.action("setMarkColor(..." + string(raw) + ")")
}

func (r *bookReader) markError(s string) {
	raw, _ := json.Marshal(s)
	r.action("markNotice(" + string(raw) + ")")
	if r.tools.panel == sectionNotes {
		r.tools.message, r.tools.bad = s, true
	}
}

// The selection is read exactly once. Applying a style never starts an AI
// job, changes the active panel or dismisses a draft.
func (r *bookReader) quickMark(id uint64, action, color string) {
	if r.evaluate == nil || r.closed || r.closing || r.session == nil {
		return
	}
	switch action {
	case "highlight", "underline":
		if !readingstate.ValidMarkColor(color) {
			return
		}
	case "clear", "copy":
	default:
		return
	}
	if action != "copy" && (r.notes.marking || r.notes.editing() || (r.tools.panel == sectionNotes && r.tools.cancel != nil)) {
		r.markError(locales.ReadingMarkConflict())
		return
	}
	key, eval, store := r.positionKey(), r.evaluate, r.a.readers.store
	if action != "copy" {
		r.notes.marking = true
	}
	r.a.run(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		parts, err := readingtext.TakeSelection(ctx, eval, id)
		var data readingstate.NoteData
		var saved readingstate.Item
		if err == nil && len(parts) == 0 {
			err = readingstate.ErrInvalidNote
		}
		if err == nil && action != "copy" {
			n := readingstate.NoteData{NoteVersion: 1, Scope: "selection", ChapterHref: parts[0].Href}
			for _, p := range parts {
				n.Sources = append(n.Sources, p.Fragment)
				if p.Range == "" {
					err = readingstate.ErrInvalidNote
					break
				}
				n.Marks = append(n.Marks, p.Range)
			}
			if err == nil {
				saved, data, err = applySelectionMark(ctx, store, key, n, action, color)
			}
		}
		r.a.post(func() {
			if action != "copy" {
				r.notes.marking = false
			}
			if r.closed || r.closing || r.positionKey() != key {
				return
			}
			if err != nil {
				r.markError(locales.ReadingMarkFailed())
				return
			}
			if action == "copy" {
				var text []string
				for _, p := range parts {
					text = append(text, p.Text)
				}
				copyText(strings.Join(text, "\n"))
				return
			}
			if action != "clear" {
				r.rememberMarkColor(action, color)
			}
			r.markChanged(saved, data)
		})
	})
}

// Store the selection and its annotation as one versioned note. Updates
// use optimistic concurrency and preserve user text, titles and thoughts.
func applySelectionMark(ctx context.Context, s *readingstate.Store, key readingstate.Key, n readingstate.NoteData, action, color string) (readingstate.Item, readingstate.NoteData, error) {
	item := readingstate.Item{Title: shortReadingTitle(n.Sources[0].Text)}
	id := n.Identity()
	old, raw, err := s.SelectionNote(ctx, key, n)
	if err != nil {
		return item, n, err
	}
	if old.ID != "" {
		existing, err := decodeLocalNote(raw, old.Updated)
		if err != nil || existing.Identity() != id {
			return item, n, readingstate.ErrInvalidNote
		}
		existing.Marks = n.Marks
		item, n = old, existing
	}
	if action == "clear" {
		if item.ID == "" {
			return item, n, readingstate.ErrInvalidNote
		}
		n.Marks = nil
		n.MarkStyle, n.MarkColor = "", ""
		if strings.TrimSpace(n.Body) == "" && strings.TrimSpace(n.Thoughts) == "" {
			return item, n, s.DeleteItem(ctx, key, readingstate.Note, item)
		}
	} else {
		n.MarkStyle, n.MarkColor = action, color
	}
	saved, err := s.SaveNote(ctx, key, item, n)
	return saved, n, err
}

func (r *bookReader) markChanged(saved readingstate.Item, data readingstate.NoteData) {
	if b := r.notes.opened; b != nil && b.item.ID == saved.ID && !r.notes.editing() {
		if len(data.Marks) == 0 && !data.Valid() {
			r.notes.opened = nil
		} else {
			b.item, b.data = saved, data
		}
	}
	r.refreshNotes()
}

// Resolve by the original note and range, never the current page selection.
// A shared anchor needs a choice of note before changes can be applied.
func (r *bookReader) modifyMark(mark, action, color string) {
	if r.closed || r.closing || r.session == nil || !readingtext.ValidLocator(mark) {
		return
	}
	if action != "clear" && action != "note" && ((action != "highlight" && action != "underline") || !readingstate.ValidMarkColor(color)) {
		return
	}
	if r.notes.marking || r.notes.editing() || r.tools.panel == sectionNotes && r.tools.cancel != nil {
		r.markError(locales.ReadingMarkConflict())
		return
	}
	var match readingstate.Item
	for _, row := range r.notes.items {
		if !slices.Contains(row.Marks, mark) {
			continue
		}
		if match.ID != "" {
			r.noteEvent(mark, false)
			return
		}
		match = row.Item
	}
	if match.ID == "" {
		return
	}
	if action == "note" {
		if r.enterNotes() {
			r.openNoteWith(match, "edit")
		}
		return
	}
	key, store := r.positionKey(), r.a.readers.store
	r.notes.marking = true
	r.a.run(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		raw, err := store.LoadItem(ctx, key, readingstate.Note, match)
		var n readingstate.NoteData
		var saved readingstate.Item
		if err == nil {
			n, err = decodeLocalNote(raw, match.Updated)
		}
		if err == nil {
			if !slices.Contains(n.Marks, mark) {
				err = readingstate.ErrInvalidNote
			} else {
				if action == "clear" {
					n.Marks = slices.DeleteFunc(n.Marks, func(m string) bool { return m == mark })
					if len(n.Marks) == 0 {
						n.MarkStyle, n.MarkColor = "", ""
					}
				} else {
					n.MarkStyle, n.MarkColor = action, color
				}
				if len(n.Marks) == 0 && strings.TrimSpace(n.Body) == "" && strings.TrimSpace(n.Thoughts) == "" && n.Scope == "selection" && n.Answer == "" {
					saved = match
					err = store.DeleteItem(ctx, key, readingstate.Note, match)
				} else {
					saved, err = store.SaveNote(ctx, key, match, n)
				}
			}
		}
		r.a.post(func() {
			r.notes.marking = false
			if r.closed || r.closing || r.positionKey() != key {
				return
			}
			if err != nil {
				r.markError(locales.ReadingMarkFailed())
				r.refreshNotes()
				return
			}
			if action != "clear" {
				r.rememberMarkColor(action, color)
			}
			r.markChanged(saved, n)
		})
	})
}
