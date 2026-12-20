package readingstate

import (
	"database/sql"
	"path/filepath"
	"sync"
	"testing"
)

func TestStoreRestoresExactRevision(t *testing.T) {
	root := filepath.Join(t.TempDir(), "阅读 #1 %")
	key := Key{Library: "library-a", BookID: 42, Format: " epub ", Fingerprint: "original"}
	position := Position{Locator: "epubcfi(/6/2!/4/2/1:20)", Fraction: 0.25}
	store := NewStore(root)
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Save(key, position); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := NewStore(root)
	t.Cleanup(func() { _ = reopened.Close() })
	key.Format = "EPUB"
	got, found, err := reopened.Load(key)
	if err != nil || !found || got != position {
		t.Fatalf("reopened position = %+v, found = %t, err = %v", got, found, err)
	}

	newRevision := key
	newRevision.Fingerprint = "replacement"
	for _, other := range []Key{
		newRevision,
		{Library: "library-b", BookID: key.BookID, Format: key.Format, Fingerprint: key.Fingerprint},
		{Library: key.Library, BookID: key.BookID + 1, Format: key.Format, Fingerprint: key.Fingerprint},
		{Library: key.Library, BookID: key.BookID, Format: "MOBI", Fingerprint: key.Fingerprint},
	} {
		if _, found, err := reopened.Load(other); err != nil || found {
			t.Errorf("position leaked into %+v: found = %t, err = %v", other, found, err)
		}
	}
	newPosition := Position{Locator: "epubcfi(/6/4!/4/2/1:6)", Fraction: 0.5}
	if err := reopened.Save(newRevision, newPosition); err != nil {
		t.Fatal(err)
	}
	// A window open on the original file can still save after replacement.
	if err := reopened.Save(key, Position{Fraction: 0.75}); err != nil {
		t.Fatal(err)
	}
	got, found, err = reopened.Load(newRevision)
	if err != nil || !found || got != newPosition {
		t.Fatalf("replacement position = %+v, found = %t, err = %v", got, found, err)
	}
}

func TestReadingSchemaRollbackAndRetry(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	// The last schema statement cannot create its index.
	if _, err := db.Exec("CREATE TABLE assistant_recent (id TEXT)"); err != nil {
		t.Fatal(err)
	}
	if initializeReadingStore(db) == nil {
		t.Fatal("accepted conflicting schema")
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM sqlite_schema WHERE name IN ('reading_positions','assistant_items')").Scan(&count); err != nil || count != 0 {
		t.Fatal("partial schema survived rollback", count, err)
	}
	if _, err := db.Exec("DROP TABLE assistant_recent"); err != nil {
		t.Fatal(err)
	}
	if err := initializeReadingStore(db); err != nil {
		t.Fatal(err)
	}
}

func TestStoreConcurrentWriters(t *testing.T) {
	root := t.TempDir()
	first := NewStore(root)
	second := NewStore(root)
	t.Cleanup(func() { _ = first.Close() })
	t.Cleanup(func() { _ = second.Close() })
	var writes sync.WaitGroup
	for i := range 12 {
		writes.Go(func() {
			store := first
			if i%2 == 0 {
				store = second
			}
			key := Key{Library: "library", BookID: int64(i + 1), Format: "MOBI", Fingerprint: "revision"}
			if err := store.Save(key, Position{Fraction: 0.5}); err != nil {
				t.Errorf("save book %d: %v", key.BookID, err)
			}
		})
	}
	writes.Wait()
	for i := range 12 {
		key := Key{Library: "library", BookID: int64(i + 1), Format: "MOBI", Fingerprint: "revision"}
		position, found, err := first.Load(key)
		if err != nil || !found || position.Fraction != 0.5 {
			t.Errorf("load book %d = %+v, found = %t, err = %v", key.BookID, position, found, err)
		}
	}
}
