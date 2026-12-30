package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

const sectionBookmarks settingsSection = -2

type readerBookmarks struct {
	menu                 readerListMenu
	query                string
	items                []readingstate.Bookmark
	busy, recent, failed bool
	invalid              string
	undo                 *readingstate.Bookmark
	scroll               ui.ScrollState
}

func (r *bookReader) chapterLabel() string {
	for _, entry := range r.state.TOC {
		if entry.Href != "" && entry.Href == r.state.ActiveHref {
			return entry.Label
		}
	}
	return ""
}

func progressLabel(fraction float64) string { return fmt.Sprintf("%.0f%%", 100*fraction) }

func (r *bookReader) locationLabel() string {
	label := r.chapterLabel()
	if p := r.state.Progress; p != nil {
		if label != "" {
			label += " · "
		}
		label += progressLabel(*p)
	}
	return label
}

func (r *bookReader) currentBookmark() (readingstate.Bookmark, bool) {
	for _, item := range r.bookmarks.items {
		if item.Locator == r.state.Locator {
			return item, true
		}
	}
	return readingstate.Bookmark{}, false
}

func (r *bookReader) canBookmark() bool {
	return !r.closed && !r.closing && !r.bookmarks.busy && r.session != nil && r.state.Progress != nil && readingtext.ValidLocator(r.state.Locator)
}

func (r *bookReader) toggleBookmark() {
	if !r.canBookmark() {
		return
	}
	if item, ok := r.currentBookmark(); ok {
		r.changeBookmark(item, true)
		return
	}
	b := readingstate.Bookmark{Position: readingstate.Position{Locator: r.state.Locator, Fraction: *r.state.Progress}, Chapter: r.chapterLabel()}
	r.changeBookmark(b, false)
}

func (r *bookReader) loadBookmarks() { r.changeBookmark(readingstate.Bookmark{}, false) }

// Resolve a short label only on explicit add. A page turn during the
// capture must not associate the new page's text with the old locator.
func (r *bookReader) changeBookmark(b readingstate.Bookmark, remove bool) {
	list := &r.bookmarks
	store, key, eval := r.a.readers.store, r.positionKey(), r.evaluate
	if list.busy || store == nil || r.session == nil || r.closed || r.closing {
		return
	}
	list.busy = true
	r.a.run(func() {
		ctx := context.Background()
		var err error
		switch {
		case remove:
			err = store.RemoveBookmark(ctx, key, b)
		case b.Locator != "":
			if b.Created == 0 && eval != nil {
				loc, _ := json.Marshal(b.Locator)
				short, cancel := context.WithTimeout(ctx, time.Second)
				value, _ := eval(short, "globalThis.calibrenoReader?.bookmarkExcerpt("+string(loc)+")")
				cancel()
				if s, ok := value.(string); ok {
					b.Excerpt = shortReadingTitle(strings.TrimSpace(s))
				}
			}
			err = store.AddBookmark(ctx, key, b)
		}
		items, loadErr := store.Bookmarks(ctx, key)
		r.a.post(func() {
			if r.closed || r.closing || r.positionKey() != key {
				return
			}
			list.busy = false
			list.failed = err != nil || loadErr != nil
			if loadErr == nil {
				list.items = items
			}
			if err == nil && b.Locator != "" {
				list.undo = nil
				if remove {
					list.undo = &b
				}
				if b.Locator == list.invalid {
					r.clearBookmarkError()
				}
			}
			if r.win != nil {
				r.win.Invalidate()
			}
		})
	})
}

func (r *bookReader) clearBookmarkError() {
	r.bookmarks.invalid = ""
	r.action("dismissBookmarkError()")
}

func (r *bookReader) visitBookmark(b readingstate.Bookmark, approximate bool) {
	// The approximation prompt belongs only to the failed bookmark.
	// Locally rejected locators never reach the WebView.
	if r.bookmarks.invalid != b.Locator {
		r.bookmarks.invalid = ""
	}
	if !readingtext.ValidLocator(b.Locator) && !approximate {
		r.bookmarks.invalid = b.Locator
		return
	}
	arg, _ := json.Marshal(b.Locator)
	fraction := "null"
	if approximate {
		fraction = fmt.Sprint(b.Fraction)
		r.clearBookmarkError()
	}
	r.action("visitBookmark(" + string(arg) + "," + fraction + ")")
}
