package app

import (
	"path/filepath"
	"testing"

	"dalibre/internal/calibre"
)

func TestBookRatingUsesLatestClick(t *testing.T) {
	a := newTestApp(t)
	book := a.books[0]
	var work []func()
	a.run = func(fn func()) { work = append(work, fn) }
	next := func() {
		t.Helper()
		if len(work) != 1 {
			t.Fatalf("background jobs = %d, want 1", len(work))
		}
		fn := work[0]
		work = work[1:]
		fn()
	}

	a.rateBook(book, 2)
	a.rateBook(book, 4)
	a.rateBook(book, 0)
	if got := a.bookRating(book); got != 0 {
		t.Fatalf("preview rating = %d, want 0", got)
	}
	next() // First write finishes and queues the most recent choice.
	next() // Second write finishes and queues the library refresh.
	next()
	if got := a.byID[book.ID].Rating; got != 0 {
		t.Fatalf("saved rating = %d, want 0", got)
	}
	if len(a.ratingChanges) != 0 || len(work) != 0 {
		t.Fatal("rating change remains pending after the library refresh")
	}
}

func TestBookRatingRestoredAfterSaveFails(t *testing.T) {
	a := newTestApp(t)
	book := a.books[0]
	readOnly, err := calibre.OpenReadOnly(a.lib.Root)
	if err != nil {
		t.Fatal(err)
	}
	a.lib.Close()
	a.lib = readOnly

	a.rateBook(book, 2)
	if rating := a.bookRating(book); rating != book.Rating {
		t.Fatalf("rating after failed write = %d, want %d", rating, book.Rating)
	}
	if len(a.ratingChanges) != 0 || len(a.toasts) != 1 || !a.toasts[0].error {
		t.Fatal("failed rating write did not clear the preview and report the error")
	}
}

func TestOpenLibraryWaitsForBookRatings(t *testing.T) {
	for _, tc := range []struct {
		name     string
		readOnly bool
	}{
		{name: "latest rating saved"},
		{name: "failed save releases switch", readOnly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestApp(t)
			book, oldRoot := a.books[0], a.lib.Root
			if tc.readOnly {
				readOnly, err := calibre.OpenReadOnly(oldRoot)
				if err != nil {
					t.Fatal(err)
				}
				a.lib.Close()
				a.lib = readOnly
			}
			newRoot := filepath.Join(t.TempDir(), "Other Library")
			other, err := calibre.Create(newRoot)
			if err != nil {
				t.Fatal(err)
			}
			other.Close()

			var work []func()
			a.run = func(fn func()) { work = append(work, fn) }
			a.rateBook(book, 2)
			a.rateBook(book, 4)
			a.openLibrary(newRoot)
			if len(work) != 1 || !a.loading || a.lib.Root != oldRoot {
				t.Fatal("library did not wait for the first rating write")
			}
			work[0]()
			if len(work) != 2 || a.lib.Root != oldRoot {
				t.Fatal("library did not wait for the latest rating write")
			}
			work[1]()
			if len(work) < 3 {
				t.Fatal("no library open queued after ratings settled")
			}
			// The library can finish opening even if the old refresh is still queued.
			work[len(work)-1]()
			if a.loading || a.lib.Root != newRoot || len(a.ratingChanges) != 0 {
				t.Fatal("new library did not open independently of the old refresh")
			}
			if !tc.readOnly {
				work[2]()
			}
			old, err := calibre.OpenReadOnly(oldRoot)
			if err != nil {
				t.Fatal(err)
			}
			defer old.Close()
			saved, err := old.Book(book.ID)
			if err != nil {
				t.Fatal(err)
			}
			want := 4
			if tc.readOnly {
				want = book.Rating
				if len(a.toasts) != 1 || !a.toasts[0].error {
					t.Fatal("failed rating write was not reported")
				}
			}
			if saved.Rating != want {
				t.Fatalf("old library's rating = %d, want %d", saved.Rating, want)
			}
		})
	}
}

func TestBookRatingWaitsForFreshSnapshot(t *testing.T) {
	a := newTestApp(t)
	book := a.books[0]
	var posts []func()
	a.post = func(fn func()) { posts = append(posts, fn) }

	a.reload(nil) // Snapshot begins before the first rating is saved.
	a.rateBook(book, 2)
	posts[1]() // Save result queues a fresh read.
	posts[0]()
	if got := a.bookRating(a.byID[book.ID]); got != 2 {
		t.Fatalf("earlier snapshot cleared the preview: got %d, want 2", got)
	}
	a.rateBook(book, 4)
	posts[2]() // Refresh contains 2 but the latest write is already in flight.
	if got := a.bookRating(a.byID[book.ID]); got != 4 {
		t.Fatalf("finished snapshot cleared the latest preview: got %d, want 4", got)
	}
	posts[3]() // Latest save triggers its own fresh read.
	posts[4]()
	if got := a.byID[book.ID].Rating; got != 4 || len(a.ratingChanges) != 0 {
		t.Fatalf("rating = %d, pending = %d; want 4 with no pending preview", got, len(a.ratingChanges))
	}
}
