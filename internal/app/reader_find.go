package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/readingtext"
)

const findPageSize = 40

type findHit struct {
	Text, Locator, Range, Before, After, Chapter string
	Section                                      int
}
type findPage struct {
	Total int
	Hits  []findHit
}
type bookFind struct {
	active, focus, restoreHidden, fold bool
	query, request, problem            string
	offset, selected, pending          int
	page                               findPage
	cancel                             context.CancelFunc
	list                               ui.ListState
}

func (f *bookFind) stop() {
	if f.cancel != nil {
		f.cancel()
		f.cancel = nil
	}
	f.request = ""
}

func (r *bookReader) openFind() {
	if r.state.Status != readerReady || r.state.FixedLayout || r.closed || r.closing || r.notes.editing() {
		return
	}
	if r.tools.panel != 0 {
		r.hideTools()
	}
	if r.tools.panel != 0 {
		return
	}
	if !r.find.active {
		r.find = bookFind{active: true, restoreHidden: !r.showContents, fold: true, selected: -1}
	}
	r.showContents, r.showLayout, r.find.focus = true, false, true
	r.focusReaderControls()
}

func (r *bookReader) closeFind() {
	if !r.find.active {
		return
	}
	r.showContents = !r.find.restoreHidden
	r.find.stop()
	r.find = bookFind{}
}

func decodeFindPage(raw string, offset int) (findPage, error) {
	var p findPage
	if len(raw) > 4<<20 || len(raw) == 0 || raw[0] != '{' || json.Unmarshal([]byte(raw), &p) != nil ||
		offset < 0 || p.Total < offset || p.Total > 64<<20 || len(p.Hits) != min(findPageSize, p.Total-offset) || p.Hits == nil {
		return findPage{}, readingtext.ErrNoText
	}
	for _, h := range p.Hits {
		if h.Section < 1 || !readingtext.ValidLocator(h.Locator) || !readingtext.IsTextRange(h.Range) ||
			strings.TrimSpace(h.Text) == "" || utf8.RuneCountInString(h.Text) > 120 ||
			len(h.Chapter) > 1024 || len(h.Before)+len(h.After) > 512 {
			return findPage{}, readingtext.ErrNoText
		}
	}
	return p, nil
}

// This path never touches a model or its context. Discard stale replies at
// the window as well as cancelling the independent renderer task.
func (r *bookReader) requestFind(offset, step int) {
	f := &r.find
	f.stop()
	f.page, f.list, f.selected, f.pending, f.offset, f.problem = findPage{}, ui.ListState{}, -1, step, offset, ""
	query := strings.TrimSpace(f.query)
	if query == "" || !f.active {
		return
	}
	if utf8.RuneCountInString(query) > 120 {
		f.problem = locales.ReaderFindLong()
		return
	}
	eval, key := r.evaluate, r.positionKey()
	if eval == nil {
		f.problem = locales.ReaderFindFailed()
		return
	}
	id := rand.Text()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	f.request, f.cancel = id, cancel
	args, _ := json.Marshal([]any{id, query, f.fold, offset})
	r.a.run(func() {
		if step == 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(250 * time.Millisecond):
			}
		}
		stop := context.AfterFunc(ctx, func() {
			cleanup, end := context.WithTimeout(context.Background(), time.Second)
			defer end()
			_, _ = eval(cleanup, fmt.Sprintf("globalThis.calibrenoReader?.cancelFind(%q)", id))
		})
		result, err := eval(ctx, "globalThis.calibrenoReader?.findInBook(..."+string(args)+")")
		stop()
		raw, _ := result.(string)
		page, parseErr := decodeFindPage(raw, offset)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		cancel()
		r.a.post(func() {
			if r.closed || r.closing || r.positionKey() != key || f.request != id {
				return
			}
			f.cancel, f.request = nil, ""
			if err != nil || parseErr != nil {
				f.problem = locales.ReaderFindFailed()
			} else {
				f.page = page
				if f.pending != 0 && len(page.Hits) > 0 && r.tools.panel == 0 {
					i := 0
					if f.pending < 0 {
						i = len(page.Hits) - 1
					}
					r.visitFind(i)
				}
			}
			f.pending = 0
			if r.win != nil {
				r.win.Invalidate()
			}
		})
	})
}

func (r *bookReader) stepFind(step int) {
	f := &r.find
	if f.cancel != nil {
		f.pending = step
		return
	}
	if f.page.Total == 0 {
		return
	}
	target := f.offset + f.selected + step
	if f.selected < 0 && step < 0 {
		target = f.page.Total - 1
	}
	target = (target + f.page.Total) % f.page.Total
	offset := target / findPageSize * findPageSize
	if offset != f.offset {
		r.requestFind(offset, step)
		return
	}
	r.visitFind(target - offset)
}

