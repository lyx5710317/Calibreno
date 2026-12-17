package readingsync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"dalibre/internal/readingservice"
	"dalibre/internal/readingstate"
	"dalibre/internal/webdav"
)

var _ Store = (*webdav.Checked)(nil)

type cloud struct {
	name   string
	body   []byte
	writes int
}

func (c *cloud) Get(_ context.Context, name string) ([]byte, string, error) {
	if c.name != name {
		return nil, "", readingservice.Status(404)
	}
	return c.body, fmt.Sprintf("\"%d\"", c.writes), nil
}
func (c *cloud) Put(ctx context.Context, name, etag string, data []byte) error {
	_, current, _ := c.Get(ctx, name)
	if etag != current {
		return readingservice.Status(412)
	}
	c.writes++
	c.name, c.body = name, data
	return nil
}
func pos(chapter int) readingstate.Position {
	return readingstate.Position{Locator: fmt.Sprintf("epubcfi(/6/%d!/4/2)", chapter*2), Fraction: float64(chapter) / 10}
}

var testID = Identity{"paired space", "book-uuid", "epub", strings.Repeat("a", 64)}

func TestTwoDevices(t *testing.T) {
	ctx := t.Context()
	a, b := NewID(), NewID()
	s := &cloud{}
	later, earlier, different := pos(8), pos(2), pos(9)
	plan, err := Inspect(ctx, s, testID, nil, &later)
	if err != nil || plan.Action != Upload {
		t.Fatal(err, plan.Action)
	}
	synced, err := plan.Publish(ctx, a, later)
	if err != nil || synced.Action != Unchanged || s.writes != 1 {
		t.Fatal(err)
	}
	if bytes.Contains(s.body, []byte(testID.Space)) || bytes.Contains(s.body, []byte(testID.BookUUID)) {
		t.Fatal("sent local identifiers")
	}
	base := synced.Remote
	plan, err = Inspect(ctx, s, testID, nil, nil)
	if err != nil || plan.Action != Download || plan.Remote.Position != later {
		t.Fatal(err)
	}
	plan, err = Inspect(ctx, s, testID, nil, &earlier)
	if err != nil || plan.Action != Conflict {
		t.Fatal("first pairing overwrote existing position", err)
	}
	stale, err := Inspect(ctx, s, testID, base, &different)
	if err != nil || stale.Action != Upload {
		t.Fatal(err)
	}
	back, err := Inspect(ctx, s, testID, base, &earlier)
	if err != nil || back.Action != Upload {
		t.Fatal(err)
	}
	if _, err = back.Publish(ctx, b, different); !errors.Is(err, ErrChanged) || s.writes != 1 {
		t.Fatal("ignored local changes", err)
	}
	updated, err := back.Publish(ctx, b, earlier)
	if err != nil || updated.Remote.Parent != base.Revision || updated.Remote.Device != b {
		t.Fatal(err)
	}
	plan, err = Inspect(ctx, s, testID, base, &later)
	if err != nil || plan.Action != Download || plan.Remote.Position != earlier {
		t.Fatal("lost backwards reading", err)
	}
	raced, err := stale.Publish(ctx, a, different)
	if err != nil || raced.Action != Conflict || s.writes != 2 || raced.Remote.Position != earlier {
		t.Fatal("failed to re-read conflict", err)
	}
	if _, err = raced.Publish(ctx, a, different); err == nil || s.writes != 2 {
		t.Fatal("overwrote conflict")
	}
	plan, err = Inspect(ctx, s, testID, base, &earlier)
	if err != nil || plan.Action != Unchanged {
		t.Fatal("repeat sync", err)
	}
	id := testID
	id.Fingerprint = strings.Repeat("b", 64)
	plan, err = Inspect(ctx, s, id, nil, nil)
	if err != nil || plan.Remote != nil || plan.Action != Unchanged {
		t.Fatal("merged different files", err)
	}
}

func TestBadRecord(t *testing.T) {
	ctx := t.Context()
	s := &cloud{}
	local := pos(2)
	p, err := Inspect(ctx, s, testID, nil, &local)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.Publish(ctx, NewID(), local); err != nil {
		t.Fatal(err)
	}
	body := string(s.body)
	for _, bad := range []string{body + "{}", strings.Replace(body, `"schema":1`, `"schema":2`, 1),
		strings.Replace(body, `,"fraction":0.2`, "", 1), strings.Replace(body, "0.2", "1.3", 1),
		strings.Replace(body, "epubcfi", "https://untrusted", 1), strings.Replace(body, testID.Fingerprint, strings.Repeat("c", 64), 1)} {
		s.body = []byte(bad)
		if _, err = Inspect(ctx, s, testID, nil, &local); !errors.Is(err, ErrRecord) {
			t.Fatal("accepted malformed record", bad, err)
		}
	}
}
