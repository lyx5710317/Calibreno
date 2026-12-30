package app

import (
	"fmt"
	"strings"
	"testing"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readerhost"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

func TestReaderInvalidLocationRetry(t *testing.T) {
	r := serviceReader(t, newTestApp(t))
	r.toggleTools(sectionBookmarks)
	stale := readingstate.Bookmark{Position: readingstate.Position{Locator: "expired", Fraction: 0.45}}
	valid := readingstate.Bookmark{Position: readingstate.Position{Locator: "epubcfi(/6/4)", Fraction: 0.7}}
	r.visitBookmark(stale, false)
	if len(r.commands) != 0 || r.bookmarks.invalid != stale.Locator {
		t.Fatal("invalid bookmark moved the reader without confirmation")
	}
	r.visitBookmark(valid, false)
	if r.bookmarks.invalid != "" || len(r.commands) != 1 || !strings.Contains(<-r.commands, `visitBookmark("epubcfi(/6/4)",null)`) {
		t.Fatal("second bookmark retained the wrong approximation prompt")
	}
	r.visitBookmark(stale, false)
	r.visitBookmark(stale, true)
	if len(r.commands) != 2 || !strings.Contains(<-r.commands, "dismissBookmarkError()") || !strings.Contains(<-r.commands, `visitBookmark("expired",0.45)`) {
		t.Fatal("confirmed fallback did not use the saved fraction")
	}
	r.toggleTools(sectionAI)
	r.tools.bad, r.tools.message = true, locales.ReadingNoCitation()
	r.visitSource(valid.Locator, "")
	if r.tools.bad || r.tools.message != "" {
		t.Fatal("stale citation error persisted")
	}
	r.tools.bad, r.tools.message = true, locales.ReadingStorageError()
	r.visitSource(valid.Locator, "")
	if !r.tools.bad || r.tools.message != locales.ReadingStorageError() {
		t.Fatal("unrelated storage error was lost")
	}
}

// Exercise the same file handles and content fingerprints used by reader windows.
// Identical excerpts deliberately produce the same local note ID across scopes.
func TestReadingWorkflowRevisionIsolation(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	store := readingstate.NewStore(root)
	defer store.Close()
	source := readerhost.Source{Library: "library-a", BookID: 7, Format: "EPUB", Path: sampleEPUB(t, t.TempDir(), importSample{title: "渡口"})}
	open := func(src readerhost.Source) readingstate.Key {
		t.Helper()
		s, err := readerhost.Open(ctx, src, nil, store)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		return s.PositionKey()
	}
	base := open(source)
	revised := source
	revised.Path = sampleEPUB(t, t.TempDir(), importSample{title: "渡口（修订版）"})
	rev := open(revised)
	if rev.Fingerprint == base.Fingerprint {
		t.Fatal("different bytes share a fingerprint")
	}
	other, book, format := base, base, base
	other.Library = "library-b"
	book.BookID++
	format.Format = "mobi"
	keys := []readingstate.Key{base, other, book, rev, format}
	const loc = "epubcfi(/6/2)"
	for i, key := range keys {
		title := fmt.Sprintf("记录 %d", i)
		pos := readingstate.Position{Locator: loc, Fraction: float64(i+1) / 10}
		if err := store.Save(key, pos); err != nil {
			t.Fatal(err)
		}
		if err := store.AddBookmark(ctx, key, readingstate.Bookmark{Position: pos, Chapter: title}); err != nil {
			t.Fatal(err)
		}
		n := readingstate.NoteData{NoteVersion: 1, Sources: []readingtext.Fragment{{Text: "渡口", Locator: loc}}, Body: title}
		if _, err := store.SaveNote(ctx, key, readingstate.Item{Title: title}, n); err != nil {
			t.Fatal(err)
		}
		if _, err := store.SaveItem(ctx, key, readingstate.Conversation, readingstate.Item{Title: title}, []byte(`{"Version":2,"Turns":[{"answer":"答复 [1]","Sources":[{"Text":"渡口","Locator":"epubcfi(/6/2)"}]}]}`)); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := readingstate.NewStore(root)
	defer reopened.Close()
	keys[0].Format = " EPUB "
	for i, key := range keys {
		want := fmt.Sprintf("记录 %d", i)
		pos, found, err := reopened.Load(key)
		if err != nil || !found || pos.Fraction != float64(i+1)/10 {
			t.Fatal("wrong position", i, err)
		}
		marks, err := reopened.Bookmarks(ctx, key)
		if err != nil || len(marks) != 1 || marks[0].Chapter != want || marks[0].Position != pos {
			t.Fatal("wrong bookmark", i, err)
		}
		notes, err := reopened.NoteIndex(ctx, key)
		if err != nil || len(notes) != 1 || notes[0].Title != want {
			t.Fatal("wrong note", i, err)
		}
		chats, err := reopened.ListItems(ctx, key, readingstate.Conversation)
		if err != nil || len(chats) != 1 || chats[0].Title != want {
			t.Fatal("wrong conversation", i, err)
		}
	}
}
