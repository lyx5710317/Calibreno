package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"dalibre/internal/batch"
	"dalibre/internal/calibre"
)

func TestBatchRecoveryMetadataConflictsAndRelocation(t *testing.T) {
	a := newTestApp(t)
	lib := a.lib
	b, err := lib.Book(bookID(t, a, "Dune"))
	if err != nil {
		t.Fatal(err)
	}
	item := batch.NewItem("dune.epub", batch.Added)
	item.Book = batch.Ref(b)
	_, initial, err := readBatchBook(lib, &item)
	if err != nil {
		t.Fatal(err)
	}
	initial.AuthorSort = "Herbert, Frank (custom)"
	initial.Publisher = "Original Publisher"
	initial.Tags = []string{"Original"}
	titleSort := "Dune (custom)"
	if err := lib.UpdateRecoveryMetadataChecked(b, initial, &titleSort); err != nil {
		t.Fatal(err)
	}
	b, initial, err = readBatchBook(lib, &item)
	if err != nil {
		t.Fatal(err)
	}
	originalPath := b.Path
	root := t.TempDir()
	s := batch.NewStore(root)
	writer := &metadataRecoveryWriter{store: s, batch: "metadata-batch", group: "change-one"}
	edit := makeBatchEdit(&item, b, initial, map[string]string{
		"title": "Temporary title", "authors": "Different Author",
		"publisher": "Changed Publisher", "tags": "Changed",
	}, false)
	for i := range edit.fields {
		edit.fields[i].selected = true
	}
	wrote, conflict, err := applyRecoverableBatchMetadataEdit(lib, &item, edit, writer)
	if err != nil || !wrote || conflict {
		t.Fatalf("write=%v conflict=%v err=%v", wrote, conflict, err)
	}
	s.Close()
	s = batch.NewStore(root)
	t.Cleanup(s.Close)
	entries, err := s.ListRecovery(lib, writer.batch)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries=%+v err=%v", entries, err)
	}
	entry := entries[0]
	if entry.State != batch.RecoveryApplied || entry.GroupID != "change-one" {
		t.Fatalf("unexpected snapshot state: %+v", entry)
	}
	changed, later, err := readBatchBook(lib, &item)
	if err != nil || changed.Path == originalPath {
		t.Fatalf("book not moved: %+v %v", changed, err)
	}
	later.Publisher, later.Rating = "Later Manual Publisher", 8
	if err := lib.UpdateMetadataChecked(changed, later); err != nil {
		t.Fatal(err)
	}
	preview, err := previewBatchMetadataRecovery(s, lib, entry)
	if err != nil || recoveryTestStatus(preview, "publisher") != batch.RecoveryConflict ||
		recoveryTestStatus(preview, "authors") != batch.RecoveryReady {
		t.Fatalf("preview=%+v err=%v", preview, err)
	}
	rows, err := restoreBatchMetadataRecovery(s, lib, entry, []string{"title", "authors", "publisher"})
	if err != nil || recoveryTestStatus(rows, "title") != batch.RecoveryAlreadyRestored ||
		recoveryTestStatus(rows, "tags") != batch.RecoveryReady {
		t.Fatalf("restoration=%+v err=%v", rows, err)
	}
	actual, restored, err := readBatchBook(lib, &item)
	if err != nil {
		t.Fatal(err)
	}
	if actual.Path != originalPath || actual.Sort != titleSort || restored.AuthorSort != initial.AuthorSort ||
		restored.Publisher != later.Publisher || restored.Rating != later.Rating || !slices.Equal(restored.Tags, []string{"Changed"}) {
		t.Fatalf("unexpected restored data: path=%q sort=%q %+v", actual.Path, actual.Sort, restored)
	}
	if err := lib.CheckRecoveryMetadataResult(actual, originalPath); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreBatchMetadataRecovery(s, lib, entry, []string{"tags"}); err != nil {
		t.Fatal(err)
	}
	keys, err := previewBatchMetadataRecovery(s, lib, entries[0])
	if err != nil || recoveryTestStatus(keys, "tags") != batch.RecoveryAlreadyRestored {
		// Previews are normally supplied with freshly loaded entries. The
		// stored values still identify an already restored field.
		t.Fatalf("preview=%+v err=%v", keys, err)
	}
}

