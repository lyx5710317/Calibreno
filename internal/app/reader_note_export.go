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
var noteEscaper = strings.NewReplacer("\\\\", "\\\\\\\\", "&", "&amp;", "<", "&lt;", ">", "&gt;", "[", "\\[", "]", "\\]", "!", "\\!")

func noteMarkdown(title string, n readingstate.NoteData) string {
	var text strings.Builder

	fmt.Fprintln(&text, "## "+noteEscaper.Replace(strings.Join(strings.Fields(title), " ")))
	for _, src := range n.Sources {
		quote := src.Quote
		if quote == "" {
			quote = src.Text
		}
		if src.Chapter != "" {
			fmt.Fprintln(&text, "\n"+noteEscaper.Replace(src.Chapter))
		}
		fmt.Fprintln(&text, "\n> "+strings.ReplaceAll(noteEscaper.Replace(quote), "\n", "\n> "))
	}
	for _, line := range []string{n.Body, n.Thoughts} {
		if line != "" {
			fmt.Fprintln(&text, "\n"+noteEscaper.Replace(line))
		}
	}
	return text.String()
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
	fmt.Fprintln(w, "# "+noteEscaper.Replace(strings.Join(strings.Fields(title), " ")))
	for _, row := range rows {
		var data readingstate.NoteData
		data, err = load(row.Item)
		if err != nil {
			break
		}
		if _, err = fmt.Fprintln(w, "\n"+noteMarkdown(row.Title, data)); err != nil {
			break
		}
	}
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
	if len(rows) == 0 {
		return
	}
	n.exporting = true
	key, store, title := r.positionKey(), r.a.readers.store, r.book.Title
	opts := mygo.SaveDialogOptions{Parent: r.win, Title: locales.ReadingExportNotes(), DefaultPath: "Calibreno-" + time.Now().Format("20060102-150405") + ".md", Filters: []mygo.FileFilter{{Name: "Markdown", Extensions: []string{"md"}}}}
	r.a.run(func() {
		path, err := mygo.Dialog.Save(opts)
		if err == nil && path != "" {
			err = writeNotesFile(path, title, rows, func(item readingstate.Item) (readingstate.NoteData, error) {
				raw, e := store.LoadItem(context.Background(), key, readingstate.Note, item)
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
