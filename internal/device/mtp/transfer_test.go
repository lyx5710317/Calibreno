package mtp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dalibre/internal/device"
	"dalibre/internal/device/kindle"
)

type writableFixture struct {
	*fixture
	creates, deletes            int
	corrupt, fail, ignoreDelete bool
}

func (w *writableFixture) withWrite(ep endpoint, fn func(writeSession) error) error {
	return w.withDevice(ep, func(session) error { return fn(w) })
}
func (w *writableFixture) create(ctx context.Context, parent, name string, size int64, r io.Reader) (string, error) {
	w.creates++
	if w.fail {
		return "", device.ErrGone
	}
	body, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	id := fmt.Sprint("new", w.creates)
	w.items[parent] = append(w.items[parent], object{id: id, parent: parent, name: name, size: size, persistent: "uid-" + id, deletable: true})
	if w.corrupt {
		body[0] ^= 1
	}
	w.data[id] = string(body)
	return id, ctx.Err()
}
func (w *writableFixture) removeOne(id string) error {
	w.deletes++
	if w.ignoreDelete {
		return nil
	}
	for i, f := range w.items["d"] {
		if f.id == id {
			w.items["d"] = append(w.items["d"][:i], w.items["d"][i+1:]...)
			delete(w.data, id)
			return nil
		}
	}
	return fs.ErrNotExist
}

