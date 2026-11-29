package mcp

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"dalibre/internal/calibre"
)

func TestPreviewBookUpdates(t *testing.T) {
	lib := testLibrary(t)
	books, err := lib.Books()
	if err != nil {
		t.Fatal(err)
	}
	id := books[0].ID
	initialTypes := []string{"fiction", "literature"}
	if err := lib.UpdateMetadataAddingBookTypes(books[0], nil, initialTypes); err != nil {
		t.Fatal(err)
	}

	host := &testHost{lib: lib}
	server := New(host, "test", false)
	client := connect(t, server)
	patch := map[string]any{
		"title":                "  Revised  ",
		"rating":               4.6,
		"tags":                 []string{"  fantasy ", "FANTASY"},
		"add_book_type_ids":    []string{"history", "history"},
		"remove_book_type_ids": []string{"fiction", "mystery"},
	}
	args := map[string]any{"ids": []int64{id, 0, 999}, "patch": patch, "library_id": lib.UUID()}
	var preview previewUpdatesOut
	if msg := call(t, client, "preview_book_updates", args, &preview); msg != "" {
		t.Fatal(msg)
	}
	if len(preview.Books) != 1 || len(preview.Failed) != 2 ||
		preview.Failed[0].Error != "no book 0" || preview.Failed[1].ID != 999 {
		t.Fatalf("preview must report each failed book: %+v", preview)
	}
	changes := preview.Books[0].Changes
	want := []bookUpdateChange{
		{"title", books[0].Title, "Revised"},
		{"tags", []any{"Science fiction"}, []any{"Fantasy"}},
		{"rating", float64(4), float64(4.5)},
		{"book_type_ids", []any{"fiction", "literature"}, []any{"history", "literature"}},
	}
	if preview.Books[0].ID != id || !reflect.DeepEqual(changes, want) {
		t.Fatalf("preview changes = %#v, want %#v", changes, want)
	}
	if got, err := lib.Book(id); err != nil || got.Title != books[0].Title ||
		!slices.Equal(got.BookTypeIDs, initialTypes) || !got.LastModified.Equal(books[0].LastModified) || host.changed != 0 {
		t.Fatalf("preview wrote to library: %+v, %v; notifications=%d", got, err, host.changed)
	}
	args["library_id"] = "different-library"
	if msg := call(t, client, "preview_book_updates", args, nil); !strings.Contains(msg, "open library changed") {
		t.Fatalf("preview with wrong library: %q", msg)
	}
	args["library_id"] = lib.UUID()

	server.SetAllowChanges(true)
	args["ids"] = []int64{id}
	var applied updateOut
	if msg := call(t, client, "update_books", args, &applied); msg != "" {
		t.Fatal(msg)
	}
	if len(applied.Updated) != 1 || len(applied.Failed) != 0 {
		t.Fatalf("apply: %+v", applied)
	}
	book := applied.Updated[0]
	if book.Title != "Revised" || book.Rating != 4.5 || !slices.Equal(book.Tags, []string{"Fantasy"}) ||
		!slices.Equal(book.BookTypeIDs, []string{"history", "literature"}) {
		t.Fatalf("stored values differ from preview: %+v", book)
	}
	if msg := call(t, client, "preview_book_updates", args, &preview); msg != "" ||
		len(preview.Books) != 1 || len(preview.Books[0].Changes) != 0 {
		t.Fatalf("repeated preview was not empty: %+v, %q", preview, msg)
	}
}

func TestPreviewBookUpdateReportsFormattingAndAuthorSort(t *testing.T) {
	lib := testLibrary(t)
	books, err := lib.Books()
	if err != nil {
		t.Fatal(err)
	}
	book := books[0]
	author := strings.ToUpper(book.Authors[0])
	comments := "About " + book.Title
	client := connect(t, New(&testHost{lib: lib}, "test", true))
	var out previewUpdatesOut
	if msg := call(t, client, "preview_book_updates", map[string]any{
		"ids":   []int64{book.ID},
		"patch": map[string]any{"authors": []string{author}, "comments": comments},
	}, &out); msg != "" {
		t.Fatal(msg)
	}
	want := []bookUpdateChange{
		{"author_sort", book.AuthorSort, calibre.AuthorsSort([]string{author})},
		{"comments_formatting", "existing HTML markup", "generated from plain text"},
	}
	if len(out.Books) != 1 || !reflect.DeepEqual(out.Books[0].Changes, want) {
		t.Fatalf("preview = %+v, want %v", out, want)
	}
}

