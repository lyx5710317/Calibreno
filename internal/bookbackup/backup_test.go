package bookbackup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dalibre/internal/batch"
	"dalibre/internal/calibre"
	"dalibre/internal/readingservice"
)

type memory struct {
	objects        map[string][]byte
	writes, failAt int
	conflict       bool
}

func (m *memory) Get(ctx context.Context, name string) ([]byte, string, error) {
	b, ok := m.objects[name]
	if !ok {
		return nil, "", readingservice.Status(404)
	}
	return bytes.Clone(b), fmt.Sprintf("%q", digest(b)), ctx.Err()
}
func (m *memory) Put(ctx context.Context, name, tag string, b []byte) error {
	_, want, _ := m.Get(ctx, name)
	if m.conflict || want != tag {
		return readingservice.Status(412)
	}
	m.objects[name] = bytes.Clone(b)
	return nil
}
func (m *memory) Publish(ctx context.Context, name string, b []byte) error {
	if strings.HasPrefix(name, "block-") {
		m.writes++
		if m.failAt == m.writes {
			return readingservice.ErrNetwork
		}
	}
	if _, ok := m.objects[name]; ok {
		return readingservice.Status(412)
	}
	m.objects[name] = bytes.Clone(b)
	return nil
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func library(t *testing.T) *calibre.Library {
	t.Helper()
	l, err := calibre.Create(t.TempDir())
	check(t, err)
	t.Cleanup(func() { l.Close() })
	return l
}
func setup(t *testing.T) (*calibre.Library, Plan, *batch.Store, *memory, Repository) {
	t.Helper()
	l := library(t)
	dir := t.TempDir()
	epub := filepath.Join(dir, "first.epub")
	pdf := filepath.Join(dir, "first.pdf")
	check(t, os.WriteFile(epub, append(bytes.Repeat([]byte("x"), blockSize), []byte("private text")...), 0600))
	check(t, os.WriteFile(pdf, []byte("other edition"), 0600))
	id, err := l.AddBook(calibre.NewBook{Metadata: calibre.Metadata{Title: "旧书室", Authors: []string{"小南"}, Publisher: "测试社", Rating: 8, Tags: []string{"测试"}, Comments: "私密评论", Identifiers: map[string]string{"isbn": "9780000000001"}}, File: epub, Cover: []byte("\xff\xd8\xffprivate cover")})
	check(t, err)
	check(t, l.AddFormat(id, pdf))
	b, err := l.Book(id)
	check(t, err)
	check(t, os.WriteFile(filepath.Join(l.Dir(b), "secret.txt"), []byte("unrelated file"), 0600))
	p, err := Prepare(t.Context(), l, []int64{id})
	check(t, err)
	if len(p) != 1 || len(p[0].Files) != 4 {
		t.Fatalf("bad plan %d", len(p))
	}
	store := batch.NewStore(t.TempDir())
	t.Cleanup(store.Close)
	m := &memory{objects: map[string][]byte{}}
	return l, p, store, m, New(m, "private")
}

func TestEncryptedResumeAndFreshLibrary(t *testing.T) {
	ctx := t.Context()
	src, p, j, m, r := setup(t)
	dst := library(t)
	key := NewKey()
	m.failAt = 2
	if _, err := r.Upload(ctx, src, p, key, nil); !errors.Is(err, readingservice.ErrNetwork) {
		t.Fatal(err)
	}
	if len(m.objects) != 1 {
		t.Fatal("incomplete upload became visible")
	}
	list, err := r.List(ctx)
	check(t, err)
	if len(list) != 0 {
		t.Fatal(list)
	}
	_, err = r.Upload(ctx, src, p, key, nil)
	check(t, err)
	if m.writes != 6 {
		t.Fatalf("resume wrote %d blocks", m.writes)
	}
	s, err := r.Upload(ctx, src, p, key, nil)
	check(t, err)
	if m.writes != 6 {
		t.Fatal("duplicate upload")
	}
	for name, b := range m.objects {
		for _, private := range []string{key, "旧书室", "私密评论", "private text", "other edition", "unrelated file", "private cover", p[0].UUID} {
			if strings.Contains(name, private) || bytes.Contains(b, []byte(private)) {
				t.Fatal("plaintext leak")
			}
		}
	}
	// Start with just the space, remote objects and independently saved key.
	fresh := New(m, "private")
	list, err = fresh.List(ctx)
	check(t, err)
	if len(list) != 2 || list[0].ID != s.ID {
		t.Fatal("wrong index")
	}
	for _, bad := range []string{NewKey(), "secret", ""} {
		if _, err = fresh.Preview(ctx, dst, list[0], bad); !errors.Is(err, ErrKey) {
			t.Fatal(err)
		}
	}
	view, err := fresh.Preview(ctx, dst, list[0], key)
	check(t, err)
	var n int64
	b, err := fresh.Restore(ctx, dst, j, view, func(size int64) { n += size })
	check(t, err)
	_, total := p.Totals()
	if n != total || len(b.Items) != 2 || b.Items[0].State != batch.Added || b.Items[1].State != batch.Supplement {
		t.Fatal(n, b)
	}
	local, err := dst.BookByUUID(p[0].UUID)
	check(t, err)
	d, err := dst.Details(local)
	check(t, err)
	if local.Title != "旧书室" || local.Publisher != "测试社" || local.Rating != 8 || d.Comments != "私密评论" || d.Identifiers["isbn"] != "9780000000001" || len(d.Files) != 2 || !local.HasCover {
		t.Fatal(local, d)
	}
	for _, f := range d.Files {
		hash, _, err := calibre.FileFingerprint(f.Path)
		check(t, err)
		for _, want := range view.Entries[0].Book.Files {
			if f.Format == want.Format && hash != want.Hash {
				t.Fatal("wrong file", f.Format)
			}
		}
	}
	cover, err := os.ReadFile(dst.CoverPath(local))
	check(t, err)
	if string(cover) != "\xff\xd8\xffprivate cover" {
		t.Fatal("changed cover")
	}
	if _, err := os.Stat(filepath.Join(dst.Dir(local), "metadata.opf")); err != nil {
		t.Fatal(err)
	}
	if _, err = fresh.Restore(ctx, dst, j, view, nil); !errors.Is(err, calibre.ErrBookChanged) {
		t.Fatal("stale plan", err)
	}
}

func TestConflictPoliciesAndSelection(t *testing.T) {
	ctx := t.Context()
	src, p, j, _, r := setup(t)
	dst := library(t)
	partial := p.Select(func(_ int, format string) bool { return format == "EPUB" })
	if len(partial[0].Files) != 3 {
		t.Fatal(partial)
	}
	s, err := r.Upload(ctx, src, partial, "", nil)
	check(t, err)
	view, err := r.Preview(ctx, dst, s, "")
	check(t, err)
	_, err = r.Restore(ctx, dst, j, view, nil)
	check(t, err)
	local, err := dst.BookByUUID(p[0].UUID)
	check(t, err)
	d, err := dst.Details(local)
	check(t, err)
	check(t, os.WriteFile(d.Files[0].Path, []byte("local edit"), 0600))
	s, err = r.Upload(ctx, src, p, "", nil)
	check(t, err)
	view, err = r.Preview(ctx, dst, s, "")
	check(t, err)
	row := &view.Entries[0]
	if !row.Conflict || row.Choice != Skip || len(row.Missing) != 1 || row.Missing[0] != "PDF" || len(row.Different) != 1 || row.Different[0] != "EPUB" {
		t.Fatal(row)
	}
	if _, err = r.Restore(ctx, dst, j, view, nil); !errors.Is(err, ErrEmpty) {
		t.Fatal(err)
	}
	row.Choice = Supplement
	b, err := r.Restore(ctx, dst, j, view, nil)
	check(t, err)
	if len(b.Items) != 1 || b.Items[0].Format != "PDF" {
		t.Fatal(b)
	}
	got, err := os.ReadFile(d.Files[0].Path)
	check(t, err)
	if string(got) != "local edit" {
		t.Fatal("overwrote file")
	}
	row.Choice = Copy
	b, err = r.Restore(ctx, dst, j, view, nil)
	check(t, err)
	if b.Items[0].Book.UUID == local.UUID || b.Items[0].Book != b.Items[1].Book {
		t.Fatal("wrong copy identity")
	}
	books, err := dst.Books()
	check(t, err)
	if len(books) != 2 {
		t.Fatal(books)
	}
}

func TestFailClosed(t *testing.T) {
	ctx := t.Context()
	src, p, j, m, r := setup(t)
	dst := library(t)
	s, err := r.Upload(ctx, src, p, "", nil)
	check(t, err)
	m.conflict = true
	if _, err = r.Upload(ctx, src, p, "", nil); !errors.Is(err, readingservice.Status(412)) {
		t.Fatal(err)
	}
	list, err := r.List(ctx)
	check(t, err)
	if len(list) != 1 || list[0].ID != s.ID {
		t.Fatal("lost history")
	}
	view, err := r.Preview(ctx, dst, s, "")
	check(t, err)
	last := view.Entries[0].Book.Files[3]
	name := r.blockName(codec{}, last.Blocks[0])
	saved := m.objects[name]
	m.objects[name] = []byte("corrupt")
	if _, err = r.Restore(ctx, dst, j, view, nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err = r.Upload(ctx, src, p, "", nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	m.objects[name] = saved
	canceled, cancel := context.WithCancel(ctx)
	if _, err = r.Restore(canceled, dst, j, view, func(int64) { cancel() }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	books, err := dst.Books()
	check(t, err)
	if len(books) != 0 {
		t.Fatal("library modified")
	}
	original := m.objects[r.manifestName(s)]
	for _, change := range []func(*manifest){
		func(b *manifest) { b.Version++ },
		func(b *manifest) { b.Books[0].Files[0].Format = "../evil" },
		func(b *manifest) { b.Books[0].Files[0].Size = -1 },
		func(b *manifest) { b.Books[0].Files[0].Blocks[0] = "../../outside" },
		func(b *manifest) { b.Books[0].Files[0].Format = "DB" },
		func(b *manifest) { b.Books[0].Files[0].Format = "PDF" },
	} {
		var bad manifest
		check(t, json.Unmarshal(original, &bad))
		change(&bad)
		data, err := json.Marshal(bad)
		check(t, err)
		s.Digest = digest(data)
		m.objects[r.manifestName(s)] = data
		if _, err = r.Preview(ctx, dst, s, ""); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	if _, err = localFile(mustRoot(t, src.Root), "../outside", "bad.epub", "EPUB"); !errors.Is(err, ErrSource) {
		t.Fatal(err)
	}
	check(t, os.WriteFile(filepath.Join(src.Root, p[0].Files[0].path), []byte("changed"), 0600))
	if _, err = r.Upload(ctx, src, p, "", nil); !errors.Is(err, ErrSource) {
		t.Fatal(err)
	}
}
func mustRoot(t *testing.T, path string) *os.Root {
	r, err := os.OpenRoot(path)
	check(t, err)
	t.Cleanup(func() { r.Close() })
	return r
}

func TestReadOnlyLibraryAndLimits(t *testing.T) {
	ctx := t.Context()
	src, plan, store, m, r := setup(t)
	before := plan[0].Files[0].Size
	plan[0].Files[0].Size = (maxBlocks - 4) * blockSize
	if _, err := r.Upload(ctx, src, plan, NewKey(), nil); !errors.Is(err, readingservice.ErrSize) || len(m.objects) != 0 {
		t.Fatal("oversized manifest must fail before uploading", err)
	}
	plan[0].Files[0].Size = before
	s, err := r.Upload(ctx, src, plan, "", nil)
	check(t, err)
	l := library(t)
	ro, err := calibre.OpenReadOnly(l.Root)
	check(t, err)
	defer ro.Close()
	p, err := r.Preview(ctx, ro, s, "")
	check(t, err)
	if _, err = r.Restore(ctx, ro, store, p, nil); err == nil {
		t.Fatal("read-only library accepted new books")
	}
	books, err := l.Books()
	check(t, err)
	if len(books) > 0 {
		t.Fatal("modified read-only target")
	}
	other, err := New(m, "different").List(ctx)
	check(t, err)
	if len(other) != 0 {
		t.Fatal("crossed space boundary")
	}
}
