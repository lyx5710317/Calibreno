package app

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Compare actual native pixels rather than duplicating color constants.
// These shots use the same render pass as the rest of the reader, leaving
// out the WebView area that the headless renderer cannot draw.
func sidebarShot(t *testing.T, v *ui.Tester, name string, widths ...int) {
	t.Helper()
	im := v.Image()
	bounds := im.Bounds()
	w := readerSidebarWidth
	if len(widths) > 0 {
		w = widths[0]
	}
	x := bounds.Max.X - w
	bar, panel := im.RGBAAt(260, 22), im.RGBAAt(x+6, 148)
	if bar.A != 255 || bar != panel {
		t.Fatalf("%s toolbar %v sidebar %v", name, bar, panel)
	}
	if dir := os.Getenv("DALIBRE_SHOTS"); dir != "" {
		f, err := os.Create(filepath.Join(dir, name+"-panel.png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, im.SubImage(image.Rect(x, 56, bounds.Max.X, bounds.Max.Y))); err != nil {
			t.Fatal(err)
		}
	}
}
