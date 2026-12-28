package calibre

import (
	"context"
	"errors"
	"testing"
)

func TestMetadataPresenceMatchesDetailsAndSupportsCancellation(t *testing.T) {
	lib := newTestLibrary(t)
	book := bookForTypeTest(t, lib)
	ids := make([]int64, 901)
	for i := range ids {
		ids[i] = -int64(i + 1)
	}
	ids[900] = book.ID
	check := func() {
		t.Helper()
		got, err := lib.MetadataPresenceByID(t.Context(), ids)
		if err != nil {
			t.Fatal(err)
		}
		d, err := lib.Details(book)
		if err != nil {
			t.Fatal(err)
		}
		want := MetadataPresence{UUID: book.UUID, ISBN: d.Identifiers["isbn"] != "", Description: d.Comments != ""}
		if len(got) != 1 || got[book.ID] != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
	check()
	if _, err := lib.db.Exec("INSERT OR REPLACE INTO identifiers(book,type,val) VALUES (?, 'isbn', '123')", book.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.db.Exec("INSERT OR REPLACE INTO comments(book,text) VALUES (?, 'metadata')", book.ID); err != nil {
		t.Fatal(err)
	}
	check()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := lib.MetadataPresenceByID(ctx, ids); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled read: %v", err)
	}
}
