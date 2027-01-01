package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	writeNoteContent(&text, n, "", false)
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
	if filepath.Ext(path) == "" {
		path += ".md"
	}
	if !strings.EqualFold(filepath.Ext(path), ".md") || len(rows) == 0 {
		return readingstate.ErrInvalidNote
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	fmt.Fprintln(w, "# "+noteHeading(title))
	err = writeNoteReport(w, rows, load)
	if err = errors.Join(err, w.Flush(), f.Close()); err != nil {
		_ = os.Remove(path)
	}
	return err
}

func (r *bookReader) exportReaderNotes() {
	n := &r.notes
	if n.exporting || r.closed || r.closing {
		return
	}
	rows := n.matches()
	if n.older {
		rows = n.oldRows
	}
	if len(rows) == 0 {
		return
	}
	n.exporting = true
	key, store, title := r.positionKey(), r.a.readers.store, r.book.Title
	source := key
	if n.older {
		if n.oldIndex >= len(n.previous) {
			n.exporting = false
			return
		}
		source = n.previous[n.oldIndex]
	}
	opts := mygo.SaveDialogOptions{Parent: r.win, Title: locales.ReadingExportNotes(), DefaultPath: "Calibreno-" + time.Now().Format("20060102-150405") + ".md", Filters: []mygo.FileFilter{{Name: "Markdown", Extensions: []string{"md"}}}}
	r.a.run(func() {
		path, err := mygo.Dialog.Save(opts)
		if err == nil && path != "" {
			err = writeNotesFile(path, title, rows, func(item readingstate.Item) (readingstate.NoteData, error) {
				raw, e := store.LoadItem(context.Background(), source, readingstate.Note, item)
				if e != nil {
					return readingstate.NoteData{}, e
				}
				return decodeLocalNote(raw, item.Updated)
			})
		}
		r.a.post(func() {
			n.exporting = false
			if r.closed || r.closing || r.positionKey() != key || r.tools.panel != sectionNotes {
				return
			}
			if err != nil {
				r.tools.message, r.tools.bad = locales.ClipsExportError(), true
			} else if path != "" {
				r.tools.message, r.tools.bad = locales.ReadingNotesSaved(), false
			}
		})
	})
}
