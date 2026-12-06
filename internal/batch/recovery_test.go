package batch

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"dalibre/internal/calibre"
)

func recoveryFormatFixture(t *testing.T, db *Store, lib *calibre.Library) (*Batch, *Item, *calibre.Book, string) {
	t.Helper()
	old := batchTestFile(t, filepath.Join(t.TempDir(), "Book - Author.txt"), "original bytes")
	id, err := lib.Import(old)
	if err != nil {
		t.Fatal(err)
	}
	b := New(LibraryKey(lib), "replacement")
	item := batchTestPrepare(t, db, b, lib, batchTestFile(t, filepath.Join(t.TempDir(), "Book - Author.txt"), "new version"))
	book, err := lib.Book(id)
	if err != nil {
		t.Fatal(err)
	}
	file, err := formatFile(lib, book, "TXT")
	if err != nil {
		t.Fatal(err)
	}
	digest, _, err := calibre.FileFingerprint(file.Path)
	if err != nil {
		t.Fatal(err)
	}
	return b, item, book, digest
}

func expectRecoveryFile(t *testing.T, lib *calibre.Library, uuid, content string) calibre.FormatFile {
	t.Helper()
	book, err := lib.BookByUUID(uuid)
	if err != nil {
		t.Fatal(err)
	}
	file, err := formatFile(lib, book, "TXT")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file.Path)
	if err != nil || string(data) != content {
		t.Fatalf("current file is %q, want %q (err %v)", data, content, err)
	}
	return file
}

func onlyRecovery(t *testing.T, s *Store, l *calibre.Library, bid string) RecoveryEntry {
	t.Helper()
	entries, err := s.ListRecovery(l, bid)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected one snapshot, got %+v (%v)", entries, err)
	}
	return entries[0]
}

func TestFormatRecoveryReopensAndFollowsBookRename(t *testing.T) {
	lib := batchTestLibrary(t)
	root, first := t.TempDir(), t.TempDir()
	s := NewStore(root)
	t.Cleanup(s.Close)
	if err := s.SetRecoveryDirectory(first); err != nil {
		t.Fatal(err)
	}
	b, item, book, before := recoveryFormatFixture(t, s, lib)
	if _, err := s.Apply(b, item, lib, Replace, book, before); err != nil {
		t.Fatal(err)
	}
	expectRecoveryFile(t, lib, book.UUID, "new version")
	if _, err := os.Stat(s.Backup(b, item)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected transient backup cleaned: %v", err)
	}

	s.Close()
	reopened := NewStore(root)
	t.Cleanup(reopened.Close)
	if err := reopened.SetRecoveryDirectory(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	entry := onlyRecovery(t, reopened, lib, b.ID)
	path, err := reopened.RecoveryArtifact(entry)
	first, rootErr := recoveryRealPath(first)
	if rootErr != nil {
		t.Fatal(rootErr)
	}
	if err != nil || !recoveryPathEqual(filepath.Dir(path), first) {
		t.Fatalf("record did not retain old destination: %q %v", path, err)
	}
	current, err := lib.BookByUUID(book.UUID)
	if err != nil {
		t.Fatal(err)
	}
	details, err := lib.Details(current)
	if err != nil {
		t.Fatal(err)
	}
	m := current.Metadata(details)
	m.Title = "Retitled"
	if err := lib.UpdateMetadataChecked(current, m); err != nil {
		t.Fatal(err)
	}
	if status, err := reopened.PreviewFormatRecovery(lib, entry); err != nil || status != RecoveryReady {
		t.Fatalf("preview after rename = %v %v", status, err)
	}
	if status, err := reopened.RestoreFormat(lib, entry.ID); err != nil || status != RecoveryAlreadyRestored {
		t.Fatalf("restore after rename = %v %v", status, err)
	}
	file := expectRecoveryFile(t, lib, book.UUID, "original bytes")
	if file.Size != int64(len("original bytes")) {
		t.Fatalf("database size after restore = %d", file.Size)
	}
	current, err = lib.BookByUUID(book.UUID)
	if err != nil || current.Title != "Retitled" {
		t.Fatalf("restore changed book metadata: %+v %v", current, err)
	}
	if status, err := reopened.RestoreFormat(lib, entry.ID); err != nil || status != RecoveryAlreadyRestored {
		t.Fatalf("repeated restore = %v %v", status, err)
	}
	if err := reopened.DiscardRecovery(lib, entry.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("discard left the snapshot file: %v", err)
	}
	expectRecoveryFile(t, lib, book.UUID, "original bytes")
}

func TestFormatRecoveryProtectsLaterChangesAndCorruptBackup(t *testing.T) {
	for _, test := range []struct {
		name string
		want RecoveryStatus
	}{
		{"external_edit", RecoveryConflict},
		{"corrupt_backup", RecoveryMissing},
	} {
		t.Run(test.name, func(t *testing.T) {
			lib := batchTestLibrary(t)
			s := NewStore(t.TempDir())
			t.Cleanup(s.Close)
			b, item, book, before := recoveryFormatFixture(t, s, lib)
			if _, err := s.Apply(b, item, lib, Replace, book, before); err != nil {
				t.Fatal(err)
			}
			entry := onlyRecovery(t, s, lib, b.ID)
			file := expectRecoveryFile(t, lib, book.UUID, "new version")
			expected := "new version"
			switch test.name {
			case "external_edit":
				expected = "externally modified"
				batchTestFile(t, file.Path, expected)
			case "corrupt_backup":
				path, err := s.RecoveryArtifact(entry)
				if err != nil {
					t.Fatal(err)
				}
				batchTestFile(t, path, "broken content")
			}
			if status, err := s.PreviewFormatRecovery(lib, entry); err != nil || status != test.want {
				t.Fatalf("preview = %v %v, want %v", status, err, test.want)
			}
			if status, err := s.RestoreFormat(lib, entry.ID); err != nil || status != test.want {
				t.Fatalf("restore = %v %v, want %v", status, err, test.want)
			}
			expectRecoveryFile(t, lib, book.UUID, expected)
			if _, err := s.LoadRecovery(batchTestLibrary(t), entry.ID); !errors.Is(err, calibre.ErrBookChanged) {
				t.Fatalf("different library could load snapshot: %v", err)
			}
		})
	}
}

func TestFormatReplacementStopsWhenSnapshotCannotBeSaved(t *testing.T) {
	lib := batchTestLibrary(t)
	s := NewStore(t.TempDir())
	t.Cleanup(s.Close)
	parent := t.TempDir()
	folder := filepath.Join(parent, "storage")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRecoveryDirectory(folder); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}
	batchTestFile(t, folder, "unexpected file")
	b, item, book, before := recoveryFormatFixture(t, s, lib)
	if _, err := s.Apply(b, item, lib, Replace, book, before); !errors.Is(err, ErrRecoveryStorage) {
		t.Fatalf("expected snapshot storage error, got %v", err)
	}
	expectRecoveryFile(t, lib, book.UUID, "original bytes")
	if item.State != Review {
		t.Fatalf("item left the review queue: %s", item.State)
	}
}

