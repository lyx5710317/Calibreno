package readingstate

import (
	"database/sql"
	"errors"
	"testing"
)

func TestBookmarkIdentityOrderAndReopen(t *testing.T) {
	ctx, root := t.Context(), t.TempDir()
	store := NewStore(root)
	k := Key{"library", 7, "epub", "revision"}
	first := Bookmark{Position: Position{"epubcfi(/6/2)", .2}, Chapter: "One", Excerpt: "Hello"}
	next := Bookmark{Position: Position{"epubcfi(/6/4)", .6}, Chapter: "Two", Created: 3}
	if err := store.Save(k, Position{"epubcfi(/6/6)", .8}); err != nil {
		t.Fatal(err)
	}
	for _, b := range []Bookmark{next, first, next} {
		if err := store.AddBookmark(ctx, k, b); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.AddBookmark(ctx, k, Bookmark{Position: Position{"", .5}}); err == nil {
		t.Fatal("accepted missing locator")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = NewStore(root)
	defer store.Close()
	for _, other := range []Key{{"library", 7, "epub", "new"}, {"library", 7, "txt", "revision"}, {"library", 8, "epub", "revision"}, {"other", 7, "epub", "revision"}} {
		if rows, err := store.Bookmarks(ctx, other); err != nil || len(rows) != 0 {
			t.Fatal("crossed book boundary", rows, err)
		}
	}
	k.Format = "EPUB"
	items, err := store.Bookmarks(ctx, k)
	if err != nil || len(items) != 2 || items[0].Locator != first.Locator || items[0].Created == 0 || items[1] != next {
		t.Fatal(items, err)
	}
	if err := store.RemoveBookmark(ctx, k, first); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("stale delete", err)
	}
	if err := store.RemoveBookmark(ctx, k, items[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.AddBookmark(ctx, k, items[0]); err != nil {
		t.Fatal(err)
	}
	if pos, ok, err := store.Load(k); err != nil || !ok || pos.Fraction != .8 {
		t.Fatal("changed resume point", pos, ok, err)
	}
}
