package readingsync

import (
	"dalibre/internal/readingstate"
	"errors"
	"testing"
)

func TestResolveConflict(t *testing.T) {
	ctx := t.Context()
	shared := &cloud{}
	makeDevice := func(id int64) Pair {
		s := readingstate.NewStore(t.TempDir())
		t.Cleanup(func() { s.Close() })
		return Pair{Library: s, Key: readingstate.Key{Library: "library", BookID: id, Format: "EPUB", Fingerprint: testID.Fingerprint},
			Profile: "account", Device: NewID(), Book: testID, Cloud: shared}
	}
	a, b := makeDevice(12), makeDevice(33)
	save := func(p Pair, n int) {
		t.Helper()
		if err := p.Library.Save(p.Key, pos(n)); err != nil {
			t.Fatal(err)
		}
	}
	inspect := func(p Pair, want Action) Plan {
		t.Helper()
		plan, err := p.Sync(ctx, false)
		if err != nil || plan.Action != want {
			t.Fatal(plan.Action, want, err)
		}
		return plan
	}
	check := func(p Pair, current, prev int) {
		t.Helper()
		k, _ := p.Book.key()
		cp, err := p.Library.Checkpoint(ctx, p.Key, p.Profile+"/"+k)
		if err != nil || cp.Pending || cp.Position == nil || *cp.Position != pos(current) || cp.Previous == nil || *cp.Previous != pos(prev) {
			t.Fatal(cp, err)
		}
	}
	save(a, 4)
	inspect(a, Unchanged)
	save(b, 7)
	review := inspect(b, Conflict)
	save(a, 6)
	inspect(a, Unchanged)
	if _, err := b.Resolve(ctx, review, true); !errors.Is(err, ErrChanged) {
		t.Fatal("cloud changed after preview", err)
	}
	review = inspect(b, Conflict)
	save(b, 5)
	save(b, 7)
	if _, err := b.Resolve(ctx, review, false); !errors.Is(err, ErrChanged) {
		t.Fatal("local changed after preview", err)
	}
	review = inspect(b, Conflict)
	if _, err := b.Resolve(ctx, review, true); err != nil {
		t.Fatal(err)
	}
	check(b, 7, 6)
	save(a, 2)
	review = inspect(a, Conflict)
	if _, err := a.Resolve(ctx, review, false); err != nil {
		t.Fatal(err)
	}
	check(a, 7, 2)
	if _, err := a.Resolve(ctx, review, true); !errors.Is(err, ErrChanged) {
		t.Fatal("reused a stale decision", err)
	}
	save(b, 3)
	inspect(b, Unchanged)
	review = inspect(a, Download)
	if _, err := a.Resolve(ctx, review, false); err != nil {
		t.Fatal(err)
	}
	check(a, 3, 7)
}
