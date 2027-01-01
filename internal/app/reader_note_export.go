package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingstate"
	"github.com/egoist/mygo"
)

// Export excerpts and the reader's own text, without internal IDs, file paths,
// precise locations or service metadata. Escape embedded markup in book text.
var noteEscaper = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\\", "\\\\", "&", "&amp;", "<", "&lt;", ">", "&gt;", "[", "\\[", "]", "\\]", "!", "\\!")

func noteHeading(s string) string {
	return noteEscaper.Replace(strings.Join(strings.Fields(s), " "))
}

func noteMarkdown(title string, n readingstate.NoteData) string {
	var text strings.Builder

	fmt.Fprintln(&text, "## "+noteHeading(title))
	if n.Chapter != "" {
		fmt.Fprintln(&text, "\n"+noteHeading(n.Chapter))
	}
	if len(n.Marks) != 0 {
		fmt.Fprintln(&text, "\n**"+reportNoteLabel(n)+"**")
	}
	writeNoteContent(&text, n, n.Chapter, false)
	return text.String()
}

func writeNoteContent(text *strings.Builder, n readingstate.NoteData, chapter string, report bool) {
	for _, src := range n.Sources {
		quote := src.Quote
		if quote == "" {
			quote = src.Text
		}
		if src.Chapter != "" && src.Chapter != chapter {
			fmt.Fprintln(text, "\n"+noteHeading(src.Chapter))
		}
		fmt.Fprintln(text, "\n> "+strings.ReplaceAll(noteEscaper.Replace(quote), "\n", "\n> "))
	}
	// An intentionally cleared or edited copy must never resurrect the
	// original model response in an export.
	if n.Body != "" {
		fmt.Fprintln(text, "\n"+noteEscaper.Replace(n.Body))
	}
	if n.Thoughts != "" {
		if report {
			fmt.Fprintln(text, "\n**"+locales.ReadingThoughts()+"**")
		}
		fmt.Fprintln(text, "\n"+noteEscaper.Replace(n.Thoughts))
	}
}

func writeNotesFile(path, title string, rows []readingstate.NoteIndex, load func(readingstate.Item) (readingstate.NoteData, error)) error {
	return writeReadingFile(path, title, rows, nil, load)
}

func writeReadingFile(path, title string, rows []readingstate.NoteIndex, bookmarks []readingstate.Bookmark, load func(readingstate.Item) (readingstate.NoteData, error)) error {
	if filepath.Ext(path) == "" {
		path += ".md"
	}
	if !strings.EqualFold(filepath.Ext(path), ".md") || len(rows) == 0 && len(bookmarks) == 0 {
		return readingstate.ErrInvalidNote
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	fmt.Fprintln(w, "# "+noteHeading(title))
	if len(rows) > 0 {
		err = writeNoteReport(w, rows, load)
	}
	if err == nil && len(bookmarks) > 0 {
		fmt.Fprintln(w, "\n## "+locales.ReadingBookmarks())
		for i, b := range bookmarks {
			heading := progressLabel(b.Fraction)
			if chapter := noteHeading(b.Chapter); chapter != "" {
				heading = chapter + " · " + heading
			}
			fmt.Fprintf(w, "\n### %d. %s\n", i+1, heading)
			if b.Excerpt != "" {
				fmt.Fprintln(w, "\n> "+strings.ReplaceAll(noteEscaper.Replace(b.Excerpt), "\n", "\n> "))
			}
		}
	}
	if err = errors.Join(err, w.Flush(), f.Close()); err != nil {
		_ = os.Remove(path)
	}
	return err
}

type readingExport struct {
	source    readingstate.Key
	toc       []readerChapter
	notes     []readingstate.NoteIndex
	bookmarks []readingstate.Bookmark
	all       bool
}

var errEmptyReadingExport = errors.New("no records in this edition")

func (e readingExport) save(ctx context.Context, store *readingstate.Store, path, title string) error {
	// Query the exact edition on the worker. The other sidebar tab may
	// never have been opened, or may still have a search filter applied.
	if e.all {
		var err error
		e.notes, err = store.NoteIndex(ctx, e.source)
		if err != nil {
			return err
		}
		paths := chapterPaths(e.toc)
		for i := range e.notes {
			if chapter := paths[e.notes[i].ChapterHref]; chapter != "" {
				e.notes[i].Chapter = chapter
			}
		}
		e.bookmarks, err = store.Bookmarks(ctx, e.source)
		if err != nil {
			return err
		}
	}
	if len(e.notes) == 0 && len(e.bookmarks) == 0 {
		return errEmptyReadingExport
	}
	return writeReadingFile(path, title, e.notes, e.bookmarks, func(item readingstate.Item) (readingstate.NoteData, error) {
		raw, err := store.LoadItem(ctx, e.source, readingstate.Note, item)
		if err != nil {
			return readingstate.NoteData{}, err
		}
		return decodeLocalNote(raw, item.Updated)
	})
}

// This separate action is also used by the read-only previous edition view.
func (r *bookReader) exportReaderNotes() {
	n := &r.notes
	if n.older {
		if n.oldIndex < 0 || n.oldIndex >= len(n.previous) {
			return
		}
		r.exportReading(readingExport{source: n.previous[n.oldIndex], notes: slices.Clone(n.oldRows)}, locales.ReadingExportNotes())
		return
	}
	r.exportReading(readingExport{source: r.positionKey(), notes: n.matches()}, locales.ReadingExportMatchingNotes())
}

func (r *bookReader) exportReading(data readingExport, label string) {
	n := &r.notes
	store := r.a.readers.store
	if n.exporting || r.closed || r.closing || store == nil || !data.all && len(data.notes) == 0 && len(data.bookmarks) == 0 {
		return
	}
	if data.all {
		data.toc = slices.Clone(r.state.TOC)
	}
	n.exporting = true
	key, title, panel, generation := r.positionKey(), r.book.Title, r.tools.panel, r.tools.generation
	opts := mygo.SaveDialogOptions{Parent: r.win, Title: label, DefaultPath: "Calibreno-" + time.Now().Format("20060102-150405") + ".md", Filters: []mygo.FileFilter{{Name: "Markdown", Extensions: []string{"md"}}}}
	r.a.run(func() {
		path, err := mygo.Dialog.Save(opts)
		if err == nil && path != "" {
			err = data.save(context.Background(), store, path, title)
		}
		r.a.post(func() {
			n.exporting = false
			if r.closed || r.closing || r.positionKey() != key || r.tools.panel != panel || r.tools.generation != generation {
				return
			}
			switch {
			case errors.Is(err, errEmptyReadingExport):
				r.tools.message, r.tools.bad = locales.ReadingRecordsEmpty(), false
			case err != nil:
				r.tools.message, r.tools.bad = locales.ClipsExportError(), true
			case path != "":
				r.tools.message, r.tools.bad = locales.ReadingRecordsSaved(), false
				if !data.all && panel == sectionNotes {
					r.tools.message = locales.ReadingNotesSaved()
				}
			}
		})
	})
}
