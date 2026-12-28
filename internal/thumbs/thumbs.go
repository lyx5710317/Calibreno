// Package thumbs makes small copies of cover images, kept on disk, so a
// grid of hundreds of covers decodes kilobytes instead of megabytes.
package thumbs

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/image/draw"
)

const maxCoverPixels = 24_000_000

// A burst of visible covers can queue many jobs. Limit full-size source
// decodes so a few large covers cannot exhaust memory while scrolling.
var coverDecoders = make(chan struct{}, 2)

// Cache stores thumbnails in a folder.
type Cache struct{ Dir string }

// New uses the user's cache folder.
func New() (*Cache, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(base, "Dalibre", "thumbs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Cache{Dir: dir}, nil
}

// Load returns a thumbnail of src at most size pixels on either side.
// A nil Cache reads the source without storing a thumbnail on disk.
func (c *Cache) Load(src string, size int) (image.Image, error) {
	if size <= 0 {
		return nil, fmt.Errorf("invalid thumbnail size %d", size)
	}
	st, err := os.Stat(src)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("cover is not a regular file: %s", src)
	}
	var dst string
	if c != nil {
		sum := sha1.Sum(fmt.Appendf(nil, "%s|%d|%d|%d", src, st.ModTime().UnixNano(), st.Size(), size))
		dst = filepath.Join(c.Dir, hex.EncodeToString(sum[:10])+".jpg")
		if img, err := decode(dst, size); err == nil {
			return img, nil
		}
	}

	coverDecoders <- struct{}{}
	defer func() { <-coverDecoders }()
	img, err := decode(src, size)
	if err == nil && dst != "" {
		c.store(dst, img)
	}
	return img, err
}

func decode(src string, size int) (image.Image, error) {
	f, err := os.Open(src)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Decode(f, size)
}

// Decode applies the same pixel and thumbnail limits to files and device
// covers. The caller owns the reader.
func Decode(f io.ReadSeeker, size int) (image.Image, error) {
	if size <= 0 {
		return nil, fmt.Errorf("invalid thumbnail size %d", size)
	}
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxCoverPixels/cfg.Height {
		return nil, fmt.Errorf("cover dimensions exceed the supported size: %d × %d", cfg.Width, cfg.Height)
	}
	if _, err := f.Seek(0, 0); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	if longest := max(b.Dx(), b.Dy()); longest > size {
		w := max(1, int(int64(b.Dx())*int64(size)/int64(longest)))
		h := max(1, int(int64(b.Dy())*int64(size)/int64(longest)))
		small := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.CatmullRom.Scale(small, small.Bounds(), img, b, draw.Src, nil)
		return small, nil
	}
	return img, nil
}

// Storing on disk is optional. A read-only cache does not prevent drawing.
func (c *Cache) store(dst string, img image.Image) {
	tmp, err := os.CreateTemp(c.Dir, "thumb-*")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	err = jpeg.Encode(tmp, img, &jpeg.Options{Quality: 88})
	if closeErr := tmp.Close(); err == nil && closeErr == nil {
		_ = os.Rename(tmp.Name(), dst)
	}
}
