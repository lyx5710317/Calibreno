package app

import (
	"hash/fnv"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/calibre"
	"dalibre/internal/thumbs"
)

type coverKey struct {
	id     int64
	mod    int64
	height int
}

// coverKeep is how long a cover stays decoded once no build draws it:
// scrolling back within it shows the cover at once; later, it loads again
// from its thumbnail in the background.
const (
	coverKeep  = 3 * time.Second
	coverRetry = 30 * time.Second
	// Soft per-cache limit for decoded RGBA pixels. Visible covers take priority.
	coverBudget = 64 << 20
)

// The disk cache already limits large decodes. Bound file opens, cache
// hits, device thumbnails and callbacks before dispatching workers too.
const coverWorkers = 4

type coverRequest struct {
	key  coverKey
	use  *coverUse
	load func() *ui.Bitmap
}

// coverUse is when a cover was last asked for: the build and the time.
type coverUse struct {
	gen  int
	seen time.Time
}

// cachedCover holds a decoded cover, or a failed load, and its last use.
type cachedCover struct {
	bmp     *ui.Bitmap
	retryAt time.Time
	coverUse
}

func (e *cachedCover) bytes() int64 {
	if e.bmp == nil {
		return 0
	}
	w, h := e.bmp.Size()
	return int64(w) * int64(h) * 4
}

// coverCache holds decoded covers, made from small thumbnails on disk. It
// keeps only those the window drew lately, so a library of thousands of
// books holds about as many decoded covers as fit on the screen.
type coverCache struct {
	thumbs  *thumbs.Cache
	bitmaps map[coverKey]*cachedCover
	loading map[coverKey]*coverUse
	active  int
	waiting []coverRequest
	// gen counts the window's builds; sweeping says a later build is
	// asked for, to sweep again.
	gen      int
	sweeping bool
}

func newCoverCache() *coverCache {
	tc, _ := thumbs.New()
	return &coverCache{thumbs: tc}
}

// sweep starts a build of the window: it drops the covers no build drew
// for coverKeep, and reports whether others it didn't draw remain.
func (cc *coverCache) sweep(now time.Time) (undrawn bool) {
	// Queue entries not requested in the last frame have scrolled away.
	cc.waiting = slices.DeleteFunc(cc.waiting, func(r coverRequest) bool {
		if cc.loading[r.key] != r.use {
			return true
		}
		if r.use.gen != cc.gen {
			delete(cc.loading, r.key)
			return true
		}
		return false
	})
	var total int64
	for k, e := range cc.bitmaps {
		switch {
		case e.bmp == nil && !now.Before(e.retryAt):
			delete(cc.bitmaps, k)
			continue
		case e.gen == cc.gen:
			e.seen = now
		case now.Sub(e.seen) >= coverKeep:
			delete(cc.bitmaps, k)
			continue
		default:
			undrawn = true
		}
		total += e.bytes()
	}
	if total > coverBudget && undrawn {
		var idle []coverKey
		for k, e := range cc.bitmaps {
			if e.gen != cc.gen && e.bmp != nil {
				idle = append(idle, k)
			}
		}
		slices.SortFunc(idle, func(a, b coverKey) int { return cc.bitmaps[a].seen.Compare(cc.bitmaps[b].seen) })
		for _, k := range idle {
			if total <= coverBudget {
				break
			}
			total -= cc.bitmaps[k].bytes()
			delete(cc.bitmaps, k)
		}
	}
	cc.gen++
	return undrawn
}

// sweepCovers sweeps the cover cache as a build starts and, while covers
// it didn't draw remain, has the window build again once they are due, so
// they go even when nothing else changes.
func (a *App) sweepCovers() {
	now := time.Now()
	a.covers.beginFrame(a, now)
	if a.dev != nil && a.dev.view != nil {
		a.dev.view.covers.beginFrame(a, now)
	}
}

func (cc *coverCache) beginFrame(a *App, now time.Time) {
	if !cc.sweep(now) || cc.sweeping {
		return
	}
	cc.sweeping = true
	time.AfterFunc(coverKeep, func() { a.post(func() { cc.sweeping = false }) })
}

func (cc *coverCache) forget(id int64) {
	for k := range cc.bitmaps {
		if k.id == id {
			delete(cc.bitmaps, k)
		}
	}
	for k := range cc.loading {
		if k.id == id {
			delete(cc.loading, k)
		}
	}
}

func (cc *coverCache) reset() {
	clear(cc.bitmaps)
	clear(cc.loading)
	cc.waiting = nil
	// Active jobs still own their slots until their callbacks run.
}

// cover returns the book's cover at about height pixels, or nil while it
// loads or when the book has none.
func (a *App) cover(b *calibre.Book, height int) *ui.Bitmap {
	if !b.HasCover || a.lib == nil {
		return nil
	}
	cc := a.covers
	k := coverKey{b.ID, b.LastModified.UnixNano(), height}
	if bmp, found := cc.lookup(k); found {
		return bmp
	}
	src, cache := a.lib.CoverPath(b), cc.thumbs
	cc.enqueue(a, k, func() *ui.Bitmap {
		if img, err := cache.Load(src, height); err == nil {
			return ui.NewBitmap(img)
		}
		return nil
	})
	return nil
}

func (cc *coverCache) lookup(k coverKey) (*ui.Bitmap, bool) {
	if e := cc.bitmaps[k]; e != nil {
		e.gen = cc.gen
		return e.bmp, true
	}
	if u := cc.loading[k]; u != nil {
		*u = coverUse{cc.gen, time.Now()}
		return nil, true
	}
	return nil, false
}