func TestFormatRecoveryReconcilesInterruptedFileWrites(t *testing.T) {
	lib := batchTestLibrary(t)
	s := NewStore(t.TempDir())
	t.Cleanup(s.Close)
	b, item, book, before := recoveryFormatFixture(t, s, lib)
	e, err := s.createFormatRecovery(lib, b, item, book, before)
	if err != nil {
		t.Fatal(err)
	}
	item.Intent = &Intent{Action: Replace, Target: Ref(book), Before: before, RecoveryID: e.ID}
	if err := s.Save(b); err != nil {
		t.Fatal(err)
	}

	// Simulate a file moved into place immediately before the SQL commit.
	file := expectRecoveryFile(t, lib, book.UUID, "original bytes")
	batchTestFile(t, file.Path, "new version")
	if err := s.Recover(b, lib); err != nil {
		t.Fatal(err)
	}
	if item.State != Replaced || item.Intent != nil || onlyRecovery(t, s, lib, b.ID).State != RecoveryApplied {
		t.Fatalf("replacement was not recovered: %+v", item)
	}

	// Simulate a second interruption after the restored file is moved.
	file = expectRecoveryFile(t, lib, book.UUID, "new version")
	batchTestFile(t, file.Path, "original bytes")
	entry := onlyRecovery(t, s, lib, b.ID)
	if status, err := s.PreviewFormatRecovery(lib, entry); err != nil || status != RecoveryReady {
		t.Fatalf("the recorded size still needs repair: %v %v", status, err)
	}
	if status, err := s.RestoreFormat(lib, e.ID); err != nil || status != RecoveryAlreadyRestored {
		t.Fatalf("interrupted restore = %v %v", status, err)
	}
	file = expectRecoveryFile(t, lib, book.UUID, "original bytes")
	if file.Size != e.OriginalSize {
		t.Fatalf("interrupted restore size = %d, want %d", file.Size, e.OriginalSize)
	}
}

func TestFormatRecoveryDoesNotFallBackWhenChosenVolumeIsOffline(t *testing.T) {
	lib := batchTestLibrary(t)
	defaultRoot := t.TempDir()
	s := NewStore(defaultRoot)
	t.Cleanup(s.Close)
	unavailable := filepath.Join(t.TempDir(), "offline", "snapshots")
	if err := s.SetRecoveryDirectory(unavailable); err != nil {
		t.Fatalf("remember offline path: %v", err)
	}
	b, item, book, before := recoveryFormatFixture(t, s, lib)
	if _, err := s.Apply(b, item, lib, Replace, book, before); !errors.Is(err, ErrRecoveryStorage) {
		t.Fatalf("replacement on unavailable volume = %v", err)
	}
	if s.RecoveryDirectory() != unavailable {
		t.Fatalf("recovery path silently changed: %q", s.RecoveryDirectory())
	}
	for _, path := range []string{unavailable, filepath.Join(defaultRoot, "recovery")} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected snapshot destination %q: %v", path, err)
		}
	}
	expectRecoveryFile(t, lib, book.UUID, "original bytes")
}

func TestFormatRestoredBeforeBatchAcknowledgment(t *testing.T) {
	lib := batchTestLibrary(t)
	s := NewStore(t.TempDir())
	t.Cleanup(s.Close)
	b, item, book, before := recoveryFormatFixture(t, s, lib)
	entry, err := s.createFormatRecovery(lib, b, item, book, before)
	if err != nil {
		t.Fatal(err)
	}
	item.Intent = &Intent{Action: Replace, Target: Ref(book), Before: before, RecoveryID: entry.ID}
	if err := s.Save(b); err != nil {
		t.Fatal(err)
	}
	if err := lib.PutVerifiedBatchFormat(book, s.Staged(b, item), before, s.Backup(b, item), item.Digest, item.Size); err != nil {
		t.Fatal(err)
	}
	if status, err := s.RestoreFormat(lib, entry.ID); err != nil || status != RecoveryAlreadyRestored {
		t.Fatalf("restore before batch acknowledgment = %v, %v", status, err)
	}
	if err := s.Recover(b, lib); err != nil {
		t.Fatal(err)
	}
	if item.State != Replaced || item.Intent != nil || onlyRecovery(t, s, lib, b.ID).State != RecoveryRestored {
		t.Fatalf("lost original operation outcome: %+v", item)
	}
	expectRecoveryFile(t, lib, book.UUID, "original bytes")
}