func TestPreviewAndApplyRejectAmbiguousIdentifiers(t *testing.T) {
	lib := testLibrary(t)
	books, err := lib.Books()
	if err != nil {
		t.Fatal(err)
	}
	book := books[0]
	client := connect(t, New(&testHost{lib: lib}, "test", true))
	for _, tool := range []string{"preview_book_updates", "update_books"} {
		if msg := call(t, client, tool, map[string]any{
			"ids": []int64{book.ID},
			"patch": map[string]any{
				"title":       "Should not be saved",
				"identifiers": map[string]string{"ISBN": "old", " isbn ": "new"},
			},
		}, nil); !strings.Contains(msg, "duplicate identifier name") {
			t.Fatalf("%s accepted ambiguous identifier keys: %q", tool, msg)
		}
	}
	got, err := lib.Book(book.ID)
	if err != nil || got.Title != book.Title {
		t.Fatalf("rejected update wrote a book: %v, %v", got, err)
	}
}

type previewSwitchHost struct {
	*testHost
	reads int
}

func (h *previewSwitchHost) Library() *calibre.Library {
	h.reads++
	if h.reads > 2 {
		return nil
	}
	return h.lib
}

func TestPreviewHonorsCancellationAndLibrarySwitch(t *testing.T) {
	lib := testLibrary(t)
	books, err := lib.Books()
	if err != nil {
		t.Fatal(err)
	}
	host := &previewSwitchHost{testHost: &testHost{lib: lib}}
	server := New(host, "test", false)
	in := updateIn{IDs: []int64{books[0].ID}, LibraryID: lib.UUID()}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := server.previewBookUpdates(ctx, nil, in); !errors.Is(err, context.Canceled) || host.reads != 0 {
		t.Fatalf("canceled preview: %v, library reads = %d", err, host.reads)
	}
	if _, out, err := server.previewBookUpdates(context.Background(), nil, in); !errors.Is(err, errReviewLibraryChanged) || len(out.Books) != 0 {
		t.Fatalf("library-switch preview = %v, %v", out, err)
	}
}

func TestRejectConflictingOrUnknownTypeRemoval(t *testing.T) {
	lib := testLibrary(t)
	books, err := lib.Books()
	if err != nil {
		t.Fatal(err)
	}
	book := books[0]
	if err := lib.UpdateMetadataAddingBookTypes(book, nil, []string{"fiction"}); err != nil {
		t.Fatal(err)
	}
	client := connect(t, New(&testHost{lib: lib}, "test", true))
	for _, tc := range []struct{ remove, reason string }{
		{"missingType", "unknown book type"},
		{"history", "both add and remove"},
	} {
		args := map[string]any{"ids": []int64{book.ID}, "patch": map[string]any{
			"title": "Should not be saved", "add_book_type_ids": []string{"history"},
			"remove_book_type_ids": []string{tc.remove},
		}}
		var plan previewUpdatesOut
		if msg := call(t, client, "preview_book_updates", args, &plan); msg != "" ||
			len(plan.Failed) != 1 || !strings.Contains(plan.Failed[0].Error, tc.reason) || len(plan.Books) != 0 {
			t.Fatalf("invalid preview %q: %+v, %q", tc.remove, plan, msg)
		}
		var out updateOut
		if msg := call(t, client, "update_books", args, &out); msg != "" ||
			len(out.Failed) != 1 || out.Failed[0].Error != plan.Failed[0].Error || len(out.Updated) != 0 {
			t.Fatalf("invalid update %q: %+v, %q", tc.remove, out, msg)
		}
	}
	got, err := lib.Book(book.ID)
	if err != nil || got.Title != book.Title || !slices.Equal(got.BookTypeIDs, []string{"fiction"}) {
		t.Fatalf("rejected update changed the book: %+v, %v", got, err)
	}
}
