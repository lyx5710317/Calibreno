package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

func (r *bookReader) loadPreviousNotes(i int) {
	n := &r.notes
	if i < 0 || i >= len(n.previous) || r.tools.cancel != nil {
		return
	}
	key, store := n.previous[i], r.a.readers.store
	job := r.startTool()
	r.a.run(func() {
		rows, err := store.NoteIndex(job.ctx, key)
		job.post(true, func(t *readerTools) {
			if err != nil || i >= len(n.previous) || n.previous[i] != key {
				t.message, t.bad = locales.ReadingStorageError(), true
				return
			}
			n.older, n.oldIndex, n.oldRows, n.oldOpen = true, i, rows, nil
		})
	})
}

func (r *bookReader) inspectPrevious(item readingstate.Item) {
	n := &r.notes
	key, store := n.previous[n.oldIndex], r.a.readers.store
	job := r.startTool()
	r.a.run(func() {
		raw, err := store.LoadItem(job.ctx, key, readingstate.Note, item)
		data, decodeErr := decodeLocalNote(raw, item.Updated)
		job.post(true, func(t *readerTools) {
			if err != nil || decodeErr != nil {
				t.message, t.bad = locales.ReadingInvalidNote(), true
				return
			}
			n.oldOpen = &bookNote{item: item, key: key, data: data}
		})
	})
}

// Old anchors are intentionally never offered for navigation. A reader can
// attach a previous note to a fresh selection and review it before saving.
func (r *bookReader) previousNotesPanel(c *ui.Context) {
	n := &r.notes
	if n.oldIndex >= len(n.previous) {
		n.older = false
		return
	}
	ui.Row(c).Padding(8, 16).Gap(6).AlignItems(ui.Center).Children(func() {
		widgets.IconButton(c, icons.ChevronLeft, locales.ReadingBack(), false).OnClick(func() {
			if n.oldOpen != nil {
				n.oldOpen = nil
			} else {
				n.older = false
				r.tools.message, r.tools.bad = "", false
				n.oldRows = nil
			}
		})
		ui.Text(c, fmt.Sprintf("%s  %d", locales.ReaderOldNotes(), len(n.oldRows))).Grow(1).SingleLine().FontWeight(600)
		widgets.IconButton(c, icons.Download, locales.ReadingExportNotes(), false).Disabled(n.exporting || len(n.oldRows) == 0).OnClick(r.exportReaderNotes)
	})
	if r.tools.message != "" {
		ui.Column(c).Padding(4, 16).Children(func() { serviceMessage(c, r.tools.message, r.tools.bad) })
	}
	ui.Scroll(c.Key("older")).Grow(1).MinHeight(0).Padding(16).Gap(8).AlignItems(ui.Stretch).Children(func() {
		if b := n.oldOpen; b != nil {
			ui.Text(c, b.item.Title).FontWeight(600)
			for _, f := range b.data.Sources {
				ui.Text(c, f.Text).Selectable().TextColor(pal().TextSecondary)
			}
			for _, text := range []string{b.data.Body, b.data.Thoughts} {
				if text != "" {
					ui.Text(c, text).Selectable()
				}
			}
			if d := n.draft; d != nil && canReattach(b.data) && d.item.ID == "" && d.data.Body == "" && d.data.Thoughts == "" && len(d.data.Sources) == 1 {
				widgets.Button(c, widgets.Secondary, icons.Refresh, locales.ReaderRelink()).OnClick(func() {
					d.item.Title = b.item.Title
					d.data.Body, d.data.Thoughts = b.data.Body, b.data.Thoughts
					if len(b.data.Marks) > 0 && d.data.Sources[0].Range != "" {
						d.checked = []bool{true}
						d.data.MarkColor, d.data.MarkStyle = b.data.MarkColor, b.data.MarkStyle
					}
					n.older, n.oldOpen = false, nil
				})
			}
			return
		}
		if len(n.previous) > 1 {
			labels := make([]string, len(n.previous))
			for i, k := range n.previous {
				labels[i] = fmt.Sprintf("%d · %.10s", i+1, k.Fingerprint)
			}
			choice := labels[n.oldIndex]
			if ui.Select(c, &choice, labels).Label(locales.ReaderOldNotes()).Changed() {
				r.loadPreviousNotes(slices.Index(labels, choice))
			}
		}
		ui.Text(c, locales.ReaderOldHelp()).FontSize(12).TextColor(pal().TextSecondary)
		if n.draft == nil {
			widgets.ButtonSized(c, widgets.Secondary, icons.Refresh, locales.ReaderRelink(), theme.ControlS).Disabled(r.evaluate == nil || r.state.FixedLayout || len(n.oldRows) == 0).OnClick(r.recoverPreviousNotes)
		}
		for _, row := range n.oldRows {
			widgets.Button(c.Key(row.ID), widgets.Ghost, nil, row.Title).Justify(ui.Start).OnClick(func() { r.inspectPrevious(row.Item) })
		}
	})
}