func TestBatchRecoveryUsesCanonicalMetadataAndExactSeriesIndex(t *testing.T) {
	a := newTestApp(t)
	lib := a.lib
	publisherBook, err := lib.Book(bookID(t, a, "The Dark Forest"))
	if err != nil {
		t.Fatal(err)
	}
	publisherItem := batch.Item{Book: batch.Ref(publisherBook)}
	_, shared, err := readBatchBook(lib, &publisherItem)
	if err != nil {
		t.Fatal(err)
	}
	shared.Publisher = "Example Press"
	if err := lib.UpdateMetadataChecked(publisherBook, shared); err != nil {
		t.Fatal(err)
	}

	book, err := lib.Book(bookID(t, a, "Dune"))
	if err != nil {
		t.Fatal(err)
	}
	item := batch.Item{Book: batch.Ref(book)}
	_, original, err := readBatchBook(lib, &item)
	if err != nil {
		t.Fatal(err)
	}
	original.Series, original.SeriesIndex = "Dune", -0.5
	if err := lib.UpdateRecoveryMetadataChecked(book, original, nil); err != nil {
		t.Fatal(err)
	}

	s := batch.NewStore(t.TempDir())
	t.Cleanup(s.Close)
	writer := &metadataRecoveryWriter{store: s, batch: "canonical-metadata"}
	for _, tc := range []struct {
		key, proposed string
	}{
		{"publisher", "EXAMPLE PRESS"},
		{"authors", "liu cixin"},
		{"series", "Dune\x002"},
	} {
		before, current, err := readBatchBook(lib, &item)
		if err != nil {
			t.Fatal(err)
		}
		if current.SeriesIndex != original.SeriesIndex {
			t.Fatalf("lost series index before %s: %v", tc.key, current.SeriesIndex)
		}
		edit := makeBatchEdit(&item, before, current, map[string]string{tc.key: tc.proposed}, false)
		if len(edit.fields) != 1 {
			t.Fatalf("missing edit for %s: %+v", tc.key, edit)
		}
		edit.fields[0].selected = true
		wrote, conflict, err := applyRecoverableBatchMetadataEdit(lib, &item, edit, writer)
		if err != nil || !wrote || conflict {
			t.Fatalf("%s: wrote=%v conflict=%v err=%v", tc.key, wrote, conflict, err)
		}
		entries, err := s.ListRecovery(lib, writer.batch)
		if err != nil || len(entries) == 0 {
			t.Fatalf("list recovery for %s: %+v, %v", tc.key, entries, err)
		}
		rows, err := restoreBatchMetadataRecovery(s, lib, entries[0], []string{tc.key})
		if err != nil || recoveryTestStatus(rows, tc.key) != batch.RecoveryAlreadyRestored {
			t.Fatalf("restore %s: %+v, %v", tc.key, rows, err)
		}
	}
	_, restored, err := readBatchBook(lib, &item)
	if err != nil || restored.Publisher != original.Publisher || restored.SeriesIndex != original.SeriesIndex ||
		!slices.Equal(restored.Authors, original.Authors) {
		t.Fatalf("restored metadata = %+v, %v", restored, err)
	}
}