func (cc *coverCache) enqueue(a *App, k coverKey, load func() *ui.Bitmap) {
	if cc.loading == nil {
		cc.loading = make(map[coverKey]*coverUse)
		cc.bitmaps = make(map[coverKey]*cachedCover)
	}
	use := &coverUse{cc.gen, time.Now()}
	cc.loading[k] = use
	cc.waiting = append(cc.waiting, coverRequest{k, use, load})
	cc.dispatch(a)
}

// Only the UI thread modifies the queue. Newer rows take priority over
// earlier requests during a fling. The load closure owns its inputs.
func (cc *coverCache) dispatch(a *App) {
	for cc.active < coverWorkers && len(cc.waiting) != 0 {
		i := len(cc.waiting) - 1
		r := cc.waiting[i]
		cc.waiting[i] = coverRequest{}
		cc.waiting = cc.waiting[:i]
		if cc.loading[r.key] != r.use {
			continue
		}
		cc.active++
		a.run(func() {
			bmp := r.load()
			a.post(func() {
				cc.active--
				if cc.loading[r.key] == r.use {
					delete(cc.loading, r.key)
					e := &cachedCover{bmp: bmp, coverUse: *r.use}
					if bmp == nil {
						// Retry transient failures on a future redraw, without polling.
						e.retryAt = time.Now().Add(coverRetry)
					}
					cc.bitmaps[r.key] = e
				}
				cc.dispatch(a)
			})
		})
	}
}

// tone is a generated cover's colors: background and ink.
type tone struct{ bg, fg ui.Color }

var tones = []tone{
	{ui.Hex("#1F2A44"), ui.Hex("#EFE6D2")}, // ink
	{ui.Hex("#B4553A"), ui.Hex("#FBEDE3")}, // clay
	{ui.Hex("#46583A"), ui.Hex("#ECEEDD")}, // moss
	{ui.Hex("#2B6474"), ui.Hex("#E3F0F1")}, // sea
	{ui.Hex("#572C4C"), ui.Hex("#F4E4EE")}, // plum
	{ui.Hex("#E6D9BF"), ui.Hex("#2A2420")}, // sand
}

func toneOf(title string) tone {
	h := fnv.New32a()
	h.Write([]byte(title))
	return tones[h.Sum32()%uint32(len(tones))]
}

// coverView draws the book's cover in a w×h box: the image when there is
// one, else a typographic cover in a tone derived from the title.
func (a *App) coverView(c *ui.Context, b *calibre.Book, w, h float32, small bool) ui.Element {
	return coverOf(c, b, a.cover(b, int(h*2)), w, h, small)
}

// coverOf draws the cover in a w×h box from bmp, or a typographic one
// when bmp is nil.
func coverOf(c *ui.Context, b *calibre.Book, bmp *ui.Bitmap, w, h float32, small bool) ui.Element {
	return coverObi(c, b, bmp, w, h, small, "")
}

// coverObi is coverOf wearing the obi of the reader the book is on;
// reader "" for none. A typographic cover's title moves up above the obi;
// an image is covered by it, as by a real one.
func coverObi(c *ui.Context, b *calibre.Book, bmp *ui.Bitmap, w, h float32, small bool, reader string) ui.Element {
	if small {
		reader = ""
	}
	box := ui.Box(c).Size(w, h).Radius(2, 4, 4, 2).Clip().Shadow(0, 1, 1, 0, ui.RGBA(26, 23, 18, 0.12)).Shadow(0, 6, 14, -4, ui.RGBA(26, 23, 18, 0.16))
	if bmp != nil {
		box.Children(func() {
			ui.Image(c, bmp).Fill().Fit(ui.Cover)
			spine(c, small)
			if reader != "" {
				widgets.ReaderObi(c, reader, w)
			}
		})
		return box
	}
	tn := toneOf(b.Title)
	box.Background(tn.bg)
	if small {
		box.Children(func() {
			ui.Box(c).Absolute().Left(w*0.2).Top(h*0.7).Size(w*0.4, 1).Background(tn.fg.Alpha(0.7))
			ui.Box(c).Absolute().Left(w*0.2).Top(h*0.78).Size(w*0.55, 1).Background(tn.fg.Alpha(0.5))
			spine(c, true)
		})
		return box
	}
	scale := w / theme.CoverW
	bottom := float32(theme.Space12)
	if reader != "" {
		bottom += widgets.ObiHeight
	}
	box.Padding(theme.Space12*scale, theme.Space12*scale, bottom*scale, theme.Space16*scale).Justify(ui.SpaceBetween).Children(func() {
		author := strings.ToUpper(strings.Join(b.Authors, ", "))
		ui.Text(c, author).Font(theme.FontMono).FontSize(8 * scale).LetterSpacing(1 * scale).TextColor(tn.fg.Alpha(0.75)).MaxLines(2)
		ui.Column(c).Gap(theme.Space8 * scale).Children(func() {
			ui.Box(c).Size(16*scale, 1.5).Background(tn.fg.Alpha(0.6))
			ui.Text(c, b.Title).FontWeight(600).FontSize(15 * scale).FixedLineHeight(19 * scale).LetterSpacing(-0.1 * scale).TextColor(tn.fg).MaxLines(5)
		})
		spine(c, false)
		if reader != "" {
			widgets.ReaderObi(c, reader, w)
		}
	})
	return box
}

// spine shades the left edge, as a book's binding.
func spine(c *ui.Context, small bool) {
	w := float32(6)
	if small {
		w = 2
	}
	ui.Box(c).Absolute().Left(0).Top(0).Bottom(0).Width(w).PassThrough().LinearGradient(ui.LinearGradient{
		Angle: 90,
		Stops: []ui.GradientStop{{Color: ui.RGBA(0, 0, 0, 0.22), At: 0}, {Color: ui.RGBA(255, 255, 255, 0.10), At: 0.6}, {Color: ui.Transparent, At: 1}},
	})
}
