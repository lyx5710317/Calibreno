package app

import (
	"bytes"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"dalibre/internal/calibre"
	"dalibre/internal/device"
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

func TestCoverWorkersSkipStaleRowsAndReset(t *testing.T) {
	a := newTestApp(t)
	var jobs []func()
	a.run = func(fn func()) { jobs = append(jobs, fn) }
	cc := a.covers
	ran := 0
	load := func() *ui.Bitmap { ran++; return nil }
	for i := range 200 {
		cc.enqueue(a, coverKey{id: int64(i)}, load)
	}
	if len(jobs) != coverWorkers || cc.active != coverWorkers {
		t.Fatalf("started %d jobs for 200 requests", len(jobs))
	}
	now := time.Now()
	cc.sweep(now)
	newest := coverKey{id: 199}
	if _, found := cc.lookup(newest); !found {
		t.Fatal("lost queued cover")
	}
	cc.sweep(now)
	if len(cc.waiting) != 1 || cc.waiting[0].key != newest {
		t.Fatalf("retained %d queued rows after scrolling", len(cc.waiting))
	}
	jobs[0]()
	if len(jobs) != coverWorkers+1 {
		t.Fatal("no work dispatched when a slot became available")
	}
	cc.reset()
	for _, job := range jobs[1:] {
		job()
	}
	if ran != coverWorkers+1 || cc.active != 0 || len(cc.bitmaps)+len(cc.loading) != 0 {
		t.Fatal("old jobs outlived a cache reset")
	}
}

func TestDeviceCoverEvictionAndFailedDecode(t *testing.T) {
	a := newTestApp(t)
	b := a.books[0]
	v := &deviceView{items: map[int64]device.Book{b.ID: {Thumbnail: testCoverJPEG(t, 60, 90)}}}
	a.deviceCover(v, b, 90)
	if a.deviceCover(v, b, 90) == nil || len(v.covers.loading) != 0 {
		t.Fatal("completed device thumbnail still loading")
	}
	now := time.Now()
	v.covers.sweep(now)
	v.covers.sweep(now.Add(coverKeep))
	if len(v.covers.bitmaps) != 0 {
		t.Fatal("unused device thumbnail retained")
	}
	v.items[b.ID] = device.Book{Thumbnail: []byte("bad")}
	a.deviceCover(v, b, 90)
	if len(v.covers.loading) != 0 || len(v.covers.bitmaps) != 1 {
		t.Fatal("invalid thumbnail must not be retried every frame")
	}
}

func TestCoverBudgetProtectsVisibleAndEvictsOldest(t *testing.T) {
	now := time.Now()
	cc := coverCache{gen: 2, bitmaps: make(map[coverKey]*cachedCover)}
	bmp := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 512, 512)))
	const count = coverBudget/(512*512*4) + 6
	for i := range count {
		use := coverUse{1, now.Add(time.Duration(i-count) * time.Millisecond)}
		if i == 0 {
			use.gen = cc.gen
		}
		cc.bitmaps[coverKey{id: int64(i)}] = &cachedCover{bmp: bmp, coverUse: use}
	}
	cc.sweep(now)
	for i := range count {
		_, ok := cc.bitmaps[coverKey{id: int64(i)}]
		if ok != (i == 0 || i > 6) {
			t.Fatalf("unexpected eviction for %d, remaining %d", i, len(cc.bitmaps))
		}
	}
}

func TestFailedCoverRetriesAfterCooldown(t *testing.T) {
	a := newTestApp(t)
	cc := a.covers
	k := coverKey{id: 1}
	cc.enqueue(a, k, func() *ui.Bitmap { return nil })
	due := cc.bitmaps[k].retryAt
	cc.sweep(due.Add(-time.Millisecond))
	if bmp, hit := cc.lookup(k); !hit || bmp != nil {
		t.Fatal("failure was not cached")
	}
	cc.sweep(due)
	if _, hit := cc.lookup(k); hit {
		t.Fatal("failure should expire even while visible")
	}
	cc.enqueue(a, k, func() *ui.Bitmap { return ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 8, 8))) })
	if bmp, hit := cc.lookup(k); !hit || bmp == nil {
		t.Fatal("repaired cover was not loaded")
	}
}
