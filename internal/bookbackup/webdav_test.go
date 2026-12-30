package bookbackup

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"

	"dalibre/internal/readingservice"
	"dalibre/internal/webdav"
)

// Run with testdata/local_dav.py. Never accept an arbitrary URL or use any
// configured credentials, books or folders from the application.
func TestWebDAVInterop(t *testing.T) {
	port := os.Getenv("CALIBRENO_TEST_DAV_PORT")
	if port == "" {
		t.Skip("needs disposable loopback WebDAV server")
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	root := "http://127.0.0.1:" + port
	coarse, err := readingservice.New(root+"/coarse/", true)
	check(t, err)
	unreliable, err := webdav.New(coarse, "", "")
	check(t, err)
	probe, err := unreliable.Check(ctx)
	check(t, err)
	if probe.CanUpdate() || !errors.Is(probe.Put(ctx, "must-not-write", "", []byte("test")), webdav.ErrConditional) {
		t.Fatal("accepted a validator that missed an equal-length edit")
	}
	t.Log("coarse timestamp validator blocked")
	ep, err := readingservice.New(root+"/strong/", true)
	check(t, err)
	connect := func() Repository {
		client, err := webdav.New(ep, "", "")
		check(t, err)
		checked, err := client.Check(ctx)
		check(t, err)
		if !checked.CanUpdate() {
			t.Fatal("missing conditional writes")
		}
		return New(checked, "备份互通测试")
	}
	src, p, j, _, _ := setup(t)
	dst := library(t)
	r := connect()
	key := NewKey()
	cut, cancel := context.WithCancel(ctx)
	defer cancel()
	_, err = r.Upload(cut, src, p, key, func(int64) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	list, err := r.List(ctx)
	check(t, err)
	if len(list) != 0 {
		t.Fatal("partial backup published")
	}
	first, err := r.Upload(ctx, src, p, key, nil)
	check(t, err)
	_, err = r.Upload(ctx, src, p, key, nil)
	check(t, err)
	fresh := connect()
	list, err = fresh.List(ctx)
	check(t, err)
	if len(list) != 2 || list[1].ID != first.ID {
		t.Fatal("lost first snapshot")
	}
	view, err := fresh.Preview(ctx, dst, list[1], key)
	check(t, err)
	result, err := fresh.Restore(ctx, dst, j, view, nil)
	check(t, err)
	if len(result.Items) != 2 || result.Items[0].Book.UUID != p[0].UUID {
		t.Fatal("incomplete import")
	}
}
