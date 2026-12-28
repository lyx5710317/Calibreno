package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

// This reader-only panel does not own a service or a credential.
const sectionNotes settingsSection = -1

type readerNotes struct {
	cancelIndex      context.CancelFunc
	revision         uint64
	items            []readingstate.NoteIndex
	byID             map[string]readingstate.Item
	summaries        map[string]readingstate.Item
	opened           *bookNote
	draft            *bookNote
	fromAssistant    bool
	direct           bool
	removing, filter string
}

type bookNote struct {
	key                readingstate.Key
	item               readingstate.Item
	data               readingstate.NoteData
	checked            []bool
	source             int
	original, fullText bool
}

func (n *readerNotes) editing() bool { return n.draft != nil }

func (r *bookReader) refreshNotes() {
	key, store := r.positionKey(), r.a.readers.store
	if r.session == nil || store == nil {
		return
	}
	if r.notes.cancelIndex != nil {
		r.notes.cancelIndex()
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.notes.cancelIndex = cancel
	r.notes.revision++
	version := r.notes.revision
	r.a.run(func() {
		defer cancel()
		rows, err := store.NoteIndex(ctx, key)
		r.a.post(func() {
			if r.closed || r.closing || r.notes.revision != version || r.positionKey() != key {
				return
			}
			r.notes.cancelIndex = nil
			if err != nil {
				if r.tools.panel == sectionNotes {
					r.tools.message, r.tools.bad = locales.ReadingStorageError(), true
				}
			} else {
				r.notes.items = rows
				r.notes.byID = make(map[string]readingstate.Item, len(rows))
				r.notes.summaries = make(map[string]readingstate.Item)
				var marks []string
				for _, row := range rows {
					r.notes.byID[row.ID] = row.Item
					if href := row.SummaryHref; href != "" && r.notes.summaries[href].ID == "" {
						r.notes.summaries[href] = row.Item
					}
					for _, mark := range row.Marks {
						if readingtext.ValidLocator(mark) {
							marks = append(marks, mark)
						}
					}
				}
				r.updateUnderlines(marks)
			}
			if r.win != nil {
				r.win.Invalidate()
			}
		})
	})
}

// The UI thread is the only writer. Coalesce snapshots independently of
// repeated page turns, which may have filled the navigation queue.
func (r *bookReader) updateUnderlines(marks []string) {
	if r.markUpdates == nil {
		return
	}
	if marks == nil {
		marks = []string{}
	}
	raw, _ := json.Marshal(marks)
	select {
	case <-r.markUpdates:
	default:
	}
	r.markUpdates <- "globalThis.calibrenoReader?.setNoteRanges(" + string(raw) + ")"
}

func (r *bookReader) enterNotes() bool {
	if r.notes.editing() || r.tools.cancel != nil || r.closed || r.closing || r.session == nil {
		r.tools.message, r.tools.bad = locales.ReadingNoteBusy(), true
		return false
	}
	if r.tools.panel != sectionNotes {
		r.notes.fromAssistant = r.tools.panel == sectionAI
		r.toggleTools(sectionNotes)
	}
	r.notes.opened = nil
	r.notes.direct = false
	r.notes.removing, r.notes.filter = "", ""
	r.tools.message, r.tools.bad = "", false
	return true
}

func (r *bookReader) showNotes() {
	if r.enterNotes() {
		r.refreshNotes()
	}
}

func (r *bookReader) leaveNotes() {
	if r.notes.editing() || r.tools.cancel != nil {
		return
	}
	if r.notes.fromAssistant {
		r.toggleTools(sectionAI)
	} else {
		r.hideTools()
	}
}

func (r *bookReader) noteEvent(mark string, invalid bool) {
	if invalid {
		if r.tools.panel == sectionNotes {
			r.tools.message, r.tools.bad = locales.ReadingInvalidLocation(), true
		}
		return
	}
	if !readingtext.ValidLocator(mark) {
		return
	}
	var found []readingstate.Item
	for _, row := range r.notes.items {
		if slices.Contains(row.Marks, mark) {
			found = append(found, row.Item)
		}
	}
	if len(found) == 0 || !r.enterNotes() {
		return
	}
	if len(found) == 1 {
		r.openNote(found[0])
		return
	}
	r.notes.filter = mark
}

func (r *bookReader) visitNote(locator string) {
	if !readingtext.ValidLocator(locator) {
		r.tools.message, r.tools.bad = locales.ReadingInvalidLocation(), true
		return
	}
	r.tools.message, r.tools.bad = "", false
	raw, _ := json.Marshal(locator)
	r.action("visitNote(" + string(raw) + ")")
}

func (r *bookReader) annotateSelection(id uint64) {
	if r.evaluate == nil || !r.enterNotes() {
		return
	}
	r.focusReaderControls()
	eval := r.evaluate
	job := r.startTool()
	r.a.run(func() {
		parts, err := readingtext.TakeSelection(job.ctx, eval, id)
		job.post(true, func(t *readerTools) {
			if err != nil || len(parts) == 0 {
				t.message, t.bad = locales.ReadingNoText(), true
				if errors.Is(err, readingtext.ErrTooLong) {
					t.message = locales.ReadingLimits()
				}
				return
			}
			n := readingstate.NoteData{NoteVersion: 1, Scope: "selection", ChapterHref: parts[0].Href}
			for _, p := range parts {
				n.Sources = append(n.Sources, p.Fragment)
			}
			r.newNote(n)
		})
	})
}

func (r *bookReader) newNote(data readingstate.NoteData) {
	if saved, ok := r.notes.byID[data.Identity()]; ok {
		r.notes.direct = r.notes.fromAssistant
		r.openNote(saved)
		return
	}
	title := data.Question
	if strings.TrimSpace(title) == "" {
		title = data.Sources[0].Text
		if data.Summary && data.Sources[0].Chapter != "" {
			title = data.Sources[0].Chapter
		}
	}
	b := bookNote{key: r.positionKey(), item: readingstate.Item{Title: shortReadingTitle(title)}, data: data}
	r.editNote(b)
}

func (r *bookReader) editNote(b bookNote) {
	b.checked = make([]bool, len(b.data.Sources))
	for i, src := range b.data.Sources {
		b.checked[i] = slices.Contains(b.data.Marks, src.Range)
	}
	r.notes.draft = &b
	r.tools.message, r.tools.bad = "", false
}

func (r *bookReader) cancelNote() {
	if r.tools.cancel != nil {
		return
	}
	r.notes.draft = nil
	r.tools.message, r.tools.bad = "", false
	if r.notes.opened == nil {
		r.leaveNotes()
	}
}

func (r *bookReader) openNote(item readingstate.Item) {
	if r.tools.panel != sectionNotes || r.notes.editing() || r.tools.cancel != nil {
		return
	}
	store := r.a.readers.store
	job := r.startTool()
	r.a.run(func() {
		raw, err := store.LoadItem(job.ctx, job.sessionKey, readingstate.Note, item)
		var n readingstate.NoteData
		if err == nil {
			n, err = decodeLocalNote(raw, item.Updated)
		}
		job.post(true, func(t *readerTools) {
			if err != nil {
				t.message, t.bad = noteError(err), true
				if errors.Is(err, sql.ErrNoRows) {
					r.refreshNotes()
				}
				return
			}
			r.notes.opened = &bookNote{key: job.sessionKey, item: item, data: n}
			r.notes.removing = ""
		})
	})
}

func noteError(err error) string {
	if errors.Is(err, sql.ErrNoRows) {
		return locales.ReadingNoteConflict()
	}
	if errors.Is(err, readingstate.ErrInvalidNote) {
		return locales.ReadingInvalidNote()
	}
	return locales.ReadingStorageError()
}

func (r *bookReader) saveNote() {
	d := r.notes.draft
	if d == nil || r.tools.cancel != nil || r.tools.panel != sectionNotes {
		return
	}
	if d.key != r.positionKey() || r.closing || r.closed {
		r.tools.message, r.tools.bad = locales.ReadingReviewExpired(), true
		return
	}
	n := d.data
	if n.Created == 0 {
		n.Created = time.Now().UnixNano()
	}
	n.Marks = nil
	for i, checked := range d.checked {
		if mark := n.Sources[i].Range; checked && mark != "" && !slices.Contains(n.Marks, mark) {
			n.Marks = append(n.Marks, mark)
		}
	}
	item := d.item
	item.Title = strings.TrimSpace(item.Title)
	if item.Title == "" || !n.Valid() {
		r.tools.message, r.tools.bad = locales.ReadingNoteIncomplete(), true
		return
	}
	store := r.a.readers.store
	job := r.startTool()
	r.tools.saving = true
	r.a.run(func() {
		saved, err := store.SaveNote(context.Background(), job.sessionKey, item, n)
		job.post(true, func(t *readerTools) {
			t.saving = false
			if err != nil {
				t.message, t.bad = noteError(err), true
				r.refreshNotes()
				return
			}
			r.notes.draft = nil
			if item.ID == "" && r.notes.fromAssistant {
				r.leaveNotes()
			} else {
				r.notes.opened = &bookNote{key: job.sessionKey, item: saved, data: n}
			}
			r.tools.message, r.tools.bad = locales.ReadingSaved(), false
			r.refreshNotes()
		})
	})
}

func (r *bookReader) deleteNote(item readingstate.Item) {
	if r.tools.cancel != nil || r.notes.editing() || r.tools.panel != sectionNotes || item.ID != r.notes.removing {
		return
	}
	store := r.a.readers.store
	job := r.startTool()
	r.tools.saving = true
	r.a.run(func() {
		err := store.DeleteItem(job.ctx, job.sessionKey, readingstate.Note, item)
		job.post(true, func(t *readerTools) {
			t.saving = false
			r.notes.removing = ""
			if err != nil {
				t.message, t.bad = noteError(err), true
			}
			r.refreshNotes()
		})
	})
}

func (b *bookNote) label() string {
	name := locales.ReadingScopeCount()
	if b.data.Summary {
		return locales.ReadingChapterSummary()
	}
	switch b.data.Scope {
	case "read_so_far":
		name = locales.ReadingThroughPage()
	case "whole_book":
		name = locales.ReadingAllBook()
	case "selection":
		name = locales.ReadingSelection()
	case "page":
		name = locales.ReadingPage()
	case "chapter":
		name = locales.ReadingChapter()
	case "section":
		name = locales.ReadingSection()
	case "chapter_part":
		name = locales.ReadingChapterPart()
	case "digest":
		name = locales.ReadingDigest()
	}
	if b.data.Sample {
		name += " · " + locales.ReadingSampled()
	}
	if b.data.Edited {
		name += " · " + locales.ReadingEditedSource()
	}
	if b.data.Parts > 1 {
		name += fmt.Sprintf(" %d/%d", b.data.Part, b.data.Parts)
	}
	return name
}

func shortReadingTitle(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > 48 {
		return string(runes[:47]) + "…"
	}
	return text
}
