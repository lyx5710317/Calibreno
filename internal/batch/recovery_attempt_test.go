package batch

import (
	"errors"
	"testing"

	"dalibre/internal/calibre"
)

func TestRecoveryAttemptPersistsPartialResultAfterRestart(t *testing.T) {
	lib := batchTestLibrary(t)
	root := t.TempDir()
	s := NewStore(root)
	t.Cleanup(s.Close)
	b, _, book, _ := recoveryFormatFixture(t, s, lib)
	first, err := s.CreateRecovery(lib, RecoveryEntry{
		BatchID: b.ID, Book: Ref(book), Kind: RecoveryMetadata,
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateRecovery(lib, RecoveryEntry{
		BatchID: b.ID, Book: Ref(book), Kind: RecoveryMetadata,
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.StartRecoveryAttempt(lib, b.ID, []RecoveryAttemptTarget{
		{EntryID: first.ID, Keys: []string{"title"}},
		{EntryID: second.ID, Keys: []string{"publisher", "isbn"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveRecoveryAttemptTarget(lib, b.ID, id, 0, RecoveryAttemptTarget{Done: true, Restored: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishRecoveryAttempt(lib, b.ID, id); !errors.Is(err, ErrRecoveryPending) {
		t.Fatalf("unfinished attempt = %v", err)
	}
	s.Close()

	reopened := NewStore(root)
	t.Cleanup(reopened.Close)
	list, err := reopened.ListRecoveryAttempts(lib, b.ID)
	if err != nil || len(list) != 1 || list[0].ID != id || !list[0].Finished.IsZero() ||
		!list[0].Targets[0].Done || list[0].Targets[0].Restored != 1 || list[0].Targets[1].Done {
		t.Fatalf("partial attempt after reopen: %+v, %v", list, err)
	}
	if err := reopened.SaveRecoveryAttemptTarget(lib, b.ID, id, 0, RecoveryAttemptTarget{Done: true, Failed: 1}); !errors.Is(err, calibre.ErrBookChanged) {
		t.Fatalf("rewriting a completed target = %v", err)
	}
	if err := reopened.SaveRecoveryAttemptTarget(lib, b.ID, id, 1, RecoveryAttemptTarget{
		EntryID: second.ID, Keys: []string{"title"}, Done: true, Skipped: 1, Failed: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := reopened.FinishRecoveryAttempt(lib, b.ID, id); err != nil {
		t.Fatal(err)
	}
	list, err = reopened.ListRecoveryAttempts(lib, b.ID)
	if err != nil || len(list) != 1 || list[0].Finished.IsZero() ||
		list[0].Targets[1].Keys[0] != "publisher" || list[0].Targets[1].Skipped != 1 {
		t.Fatalf("finished attempt: %+v, %v", list, err)
	}
	if other, err := reopened.ListRecoveryAttempts(batchTestLibrary(t), ""); err != nil || len(other) != 0 {
		t.Fatalf("attempt visible in wrong library: %+v %v", other, err)
	}
	if _, err := reopened.StartRecoveryAttempt(lib, "different", []RecoveryAttemptTarget{{EntryID: first.ID}}); !errors.Is(err, calibre.ErrBookChanged) {
		t.Fatalf("attempt allowed in wrong batch: %v", err)
	}
}
