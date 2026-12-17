package thumbs

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadRecoversFromUnreadableCache(t *testing.T) {
	cache := &Cache{Dir: t.TempDir()}
	src := filepath.Join(t.TempDir(), "cover.png")
	writePNG(t, src, 400, 100)
	check := func(cache *Cache) {
		t.Helper()
		img, err := cache.Load(src, 100)
		if err != nil {
			t.Fatal(err)
		}
		if bounds := img.Bounds(); bounds.Dx() != 100 || bounds.Dy() != 25 {
			t.Fatalf("thumbnail bounds: %v", bounds)
		}
	}
	check(cache)
	entries, err := os.ReadDir(cache.Dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("cached thumbnails: %v, %v", entries, err)
	}
	cached := filepath.Join(cache.Dir, entries[0].Name())
	if err := os.WriteFile(cached, []byte("corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	check(cache)
	if _, err := decode(cached, 100); err != nil {
		t.Fatalf("corrupt thumbnail was not replaced: %v", err)
	}
	check(&Cache{Dir: cached}) // an unwritable cache path still draws the cover
	check(nil)
}

func TestLoadRejectsOversizedCoverHeader(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	// Enlarge IHDR without creating a large bitmap on disk in the test.
	binary.BigEndian.PutUint32(data[16:20], 5000)
	binary.BigEndian.PutUint32(data[20:24], 5000)
	binary.BigEndian.PutUint32(data[29:33], crc32.ChecksumIEEE(data[12:29]))
	path := filepath.Join(t.TempDir(), "oversized.png")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	var cache *Cache
	if img, err := cache.Load(path, 100); img != nil || err == nil || !strings.Contains(err.Error(), "cover dimensions") {
		t.Fatalf("oversized cover returned %v, %v", img, err)
	}
}

func writePNG(t *testing.T, path string, w, h int) {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}
