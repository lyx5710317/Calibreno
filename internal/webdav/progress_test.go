package webdav

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"dalibre/internal/readingservice"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingsync"
)

// Let the other device publish between the real GET and conditional PUT.
type interleavedWrite struct {
	*Checked
	before func()
	writes int
}

func (c *interleavedWrite) Put(ctx context.Context, name, etag string, data []byte) error {
	c.writes++
	if c.before != nil {
		c.before()
		c.before = nil
	}
	return c.Checked.Put(ctx, name, etag, data)
}

func TestTwoReadersResolveWebDAVRace(t *testing.T) {
	ctx := t.Context()
	d := &mockDAV{t: t, files: make(map[string]string)}
	server := httptest.NewServer(d)
	defer server.Close()
	book := readingsync.Identity{Space: "space", BookUUID: "shared-uuid", Format: "epub", Fingerprint: strings.Repeat("a", 64)}
	open := func(id int64) readingsync.Pair {
		t.Helper()
		ep, err := readingservice.New(server.URL+"/阅读 空间/", true)
		if err != nil {
			t.Fatal(err)
		}
		client, err := New(ep, "读者", "test-password")
		if err != nil {
			t.Fatal(err)
		}
		checked, err := client.Check(ctx)
		if err != nil || !checked.CanUpdate() {
			t.Fatal("conditional writes unavailable", err)
		}
		root := t.TempDir()
		lib := readingstate.NewStore(root)
		t.Cleanup(func() { lib.Close() })
		return readingsync.Pair{Library: lib, Key: readingstate.Key{Library: root, BookID: id, Format: "EPUB", Fingerprint: book.Fingerprint},
			Profile: "account", Device: readingsync.NewID(), Book: book, Cloud: checked}
	}
	position := func(n int) readingstate.Position {
		return readingstate.Position{Locator: fmt.Sprintf("epubcfi(/6/%d!/4/2)", n*2), Fraction: float64(n) / 10}
	}
	save := func(p readingsync.Pair, n int) {
		t.Helper()
		if err := p.Library.Save(p.Key, position(n)); err != nil {
			t.Fatal(err)
		}
	}
	check := func(p readingsync.Pair, action readingsync.Action, local int) readingsync.Plan {
		t.Helper()
		plan, err := p.Sync(ctx, true)
		if err != nil || plan.Action != action {
			t.Fatalf("sync = %v, %v, want %v", plan.Action, err, action)
		}
		if got, ok, err := p.Library.Load(p.Key); err != nil || !ok || got != position(local) {
			t.Fatalf("position = %v, %v, %v, want %v", got, ok, err, position(local))
		}
		return plan
	}

	a, b := open(7), open(81)
	save(a, 5)
	check(a, readingsync.Unchanged, 5)
	check(b, readingsync.Download, 5)
	save(b, 2)
	save(a, 8)
	race := &interleavedWrite{Checked: b.Cloud.(*Checked), before: func() {
		check(a, readingsync.Unchanged, 8)
	}}
	b.Cloud = race
	review := check(b, readingsync.Conflict, 2)
	if race.writes != 1 || review.Remote == nil || review.Remote.Position != position(8) {
		t.Fatal("lost or retried a conflicting edit")
	}
	// A failure while resolving must leave the previous choice available.
	d.mu.Lock()
	d.mode = "space"
	d.mu.Unlock()
	if _, err := b.Resolve(ctx, review, true); !errors.Is(err, readingservice.Status(507)) {
		t.Fatal("expected insufficient space", err)
	}
	d.mu.Lock()
	d.mode = ""
	d.mu.Unlock()
	check(a, readingsync.Unchanged, 8)
	check(b, readingsync.Conflict, 2)
	if _, err := b.Resolve(ctx, review, true); err != nil {
		t.Fatal(err)
	}
	check(a, readingsync.Download, 2)
	check(b, readingsync.Unchanged, 2)
	d.mu.Lock()
	defer d.mu.Unlock()
	if race.writes != 3 || len(d.files) != 1 {
		t.Fatalf("unexpected requests or probe files: writes=%d objects=%d", race.writes, len(d.files))
	}
}