func TestBatchRecoveryPreparedMetadataSurvivesInterruptedCommit(t *testing.T) {
	a := newTestApp(t)
	lib := a.lib
	book, err := lib.Book(bookID(t, a, "Dune"))
	if err != nil {
		t.Fatal(err)
	}
	item := batch.Item{Book: batch.Ref(book)}
	_, original, err := readBatchBook(lib, &item)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	s := batch.NewStore(dir)
	writer := &metadataRecoveryWriter{store: s, batch: "interrupted"}
	updated := original
	updated.Publisher = "Journalled Publisher"
	entry, err := writer.prepareMetadata(lib, book, original, &updated, []string{"publisher"})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := previewBatchMetadataRecovery(s, lib, entry)
	if err != nil || recoveryTestStatus(rows, "publisher") != batch.RecoveryNotApplied {
		t.Fatalf("before write: %+v %v", rows, err)
	}
	if err := lib.UpdateMetadataChecked(book, updated); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = batch.NewStore(dir)
	t.Cleanup(s.Close)
	entries, err := s.ListRecovery(lib, writer.batch)
	if err != nil || len(entries) != 1 || entries[0].State != batch.RecoveryPrepared {
		t.Fatalf("reopened prepared snapshot: %+v %v", entries, err)
	}
	rows, err = restoreBatchMetadataRecovery(s, lib, entries[0], []string{"publisher"})
	if err != nil || recoveryTestStatus(rows, "publisher") != batch.RecoveryAlreadyRestored {
		t.Fatalf("resume: %+v %v", rows, err)
	}
	_, actual, err := readBatchBook(lib, &item)
	if err != nil || actual.Publisher != original.Publisher {
		t.Fatalf("publisher=%q err=%v", actual.Publisher, err)
	}
}

func TestBatchRecoveryCoversRestoreExactBytesOrAbsence(t *testing.T) {
	for _, hadCover := range []bool{false, true} {
		name := "originally absent"
		if hadCover {
			name = "original bytes"
		}
		t.Run(name, func(t *testing.T) {
			a := newTestApp(t)
			lib := a.lib
			book, err := lib.Book(bookID(t, a, "Dune"))
			if err != nil {
				t.Fatal(err)
			}
			cover, err := lib.RecoveryCover(book)
			if err != nil {
				t.Fatal(err)
			}
			var old []byte
			if hadCover {
				old = testCoverJPEG(t, 20, 26)
			}
			if err := lib.UpdateRecoveryCover(book, cover, old); err != nil {
				t.Fatal(err)
			}
			fresh, err := lib.BookByUUID(book.UUID)
			if err != nil {
				t.Fatal(err)
			}
			original, err := lib.RecoveryCover(fresh)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			s := batch.NewStore(dir)
			writer := &metadataRecoveryWriter{store: s, batch: "cover-batch"}
			wrote, err := writer.writeCover(lib, fresh, original.SHA, testCoverJPEG(t, 33, 40))
			if err != nil || !wrote {
				t.Fatalf("write cover = %t %v", wrote, err)
			}
			s.Close()
			s = batch.NewStore(dir)
			t.Cleanup(s.Close)
			entries, err := s.ListRecovery(lib, writer.batch)
			if err != nil || len(entries) != 1 {
				t.Fatalf("entries: %+v %v", entries, err)
			}
			rows, err := restoreBatchMetadataRecovery(s, lib, entries[0], []string{"cover"})
			if err != nil || recoveryTestStatus(rows, "cover") != batch.RecoveryAlreadyRestored {
				t.Fatalf("restore cover: %+v %v", rows, err)
			}
			result, err := lib.BookByUUID(book.UUID)
			if err != nil {
				t.Fatal(err)
			}
			actual, err := lib.RecoveryCover(result)
			if err != nil || actual.SHA != original.SHA || actual.Size != original.Size || result.HasCover != hadCover {
				t.Fatalf("cover: %+v exists=%t %v", actual, result.HasCover, err)
			}
			if hadCover {
				data, err := os.ReadFile(actual.Path)
				if err != nil || !slices.Equal(data, old) {
					t.Fatalf("cover bytes changed: %v", err)
				}
			}
		})
	}
}

func recoveryTestStatus(rows []metadataRecoveryRow, key string) batch.RecoveryStatus {
	for _, row := range rows {
		if row.Key == key {
			return row.Status
		}
	}
	return ""
}

