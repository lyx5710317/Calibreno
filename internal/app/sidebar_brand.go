package app

import (
	_ "embed"

	"github.com/egoist/mygo/ui"

	"dalibre/internal/app/theme"
)

//go:embed assets/brand-mark.png
var brandMarkPNG []byte

//go:embed assets/sidebar-wordmark.png
var sidebarWordmarkPNG []byte

//go:embed assets/sidebar-wordmark-dark.png
var sidebarWordmarkDarkPNG []byte

var (
	brandMarkBitmap     = decodeBrandBitmap(brandMarkPNG)
	sidebarWordmark     = decodeBrandBitmap(sidebarWordmarkPNG)
	sidebarWordmarkDark = decodeBrandBitmap(sidebarWordmarkDarkPNG)
)

func decodeBrandBitmap(data []byte) *ui.Bitmap {
	bitmap, err := ui.DecodeBitmap(data)
	if err != nil {
		panic(err)
	}
	return bitmap
}

func brandMark(c *ui.Context, size float32, onDarkSurface bool) {
	mark := ui.Box(c).Size(size, size).AccessHidden(true)
	if onDarkSurface {
		mark.Radius(size / 4).Background(ui.Hex("#ffffff"))
	}
	mark.Draw(func(p *ui.Painter, r ui.Rect) {
		// Show the symbol at small sizes using the source pixels around it.
		source := ui.Rect{X: 315, Y: 268, W: 440, H: 466}
		height := r.H * 2 / 3
		width := height * source.W / source.H
		p.ImageRegion(brandMarkBitmap, source, ui.Rect{
			X: r.X + (r.W-width)/2, Y: r.Y + (r.H-height)/2,
			W: width, H: height,
		}, ui.ImageOptions{})
	})
}

func sidebarBrand(c *ui.Context) {
	wordmark := sidebarWordmark
	if pal().Dark {
		wordmark = sidebarWordmarkDark
	}
	ui.Box(c).Padding(theme.Space12, theme.Space16, theme.Space32, theme.Space16).
		AlignItems(ui.Center).DragWindow().Children(func() {
		ui.Image(c, wordmark).Size(152, 32).Fit(ui.Contain).Label(Name)
	})
}