func canReattach(d readingstate.NoteData) bool {
	return d.Scope == "selection" && len(d.Sources) == 1 && d.Answer == "" && !d.Edited && !d.Summary
}

func (r *bookReader) recoverPreviousNotes() {
	n := &r.notes
	key, store, eval, rows := n.previous[n.oldIndex], r.a.readers.store, r.evaluate, n.oldRows
	job := r.startTool()
	r.a.run(func() {
		ctx, cancel := context.WithTimeout(job.ctx, 2*time.Minute)
		defer cancel()
		count, err := recoverAnnotations(ctx, store, eval, key, job.sessionKey, rows)
		job.post(true, func(t *readerTools) {
			r.refreshNotes()
			if err != nil {
				t.message, t.bad = locales.ReadingStorageError(), true
				return
			}
			t.message = fmt.Sprintf("%s %d · %s %d", locales.ReaderLinked(), count, locales.ReaderUnlinked(), len(rows)-count)
		})
	})
}

func recoverAnnotations(ctx context.Context, store *readingstate.Store, eval readingtext.Evaluate, old, current readingstate.Key, rows []readingstate.NoteIndex) (int, error) {
	expected := current
	expected.Fingerprint = old.Fingerprint
	if old != expected || old == current {
		return 0, readingstate.ErrInvalidNote
	}
	if err := store.Snapshot(ctx, "migration", time.Now()); err != nil {
		return 0, err
	}
	added := 0
	existing, err := store.NoteIndex(ctx, current)
	if err != nil {
		return 0, err
	}
	used := map[string]bool{}
	for _, v := range existing {
		for _, span := range v.Marks {
			used[span] = true
		}
	}
	for len(rows) > 0 {
		var candidates []bookNote
		var terms []readingtext.Quote
		seen := map[string]bool{}
		for len(rows) > 0 && len(terms) < readingtext.MaxQuotes {
			row := rows[0]
			rows = rows[1:]
			raw, err := store.LoadItem(ctx, old, readingstate.Note, row.Item)
			if err != nil {
				return added, err
			}
			data, err := decodeLocalNote(raw, row.Updated)
			if err != nil || !canReattach(data) {
				continue
			}
			q := readingtext.Quote{Text: data.Sources[0].Text}
			if s := q.Key(); s == "" || seen[s] {
				continue
			} else {
				seen[s] = true
			}
			candidates = append(candidates, bookNote{item: row.Item, data: data})
			terms = append(terms, q)
		}
		if len(terms) == 0 {
			continue
		}
		matches, err := readingtext.MatchQuotes(ctx, eval, terms)
		if err != nil {
			return added, err
		}
		for i, b := range candidates {
			f, ok := matches[i]
			if !ok || used[f.Range] {
				continue
			}
			d := b.data
			wasMarked := slices.Contains(d.Marks, d.Sources[0].Range)
			d.Sources, d.ChapterHref, d.Marks = []readingtext.Fragment{f}, "", nil
			if wasMarked {
				d.Marks = []string{f.Range}
			}
			_, err = store.SaveNote(ctx, current, readingstate.Item{Title: b.item.Title}, d)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return added, err
			}
			used[f.Range] = true
			added++
		}
	}
	return added, nil
}
