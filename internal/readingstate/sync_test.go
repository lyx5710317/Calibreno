package readingstate

import (
	"errors"
	"testing"
)

func TestCheckpointIsolationAndRollback(t *testing.T) {
	ctx := t.Context()
	s := NewStore(t.TempDir())
	defer s.Close()
	key := Key{Library: "bookcase", BookID: 17, Format: "epub", Fingerprint: "test"}
	old := Position{"epubcfi(/6/4)", 0.5}
	next := Position{"epubcfi(/6/2)", 0.2}
	if err := s.Save(key, old); err != nil {
		t.Fatal(err)
	}
	check := func(channel string) Checkpoint {
		t.Helper()
		cp, err := s.Checkpoint(ctx, key, channel)
		if err != nil {
			t.Fatal(err)
		}
		return cp
	}
	a, b := check("account1"), check("account2")
	db, err := s.database()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TRIGGER stop_commit BEFORE UPDATE OF common ON reading_sync
		BEGIN SELECT RAISE(ABORT,'test'); END`); err != nil {
		t.Fatal(err)
	}
	if err = s.CommitCheckpoint(ctx, a, next, []byte("common"), "etag"); err == nil {
		t.Fatal("expected failed commit")
	}
	if cp := check("account1"); !cp.SameRevision(a) || cp.Previous != nil || *cp.Position != old || len(cp.Common) > 0 || !cp.Pending {
		t.Fatal("failed transaction changed state", cp)
	}
	if _, err = db.Exec("DROP TRIGGER stop_commit"); err != nil {
		t.Fatal(err)
	}
	if err = s.CommitCheckpoint(ctx, a, next, []byte("common"), "etag"); err != nil {
		t.Fatal(err)
	}
	if cp := check("account1"); cp.Pending || cp.Previous == nil || *cp.Previous != old || *cp.Position != next || cp.ETag != "etag" {
		t.Fatal("missing previous position", cp)
	}
	if cp := check("account2"); !cp.Pending || cp.ETag != "" || len(cp.Common) != 0 || cp.SameRevision(b) {
		t.Fatal("shared metadata between accounts", cp)
	}
	if err = s.CommitCheckpoint(ctx, b, old, []byte("other"), "etag"); !errors.Is(err, ErrSyncChanged) {
		t.Fatal(err)
	}
}
