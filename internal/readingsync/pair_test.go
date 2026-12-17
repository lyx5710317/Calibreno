package readingsync

import (
	"context"
	"errors"
	"testing"

	"dalibre/internal/readingservice"
	"dalibre/internal/readingstate"
)

type unreliable struct {
	*cloud
	fail  bool
	after func()
}

func (s *unreliable) Put(ctx context.Context, name, etag string, data []byte) error {
	if s.fail {
		return readingservice.ErrNetwork
	}
	if err := s.cloud.Put(ctx, name, etag, data); err != nil {
		return err
	}
	if s.after != nil {
		s.after()
	}
	return nil
}

func TestPairedStores(t *testing.T) {
	ctx := t.Context()
	aDir, bDir := t.TempDir(), t.TempDir()
	s := &unreliable{cloud: &cloud{}}
	device := func(dir string, id int64) Pair {
		lib := readingstate.NewStore(dir)
		t.Cleanup(func() { lib.Close() })
		return Pair{Library: lib, Key: readingstate.Key{Library: dir, BookID: id, Format: "EPUB", Fingerprint: testID.Fingerprint},
			Profile: "server-account", Device: NewID(), Book: testID, Cloud: s}
	}
	a, b := device(aDir, 7), device(bDir, 992)
	save := func(p Pair, n int) {
		t.Helper()
		if err := p.Library.Save(p.Key, pos(n)); err != nil {
			t.Fatal(err)
		}
	}
	check := func(p Pair, allow bool, want Action) {
		t.Helper()
		plan, err := p.Sync(ctx, allow)
		if err != nil || plan.Action != want {
			t.Fatal(plan.Action, want, err)
		}
	}
	state := func(p Pair) readingstate.Checkpoint {
		t.Helper()
		object, _ := p.Book.key()
		cp, err := p.Library.Checkpoint(ctx, p.Key, p.Profile+"/"+object)
		if err != nil {
			t.Fatal(err)
		}
		return cp
	}
	save(a, 8)
	check(a, true, Unchanged)
	check(b, false, Download)
	if state(b).Position != nil {
		t.Fatal("jumped without confirmation")
	}
	check(b, true, Download)
	if cp := state(b); cp.Pending || cp.Position == nil || *cp.Position != pos(8) || len(cp.Common) == 0 || cp.ETag == "" {
		t.Fatal(cp)
	}
	save(a, 2)
	s.fail = true
	if _, err := a.Sync(ctx, true); !errors.Is(err, readingservice.ErrNetwork) {
		t.Fatal(err)
	}
	if err := a.Library.Close(); err != nil {
		t.Fatal(err)
	}
	a.Library = readingstate.NewStore(aDir)
	defer a.Library.Close()
	if cp := state(a); !cp.Pending || cp.Position == nil || *cp.Position != pos(2) {
		t.Fatal("lost offline update", cp)
	}
	s.fail = false
	check(a, true, Unchanged)
	check(b, true, Download)
	check(b, true, Unchanged)
	if cp := state(b); cp.Pending || *cp.Position != pos(2) || cp.Previous == nil || *cp.Previous != pos(8) {
		t.Fatal("missing recovery position", cp)
	}
	save(a, 4)
	save(b, 6)
	check(a, true, Unchanged)
	check(b, true, Conflict)
	if cp := state(b); !cp.Pending || *cp.Position != pos(6) {
		t.Fatal("overwrote conflicting update")
	}
	save(a, 5)
	s.after = func() { save(a, 1); save(a, 5) }
	if _, err := a.Sync(ctx, true); !errors.Is(err, readingstate.ErrSyncChanged) {
		t.Fatal("committed a stale result", err)
	}
	if !state(a).Pending {
		t.Fatal("missed concurrent edits")
	}
	s.after = nil
	check(a, true, Unchanged)
	if state(a).Pending || s.writes != 4 {
		t.Fatal("retried an already published position")
	}
}
