package mtp

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"strings"
	"testing"

	"dalibre/internal/device"
	"dalibre/internal/device/kindle"
)

type fixture struct {
	locked, unplugged bool
	items             map[string][]object
	data              map[string]string
	reads             int
}

func (b *fixture) devices() ([]endpoint, error) {
	if b.unplugged {
		return nil, nil
	}
	return []endpoint{{"private-serial", "Kindle"}}, nil
}
func (b *fixture) withDevice(_ endpoint, fn func(session) error) error {
	if b.locked {
		return fs.ErrPermission
	}
	if b.unplugged {
		return device.ErrGone
	}
	return fn(b)
}
func (b *fixture) children(ctx context.Context, id string) ([]object, error) {
	return append([]object(nil), b.items[id]...), ctx.Err()
}
func (b *fixture) lookup(id string) (object, error) {
	for _, list := range b.items {
		for _, item := range list {
			if item.id == id {
				return item, nil
			}
		}
	}
	return object{}, fs.ErrNotExist
}
func (b *fixture) read(ctx context.Context, id string, w io.Writer) error {
	b.reads++
	_, err := io.WriteString(w, b.data[id])
	return err
}
func fixtureTree() *fixture {
	return &fixture{
		items: map[string][]object{
			"DEVICE": {{id: "s", parent: "DEVICE", name: "Internal", storage: true, folder: true, free: 123, total: 567}},
			"s":      {{id: "d", parent: "s", name: "Documents", folder: true}, {id: "unsafe", parent: "s", name: "system", folder: true}},
			"d":      {{id: "f", parent: "d", folder: true, name: "中文"}, {id: "notes", parent: "d", name: "My Clippings.txt"}, {id: "side", parent: "d", folder: true, name: "book.sdr"}, {id: "bad", parent: "d", name: "../bad.pdf"}, {id: "evil", parent: "d", name: `..\bad.pdf`}},
			"f":      {{id: "2", persistent: "b", parent: "f", name: "相同.pdf", size: 3}, {id: "1", persistent: "a", parent: "f", name: "相同.pdf", size: 3}},
			"side":   {{id: "c", parent: "side", name: "hidden.txt"}},
		}, data: map[string]string{"1": "one", "2": "two"},
	}
}
func TestReadOnlyKindle(t *testing.T) {
	ctx := t.Context()
	b := fixtureTree()
	b.locked = true
	src := &Source{driver: b}
	w := device.Watcher{Sources: []device.Source{src}, Drivers: []device.Driver{kindle.Driver{}}}
	tick := func() { src.scan(ctx); w.Scan(ctx) }
	tick()
	if src.Status().Connected != 1 || src.Status().Readable != 0 || len(w.Devices()) != 0 {
		t.Fatal("locked device was opened")
	}
	b.locked = false
	tick()
	if len(w.Devices()) != 1 || src.Status().Readable != 1 {
		t.Fatal(src.Status(), w.Errors())
	}
	d := w.Devices()[0]
	st := d.Storage()
	if !d.Info().ReadOnly || strings.Contains(d.Info().ID, "private") || len(d.Books()) != 2 || b.reads != 0 || st.LocalPath(".") != "" {
		t.Fatal(d.Info(), d.Books(), b.reads)
	}
	if _, err := d.Send(ctx, nil, nil); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	if _, err := st.Create("metadata.calibre"); !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	for _, err := range []error{st.Remove("x"), st.RemoveAll("."), st.Rename("a", "b"), st.Eject(), d.Delete(ctx, []string{"x"})} {
		if !errors.Is(err, fs.ErrPermission) {
			t.Fatal(err)
		}
	}
	if free, total, err := d.Usage(); err != nil || free != 123 || total != 567 {
		t.Fatal(free, total, err)
	}
	seen := map[string]bool{}
	for _, book := range d.Books() {
		if !strings.HasPrefix(book.LPath, "documents/中文/相同") || book.Format() != "PDF" {
			t.Fatal(book.LPath)
		}
		content, err := fs.ReadFile(st, book.LPath)
		if err != nil {
			t.Fatal(err)
		}
		seen[string(content)] = true
	}
	if !seen["one"] || !seen["two"] {
		t.Fatal(seen)
	}
	b.items["f"][1].id = "0"
	b.data["0"] = "one"
	delete(b.data, "1")
	if data, err := fs.ReadFile(st, "documents/中文/相同.pdf"); err != nil || string(data) != "one" {
		t.Fatal("transient ID changed", err)
	}
	b.items["f"][1].persistent = "changed"
	if _, err := fs.ReadFile(st, "documents/中文/相同.pdf"); !errors.Is(err, errChanged) {
		t.Fatal("accepted reused id", err)
	}
	if err := d.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.ReadFile(st, "documents/中文/相同.pdf"); err != nil {
		t.Fatal(err)
	}
	b.unplugged = true
	tick()
	if _, err := st.Open("documents/中文/相同.pdf"); !errors.Is(err, device.ErrGone) || len(w.Devices()) != 0 {
		t.Fatal(err)
	}
	b.unplugged = false
	tick()
	if len(w.Devices()) != 1 || w.Devices()[0] == d || w.Devices()[0].Info().ID != d.Info().ID {
		t.Fatal("bad reconnect")
	}
}
func TestIsolation(t *testing.T) {
	id := `\\?\USB#VID_1949&PID_0001#unique`
	if !likelyKindle(id, "Amazon Kindle") || likelyKindle(id, "Fire Kindle") || likelyKindle(id, "Phone") || likelyKindle(strings.Replace(id, "1949", "0000", 1), "Kindle") {
		t.Fatal("device matching")
	}
	b := fixtureTree()
	b.items["f"] = append(b.items["f"], object{id: "d", parent: "f", name: "loop", folder: true})
	if _, err := index(t.Context(), b, b.items["DEVICE"][0]); !errors.Is(err, fs.ErrInvalid) {
		t.Fatal(err)
	}
}