func (r *bookReader) visitFind(i int) {
	f := &r.find
	if i < 0 || i >= len(f.page.Hits) || !f.active {
		return
	}
	f.problem = ""
	f.selected = i
	f.list.ScrollTo(i, ui.Center)
	hit := f.page.Hits[i]
	args, _ := json.Marshal([]string{hit.Locator, hit.Range, hit.Text})
	r.action("visitFind(..." + string(args) + ")")
}

func (r *bookReader) findPanel(c *ui.Context) {
	f := &r.find
	ui.Column(c).Padding(12, 12, 8, 12).Gap(6).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			input := ui.TextInput(c.Key("query"), &f.query).Grow(1).MinWidth(0).Label(locales.ReaderFind()).Placeholder(locales.ReaderFind())
			if f.focus {
				input.Focus()
				f.focus = false
			}
			if input.Changed() {
				r.requestFind(0, 0)
			}
			composing := input.Composing()
			input.ObserveInput(func(e ui.InputEvent) {
				if e.Kind == ui.InputCompose {
					composing = e.Text != ""
				} else if e.Kind == ui.InputText {
					composing = false
				}
			})
			input.OnTextKey(func(k ui.TextKey) bool {
				if k.Key != ui.KeyEnter || (k.Mods != 0 && k.Mods != ui.Shift) {
					return false
				}
				if composing {
					return true
				}
				step := 1
				if k.Mods == ui.Shift {
					step = -1
				}
				if k.Text() != f.query {
					f.query = k.Text()
					r.requestFind(0, step)
				} else {
					r.stepFind(step)
				}
				return true
			})
			widgets.IconButton(c.Key("back"), icons.X, locales.ReadingBack(), false).OnClick(r.closeFind)
		})
		was := f.fold
		ui.Checkbox(c, &f.fold, locales.ReaderFindVariants())
		if was != f.fold {
			r.requestFind(0, 0)
		}
		if f.cancel != nil {
			ui.Progress(c, -1).Height(3).Label(locales.ReaderFind())
			return
		}
		if f.problem != "" {
			ui.Text(c, f.problem).FontSize(12).TextColor(pal().TextSecondary)
			return
		}
		if f.page.Total == 0 {
			if strings.TrimSpace(f.query) != "" {
				ui.Text(c, locales.ReadingNoResults()).FontSize(13).TextColor(pal().TextSecondary)
			}
			return
		}
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			count := locales.GetBooksResultCount(f.page.Total)
			if f.selected >= 0 {
				count = fmt.Sprintf("%d / %d", f.offset+f.selected+1, f.page.Total)
			}
			ui.Text(c, count).Grow(1).FontSize(12).TextColor(pal().TextSecondary)
			widgets.IconButton(c.Key("prev"), icons.ChevronLeft, locales.ReaderFindPrevious(), false).OnClick(func() { r.stepFind(-1) })
			widgets.IconButton(c.Key("next"), icons.ChevronRight, locales.ReaderFindNext(), false).OnClick(func() { r.stepFind(1) })
		})
	})
	if len(f.page.Hits) == 0 {
		return
	}
	ui.List(c.Key("results"), &f.list, len(f.page.Hits), func(i int) {
		h := f.page.Hits[i]
		if i == 0 || h.Section != f.page.Hits[i-1].Section || h.Chapter != f.page.Hits[i-1].Chapter {
			title := h.Chapter
			if title == "" {
				title = fmt.Sprintf("%s %d", locales.ReaderFindGroup(), h.Section)
			}
			ui.Text(c.Key("chapter"), title).FontSize(12).FontWeight(600).SingleLine().TextColor(pal().TextSecondary).Margin(8, 6, 2, 6)
		}
		s := h.Before + "【" + h.Text + "】" + h.After
		row := ui.ButtonBase(c.Key("result")).Radius(theme.RadiusSM).Padding(6, 8).Label(s).Tooltip(s).Selected(f.selected == i)
		if f.selected == i {
			row.Background(pal().Selected)
		} else if row.Hovered() {
			row.Background(pal().Hover)
		}
		row.OnClick(func() { r.visitFind(i) }).Children(func() { ui.Text(c, s).FontSize(13).MaxLines(3).Grow(1).MinWidth(0) })
	}).Grow(1).MinHeight(0).Gap(2).Padding(0, 8, 12, 8).AlignItems(ui.Stretch)
}