func transferFixture(t *testing.T) (*writableFixture, device.Device, device.Upload, string) {
	t.Helper()
	w := &writableFixture{fixture: fixtureTree()}
	w.items["DEVICE"][0].writable = true
	src := &Source{driver: w}
	src.scan(t.Context())
	st, err := src.Storages()
	if err != nil || len(st) != 1 {
		t.Fatal(st, err)
	}
	work := t.TempDir()
	drv := kindle.Driver{BackupDir: filepath.Join(work, "kindle-backups")}
	d, err := drv.Open(t.Context(), st[0])
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(work, "test.txt")
	if err = os.WriteFile(file, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	item := device.Upload{File: file, Book: device.Book{Title: "中文测试"}}
	return w, d, item, kindle.RemovedBooksDir(drv.BackupDir)
}
func TestTransferVerifiedRemoval(t *testing.T) {
	w, d, item, backup := transferFixture(t)
	ctx := t.Context()
	p := d.(device.Portable)
	if !p.SupportsTransfer() || !d.Info().ReadOnly {
		t.Fatal(d.Info())
	}
	if _, err := d.Send(ctx, []device.Upload{item}, nil); !errors.Is(err, fs.ErrPermission) || w.creates != 0 {
		t.Fatal(err)
	}
	p.EnableTransfer(true)
	original := d.Books()[0].LPath
	if d.Info().ReadOnly || device.CanRemove(d, []string{original}) {
		t.Fatal("unprotected original")
	}
	progress := 0
	sent, err := d.Send(ctx, []device.Upload{item}, func(n int) { progress = n })
	if err != nil || len(sent) != 1 || progress != 1 || len(d.Books()) != 3 {
		t.Fatal(sent, err)
	}
	lp := sent[0].LPath
	if !p.CanRemove(lp) || !strings.HasPrefix(lp, "documents/") || w.data["new1"] != "sample" {
		t.Fatal(lp)
	}
	if err := d.Delete(ctx, []string{lp, original}); !errors.Is(err, fs.ErrPermission) || w.deletes != 0 {
		t.Fatal(err)
	}
	side := strings.TrimSuffix(filepath.Base(lp), ".txt") + ".sdr"
	w.items["d"] = append(w.items["d"], object{name: side, parent: "d", id: "extra", folder: true})
	if err := d.Delete(ctx, []string{lp}); !errors.Is(err, ErrProtected) || w.deletes != 0 {
		t.Fatal(err)
	}
	w.items["d"] = w.items["d"][:len(w.items["d"])-1]
	w.data["new1"] = "change"
	if err := d.Delete(ctx, []string{lp}); !errors.Is(err, ErrBackup) || w.deletes != 0 {
		t.Fatal(err)
	}
	w.data["new1"] = "sample"
	if err := d.Delete(ctx, []string{lp}); err != nil || w.deletes != 1 || len(d.Books()) != 2 || p.CanRemove(lp) {
		t.Fatal(err)
	}
	copies, err := filepath.Glob(filepath.Join(backup, "book-*", "*.txt"))
	if err != nil || len(copies) != 1 {
		t.Fatal(copies, err)
	}
	if b, err := os.ReadFile(copies[0]); err != nil || string(b) != "sample" {
		t.Fatal(err, string(b))
	}
	d.Close()
	if !d.Info().ReadOnly {
		t.Fatal("did not return to read-only")
	}
}
func TestTransferRejectsUnsafeWrite(t *testing.T) {
	w, d, item, _ := transferFixture(t)
	st := d.Storage().(*storage)
	ctx := t.Context()
	for _, name := range []string{"../x.txt", "a/b.txt", ".x.txt", "My Clippings.txt", "BOOK.txt", "x.pdf"} {
		if _, err := st.PutBook(ctx, name, item.File); err == nil {
			t.Fatal(name)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := st.PutBook(canceled, "x.txt", item.File); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	w.items["DEVICE"][0].free = 1
	if _, err := st.PutBook(ctx, "x.txt", item.File); !errors.Is(err, ErrSpace) || w.creates != 0 {
		t.Fatal(err)
	}
	w.items["DEVICE"][0].free = 100
	w.fail = true
	if _, err := st.PutBook(ctx, "x.txt", item.File); !errors.Is(err, device.ErrGone) {
		t.Fatal(err)
	}
	w.fail = false
	w.corrupt = true
	if _, err := st.PutBook(ctx, "x.txt", item.File); !errors.Is(err, ErrVerify) || st.CanRemove("documents/x.txt") || w.deletes != 0 {
		t.Fatal(err)
	}
	w.corrupt = false
	if _, err := st.PutBook(ctx, "y.txt", item.File); err != nil {
		t.Fatal(err)
	}
	w.ignoreDelete = true
	if err := st.RemoveVerified(ctx, "documents/y.txt", t.TempDir()); !errors.Is(err, ErrVerify) {
		t.Fatal(err)
	}
}

func TestTransferReconnectProtectsPreviousBooks(t *testing.T) {
	w, d, item, backup := transferFixture(t)
	ctx := t.Context()
	src := &Source{driver: w, current: []device.Storage{d.Storage()}}
	d.(device.Portable).EnableTransfer(true)
	sent, err := d.Send(ctx, []device.Upload{item}, nil)
	if err != nil {
		t.Fatal(err)
	}
	lp := sent[0].LPath
	if !device.CanRemove(d, []string{lp}) {
		t.Fatal("missing receipt")
	}
	w.unplugged = true
	src.scan(ctx)
	if !d.Info().ReadOnly || device.CanRemove(d, []string{lp}) {
		t.Fatal("unplugged session remained writable")
	}
	w.unplugged = false
	src.scan(ctx)
	stores, err := src.Storages()
	if err != nil || len(stores) != 1 {
		t.Fatal(err)
	}
	drv := kindle.Driver{BackupDir: filepath.Join(filepath.Dir(backup), "kindle-backups")}
	again, err := drv.Open(ctx, stores[0])
	if err != nil {
		t.Fatal(err)
	}
	if !again.Info().ReadOnly || len(again.Books()) != 3 {
		t.Fatal(again.Info())
	}
	again.(device.Portable).EnableTransfer(true)
	if err := again.Delete(ctx, []string{lp}); !errors.Is(err, fs.ErrPermission) || w.deletes != 0 {
		t.Fatal("old permission survived reconnect", err)
	}
}

func TestTransferProtectsChangedObjects(t *testing.T) {
	w, d, item, _ := transferFixture(t)
	ctx := t.Context()
	d.(device.Portable).EnableTransfer(true)
	sent, err := d.Send(ctx, []device.Upload{item}, nil)
	if err != nil {
		t.Fatal(err)
	}
	lp := sent[0].LPath
	idx := len(w.items["d"]) - 1
	original := w.items["d"][idx]
	w.items["d"][idx].persistent = "changed"
	if err := d.Delete(ctx, []string{lp}); !errors.Is(err, ErrProtected) {
		t.Fatal(err)
	}
	w.items["d"][idx] = original
	w.items["d"][idx].deletable = false
	if err := d.Delete(ctx, []string{lp}); !errors.Is(err, ErrProtected) {
		t.Fatal(err)
	}
	w.items["d"][idx] = original
	w.items["d"] = append(w.items["d"], object{parent: "d", name: original.name + ".sdr", folder: true, id: "annotations"})
	if err := d.Delete(ctx, []string{lp}); !errors.Is(err, ErrProtected) || w.deletes != 0 {
		t.Fatal(err)
	}
}