func TestBatchRecoveryPreparedCoverWithInterruptedFlag(t *testing.T) {
	for _, test := range []struct {
		name  string
		known bool
	}{
		{"recorded cover", true},
		{"external cover", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := newTestApp(t)
			lib := a.lib
			book, err := lib.Book(bookID(t, a, "Dune"))
			if err != nil || book.HasCover {
				t.Fatalf("cover fixture: %+v %v", book, err)
			}
			newCover := testCoverJPEG(t, 22, 27)
			digest, size := coverBytesFingerprint(newCover)
			s := batch.NewStore(t.TempDir())
			t.Cleanup(s.Close)
			entry, err := s.CreateRecovery(lib, batch.RecoveryEntry{
				BatchID: "cover-crash", Book: batch.Ref(book), Kind: batch.RecoveryCover,
				AfterSHA: digest, AfterSize: size,
			}, "")
			if err != nil {
				t.Fatal(err)
			}
			// Simulate the file rename reaching disk before the SQL
			// transaction committed the has_cover flag.
			onDisk := newCover
			if !test.known {
				onDisk = testCoverJPEG(t, 16, 24)
			}
			if err := os.WriteFile(lib.CoverPath(book), onDisk, 0o644); err != nil {
				t.Fatal(err)
			}
			preview, err := previewBatchMetadataRecovery(s, lib, entry)
			want := batch.RecoveryConflict
			if test.known {
				want = batch.RecoveryReady
			}
			if err != nil || recoveryTestStatus(preview, "cover") != want {
				t.Fatalf("preview: %+v %v", preview, err)
			}
			result, err := restoreBatchMetadataRecovery(s, lib, entry, []string{"cover"})
			if test.known {
				if err != nil || recoveryTestStatus(result, "cover") != batch.RecoveryAlreadyRestored {
					t.Fatalf("restore: %+v %v", result, err)
				}
				if _, err := os.Stat(lib.CoverPath(book)); !os.IsNotExist(err) {
					t.Fatalf("unexpected cover remains: %v", err)
				}
			} else {
				data, readErr := os.ReadFile(lib.CoverPath(book))
				if err != nil || recoveryTestStatus(result, "cover") != batch.RecoveryConflict || readErr != nil || !slices.Equal(data, onDisk) {
					t.Fatalf("unknown cover touched: %+v %v %v", result, err, readErr)
				}
			}
		})
	}
}

func TestBatchRecoveryMetadataRenameKeepsUnindexedFile(t *testing.T) {
	a := newTestApp(t)
	lib := a.lib
	book, err := lib.Book(bookID(t, a, "Dune"))
	if err != nil {
		t.Fatal(err)
	}
	item := batch.Item{Book: batch.Ref(book)}
	_, original, err := readBatchBook(lib, &item)
	if err != nil {
		t.Fatal(err)
	}
	newTitle := "Changed Title"
	stray := filepath.Join(lib.Dir(book), calibre.BookFileName(newTitle, original.Authors[0], false)+".epub")
	const content = "unindexed file"
	if err := os.WriteFile(stray, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	s := batch.NewStore(t.TempDir())
	t.Cleanup(s.Close)
	writer := &metadataRecoveryWriter{store: s, batch: "file-clash"}
	edit := makeBatchEdit(&item, book, original, map[string]string{"title": newTitle}, false)
	for i := range edit.fields {
		edit.fields[i].selected = true
	}
	wrote, conflict, err := applyRecoverableBatchMetadataEdit(lib, &item, edit, writer)
	if wrote || !conflict || !errors.Is(err, calibre.ErrBookChanged) {
		t.Fatalf("rename must be refused: wrote=%t conflict=%t err=%v", wrote, conflict, err)
	}
	bytes, err := os.ReadFile(stray)
	if err != nil || string(bytes) != content {
		t.Fatalf("unindexed file changed: %q %v", bytes, err)
	}
}
