package app

import (
	"bytes"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"dalibre/internal/calibre"
)

// A cover stays decoded while builds draw it and for coverKeep after,
// then goes, so scrolling through a large library doesn't keep every
// cover it passed (#25).
func TestCoverCacheDropsUndrawnCovers(t *testing.T) {
	a := newTestApp(t)
	b := a.books[0]
	f, err := os.Create(a.lib.CoverPath(b))
	if err != nil {
		t.Fatal(err)
	}
	jpeg.Encode(f, image.NewRGBA(image.Rect(0, 0, 60, 90)), nil)
	f.Close()
	b.HasCover = true

	cc := a.covers
	now := time.Now()
	a.cover(b, 80) // loads
	cc.sweep(now)
	if a.cover(b, 80) == nil {
		t.Fatal("cover didn't load")
	}
	// Drawn in this build, then not in the next ones.
	cc.sweep(now.Add(time.Second))
	if undrawn := cc.sweep(now.Add(time.Second + coverKeep - time.Millisecond)); !undrawn || len(cc.bitmaps) != 1 {
		t.Fatalf("dropped before coverKeep: undrawn %v, %d cached", undrawn, len(cc.bitmaps))
	}
	if undrawn := cc.sweep(now.Add(time.Second + coverKeep)); undrawn || len(cc.bitmaps) != 0 {
		t.Fatalf("kept after coverKeep: undrawn %v, %d cached", undrawn, len(cc.bitmaps))
	}
	// One drawn in every build stays however long it shows.
	a.cover(b, 80)
	for i := range 5 {
		a.cover(b, 80)
		cc.sweep(now.Add(time.Duration(i) * coverKeep))
	}
	if len(cc.bitmaps) != 1 {
		t.Fatalf("a cover drawn in every build went")
	}
}

func TestSwitchingLibraryClearsCoverAndSelection(t *testing.T) {
	a := newTestApp(t)
	root := filepath.Join(t.TempDir(), "Other library")
	other, err := calibre.Create(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	epub := filepath.Join(t.TempDir(), "book.epub")
	if err := os.WriteFile(epub, []byte("example"), 0o644); err != nil {
		t.Fatal(err)
	}
	id, err := other.AddBook(calibre.NewBook{File: epub, Metadata: calibre.Metadata{Title: "Second cover"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := other.SetCover(id, testCoverJPEG(t, 90, 60)); err != nil {
		t.Fatal(err)
	}
	second, err := other.Book(id)
	if err != nil {
		t.Fatal(err)
	}
	first := a.byID[id]
	if err := os.WriteFile(a.lib.CoverPath(first), testCoverJPEG(t, 60, 90), 0o644); err != nil {
		t.Fatal(err)
	}
	first.HasCover, first.LastModified = true, second.LastModified
	a.cover(first, 90)
	firstBitmap := a.cover(first, 90)
	if firstBitmap == nil {
		t.Fatal("first cover did not load")
	}
	a.syncCur(a.visible())
	a.cur = 0

	a.openLibrary(root)
	if a.lib.Root != root || a.current() != nil || a.curList != nil {
		t.Fatalf("old selection survived switching libraries: ID %d, %d rows", a.curID, len(a.curList))
	}
	second = a.byID[id]
	a.cover(second, 90)
	bitmap := a.cover(second, 90)
	if bitmap == nil || bitmap == firstBitmap {
		t.Fatal("switching libraries did not load the new cover")
	}
	if w, h := bitmap.Size(); w != 90 || h != 60 {
		t.Fatalf("new cover size = %d × %d", w, h)
	}
}

func TestInvalidatedCoverDoesNotRestoreOldLoad(t *testing.T) {
	a := newTestApp(t)
	b := a.books[0]
	b.HasCover = true
	if err := os.WriteFile(a.lib.CoverPath(b), testCoverJPEG(t, 60, 90), 0o644); err != nil {
		t.Fatal(err)
	}
	var workers []func()
	a.run = func(work func()) { workers = append(workers, work) }
	a.cover(b, 90)
	a.covers.forget(b.ID)
	a.cover(b, 90)
	if len(workers) != 2 {
		t.Fatalf("queued %d cover loads", len(workers))
	}
	workers[0]()
	if len(a.covers.bitmaps) != 0 || len(a.covers.loading) != 1 {
		t.Fatal("old load overwrote the cache after invalidation")
	}
	workers[1]()
	if a.cover(b, 90) == nil {
		t.Fatal("the new load did not complete")
	}
}

func testCoverJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
