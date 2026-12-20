package calibre

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func mustTrash(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func trashList(t *testing.T, l *Library, n int) []TrashItem {
	t.Helper()
	items, err := l.TrashItems()
	mustTrash(t, err)
	if len(items) != n {
		t.Fatalf("expected %d entries, got %+v", n, items)
	}
	return items
}

func TestTrashRoundTrip(t *testing.T) {
	l := newTestLibrary(t)
	id, err := l.AddBook(NewBook{File: writeTemp(t, "in.epub", "epub"), Metadata: Metadata{Title: "三体", Authors: []string{"刘慈欣", "A. B."}, Tags: []string{"科幻", "小说"}, Languages: []string{"zho", "eng"}, Publisher: "测试出版社", Series: "地球往事", Rating: 8, Comments: "test", Identifiers: map[string]string{"isbn": "1234"}}})
	mustTrash(t, err)
	mustTrash(t, l.AddFormat(id, writeTemp(t, "x.pdf", "pdf")))
	b, err := l.Book(id)
	mustTrash(t, err)
	_, err = l.db.Exec("INSERT INTO annotations(book,format,user_type,user,timestamp,annot_id,annot_type,annot_data) VALUES(?,'EPUB','local','u',1,'test','note','{}')", id)
	mustTrash(t, err)
	_, err = l.db.Exec("INSERT INTO conversion_options(book,format,data) VALUES(?,'PDF',?)", id, []byte{1, 2, 3})
	mustTrash(t, err)
	mustTrash(t, os.WriteFile(l.CoverPath(b), []byte("cover"), 0600))
	before, err := l.Details(b)
	mustTrash(t, err)
	mustTrash(t, l.TrashBooks([]int64{id}))
	item := trashList(t, l, 1)[0]
	if item.UUID != b.UUID || item.Format != "" {
		t.Fatal(item)
	}
	if _, err := os.Stat(l.Dir(b)); !os.IsNotExist(err) {
		t.Fatal("original directory still exists")
	}
	reopened, err := Open(l.Root)
	mustTrash(t, err)
	defer reopened.Close()
	mustTrash(t, reopened.RestoreTrash([]string{item.Key}))
	trashList(t, l, 0)
	got, err := l.Book(id)
	mustTrash(t, err)
	got.LastModified = b.LastModified
	if !reflect.DeepEqual(got, b) {
		t.Fatalf("got %+v want %+v", got, b)
	}
	after, err := l.Details(got)
	mustTrash(t, err)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("%+v vs %+v", before, after)
	}
	for _, file := range []string{"cover.jpg", "metadata.opf"} {
		if _, err := os.Stat(filepath.Join(l.Dir(got), file)); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	mustTrash(t, l.db.QueryRow("SELECT count(*) FROM annotations WHERE book=?", id).Scan(&count))
	if count != 1 {
		t.Fatal("lost annotation")
	}
	var bytes []byte
	mustTrash(t, l.db.QueryRow("SELECT data FROM conversion_options WHERE book=?", id).Scan(&bytes))
	if !reflect.DeepEqual(bytes, []byte{1, 2, 3}) {
		t.Fatal(bytes)
	}
}

func TestTrashConflictAndRecovery(t *testing.T) {
	l := newTestLibrary(t)
	id := addLibraryScanBook(t, l, "Title", "Author", writeTemp(t, "x.pdf", "original"))
	b, err := l.Book(id)
	mustTrash(t, err)
	d, err := l.Details(b)
	mustTrash(t, err)
	file := d.Files[0].Path
	// Simulate a crash after staging but before the database commit.
	root, err := os.OpenRoot(l.Root)
	mustTrash(t, err)
	defer root.Close()
	tx, err := l.db.Begin()
	mustTrash(t, err)
	m, err := describeTrash(tx, id, "PDF")
	mustTrash(t, err)
	mustTrash(t, m.stage(tx, root))
	mustTrash(t, tx.Rollback())
	mustTrash(t, l.RecoverTrash())
	trashList(t, l, 0)
	data, err := os.ReadFile(file)
	mustTrash(t, err)
	if string(data) != "original" {
		t.Fatal("recovery failed")
	}
	mustTrash(t, l.TrashFormat(id, "pdf"))
	item := trashList(t, l, 1)[0]
	keys := []string{item.Key}
	mustTrash(t, os.WriteFile(file, []byte("new"), 0600))
	if err := l.RestoreTrash(keys); !errors.Is(err, ErrTrashConflict) {
		t.Fatal(err)
	}
	data, err = os.ReadFile(file)
	mustTrash(t, err)
	if string(data) != "new" {
		t.Fatal("conflict overwritten")
	}
	mustTrash(t, os.Remove(file))
	mustTrash(t, l.RestoreTrash(keys))
	data, err = os.ReadFile(file)
	mustTrash(t, err)
	if string(data) != "original" {
		t.Fatal("bad restore")
	}
	mustTrash(t, l.TrashBooks([]int64{id}))
	item = trashList(t, l, 1)[0]
	_, err = l.db.Exec("INSERT INTO books(id,title,path) VALUES(?, 'new', 'Author/New')", id)
	mustTrash(t, err)
	mustTrash(t, l.RestoreTrash([]string{item.Key}))
	newBook, err := l.BookByUUID(b.UUID)
	mustTrash(t, err)
	if newBook.ID == id || newBook.Path == b.Path {
		t.Fatal("id not reassigned")
	}
}

func TestTrashDuplicateBatch(t *testing.T) {
	l := newTestLibrary(t)
	input := writeTemp(t, "same.epub", "same")
	books := map[int64]*Book{}
	for _, title := range []string{"A", "B", "C"} {
		id := addLibraryScanBook(t, l, title, "Author", input)
		b, err := l.Book(id)
		mustTrash(t, err)
		books[id] = b
	}
	report, err := l.ScanDuplicates(t.Context(), nil)
	mustTrash(t, err)
	g := report.Groups[0]
	review := DuplicateReview{g, g.BookIDs[0], books}
	for _, id := range []int64{review.Keep, g.BookIDs[2]} {
		d, err := l.Details(books[id])
		mustTrash(t, err)
		mustTrash(t, os.WriteFile(d.Files[0].Path, []byte("diff"), 0600))
		if err := l.TrashDuplicates(review); !errors.Is(err, ErrBookChanged) {
			t.Fatalf("stale scan accepted: %v", err)
		}
		trashList(t, l, 0)
		mustTrash(t, os.WriteFile(d.Files[0].Path, []byte("same"), 0600))
	}
	mustTrash(t, l.TrashDuplicates(review))
	items := trashList(t, l, 2)
	if !items[0].Duplicate || items[0].Batch != items[1].Batch {
		t.Fatal(items)
	}
	keys := []string{items[0].Key, items[1].Key}
	mustTrash(t, l.RestoreTrash(keys))
	report, err = l.ScanDuplicates(t.Context(), nil)
	mustTrash(t, err)
	if !reflect.DeepEqual(report.Groups[0], g) {
		t.Fatal(report)
	}
	mustTrash(t, l.TrashDuplicates(review))
	items = trashList(t, l, 2)
	mustTrash(t, l.PurgeTrash([]string{items[0].Key}))
	item := trashList(t, l, 1)[0]
	mustTrash(t, os.WriteFile(filepath.Join(l.Root, trashBase, item.Key, "content"), []byte("bad"), 0600))
	if err := l.RestoreTrash([]string{item.Key}); !errors.Is(err, ErrTrashInvalid) {
		t.Fatal(err)
	}
	if err := l.PurgeTrash([]string{".."}); !errors.Is(err, ErrTrashInvalid) {
		t.Fatal(err)
	}
}

func TestInterruptedRestore(t *testing.T) {
	for _, commit := range []bool{false, true} {
		for _, format := range []string{"", "EPUB"} {
			l := newTestLibrary(t)
			id := addLibraryScanBook(t, l, "Test", "Author", writeTemp(t, "sample.epub", "contents"))
			if format == "" {
				mustTrash(t, l.TrashBooks([]int64{id}))
			} else {
				mustTrash(t, l.TrashFormat(id, format))
			}
			item := trashList(t, l, 1)[0]
			root, err := os.OpenRoot(l.Root)
			mustTrash(t, err)
			m, err := readTrash(root, item.Key, l.UUID(), "item.json")
			mustTrash(t, err)
			tx, err := l.db.Begin()
			mustTrash(t, err)
			newID, dir, err := m.restoreRecord(tx)
			mustTrash(t, err)
			mustTrash(t, m.beginRestore(root, newID, dir))
			mustTrash(t, moveTrash(root, m.payload(), m.source(dir)))
			if commit {
				mustTrash(t, tx.Commit())
			} else {
				mustTrash(t, tx.Rollback())
			}
			root.Close()
			mustTrash(t, l.RecoverTrash())
			if !commit {
				trashList(t, l, 1)
				mustTrash(t, l.RestoreTrash([]string{item.Key}))
			}
			trashList(t, l, 0)
			b, err := l.Book(id)
			mustTrash(t, err)
			d, err := l.Details(b)
			mustTrash(t, err)
			got, err := os.ReadFile(d.Files[0].Path)
			mustTrash(t, err)
			if string(got) != "contents" {
				t.Fatal(string(got))
			}
		}
	}
}

func TestTrashWriteFailureAndReadOnly(t *testing.T) {
	l := newTestLibrary(t)
	id := addLibraryScanBook(t, l, "Test", "Author", writeTemp(t, "sample.epub", "contents"))
	b, err := l.Book(id)
	mustTrash(t, err)
	d, err := l.Details(b)
	mustTrash(t, err)
	_, err = l.db.Exec("CREATE TRIGGER simulate_failure BEFORE DELETE ON books BEGIN SELECT RAISE(ABORT, 'test'); END;")
	mustTrash(t, err)
	if err := l.TrashBooks([]int64{id}); err == nil {
		t.Fatal("expected SQL failure")
	}
	trashList(t, l, 0)
	if _, err := os.Stat(d.Files[0].Path); err != nil {
		t.Fatal(err)
	}
	_, err = l.db.Exec("DROP TRIGGER simulate_failure")
	mustTrash(t, err)
	mustTrash(t, l.TrashBooks([]int64{id}))
	item := trashList(t, l, 1)[0]
	ro, err := OpenReadOnly(l.Root)
	mustTrash(t, err)
	defer ro.Close()
	if err := ro.PurgeTrash([]string{item.Key}); err == nil {
		t.Fatal("read-only purge succeeded")
	}
	if err := ro.RestoreTrash([]string{item.Key}); err == nil {
		t.Fatal("read-only restore succeeded")
	}
	trashList(t, l, 1)
	mustTrash(t, l.PurgeTrash([]string{item.Key}))
	trashList(t, l, 0)
}

func TestPurgeValidatesEntireSelectionBeforeDeleting(t *testing.T) {
	l := newTestLibrary(t)
	id := addLibraryScanBook(t, l, "Two files", "Author", writeTemp(t, "a.epub", "first"))
	mustTrash(t, l.AddFormat(id, writeTemp(t, "b.pdf", "second")))
	mustTrash(t, l.TrashFormat(id, "EPUB"))
	first := trashList(t, l, 1)[0]
	mustTrash(t, l.TrashFormat(id, "PDF"))
	var second TrashItem
	for _, item := range trashList(t, l, 2) {
		if item.Format == "PDF" {
			second = item
		}
	}
	bad := filepath.Join(l.Root, trashBase, second.Key, "content")
	mustTrash(t, os.WriteFile(bad, []byte("changed"), 0600))
	if err := l.PurgeTrash([]string{first.Key, second.Key}); !errors.Is(err, ErrTrashInvalid) {
		t.Fatal("expected stale entry", err)
	}
	trashList(t, l, 2)
	mustTrash(t, l.RestoreTrash([]string{first.Key}))
}

func TestRestoreRollbackSeparatesBookAndFormat(t *testing.T) {
	l := newTestLibrary(t)
	id := addLibraryScanBook(t, l, "Split", "Author", writeTemp(t, "one.epub", "original"))
	mustTrash(t, l.AddFormat(id, writeTemp(t, "two.pdf", "extra")))
	mustTrash(t, l.TrashFormat(id, "PDF"))
	format := trashList(t, l, 1)[0]
	mustTrash(t, l.TrashBooks([]int64{id}))
	var book TrashItem
	for _, item := range trashList(t, l, 2) {
		if item.Format == "" {
			book = item
		}
	}
	// A later failure must return the nested format before the folder.
	if err := l.RestoreTrash([]string{book.Key, format.Key, newUUID()}); err == nil {
		t.Fatal("accepted missing entry")
	}
	trashList(t, l, 2)
	mustTrash(t, l.RestoreTrash([]string{book.Key, format.Key}))
	trashList(t, l, 0)
	got, err := l.Book(id)
	mustTrash(t, err)
	if len(got.Formats) != 2 {
		t.Fatal("lost format", got.Formats)
	}
}
