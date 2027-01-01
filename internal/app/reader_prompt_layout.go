//go:build !lite

package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/readingstate"
	"dalibre/internal/settings"
)

const customQuickPrefix = "custom:"

var (
	quickHome      = []string{"chapter", "foreshadow", "book", "people", "roles", "annotate"}
	quickSelection = []string{"translate", "explain", "close", "summary"}
	quickBuiltins  = slices.Concat(quickHome, quickSelection, []string{"points", "polish", "outline", "report", "explainSelection"})
)

func quickDefault(selection bool) []string {
	if selection {
		return quickSelection
	}
	return quickHome
}

type promptQuickCache struct {
	generation      uint64
	loading, failed bool
	items           map[string]readingstate.Item
	ids             []string
}

func (r *bookReader) invalidateQuickPrompts() {
	reset := func(book *bookReader) {
		book.history.quick = promptQuickCache{generation: book.history.quick.generation + 1}
		if book.win != nil && !book.closing && !book.closed {
			book.win.Invalidate()
		}
	}
	reset(r)
	for _, book := range r.a.readers.windows {
		if book != r {
			reset(book)
		}
	}
}

// List only the short labels once per reader, on demand. Prompt bodies stay
// in the store until an explicit click opens the chosen revision.
func (r *bookReader) loadQuickPrompts() {
	q := &r.history.quick
	if q.items != nil || q.loading || q.failed || r.closed || r.closing {
		return
	}
	store := r.a.readers.store
	if store == nil {
		q.failed = true
		return
	}
	q.loading = true
	generation, key := q.generation, r.positionKey()
	r.a.run(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		items, err := store.ListItems(ctx, key, readingstate.Prompt)
		r.a.post(func() {
			if r.closed || r.closing || q.generation != generation {
				return
			}
			q.loading, q.failed = false, err != nil
			if err == nil {
				q.items = make(map[string]readingstate.Item, len(items))
				for _, item := range items {
					id := customQuickPrefix + item.ID
					q.ids = append(q.ids, id)
					q.items[id] = item
				}
			}
			if r.win != nil {
				r.win.Invalidate()
			}
		})
	})
}

func (r *bookReader) orderedPrompts(layout settings.PromptLayout, selection bool) []string {
	ids := layout.Home
	if selection {
		ids = layout.Selection
	}
	defaults := quickDefault(selection)
	if ids == nil {
		return slices.Clone(defaults)
	}
	if slices.ContainsFunc(ids, func(id string) bool { return strings.HasPrefix(id, customQuickPrefix) }) {
		r.loadQuickPrompts()
	}
	available := slices.Concat(quickBuiltins, r.history.quick.ids)
	ordered := layout.Ordered(selection, available)
	return ordered[:min(len(ordered), len(defaults))]
}

func (r *bookReader) promptIDs(selection bool) []string {
	return r.orderedPrompts(r.a.settings.PromptLayout, selection)
}

func (r *bookReader) quickLabel(id string) string {
	if id == "report" && r.tools.inBook {
		return locales.ReadingBookReport()
	}
	if strings.HasPrefix(id, customQuickPrefix) {
		return r.history.quick.items[id].Title
	}
	return promptLabel(id)
}

func (r *bookReader) applyCustomQuick(id string) bool {
	if !strings.HasPrefix(id, customQuickPrefix) {
		return false
	}
	t := &r.tools
	if t.panel != sectionAI || t.cancel != nil || t.pending != nil {
		return true
	}
	if item, ok := r.history.quick.items[id]; ok {
		r.openAssistantItemKind(readingstate.Prompt, item)
	} else {
		t.message, t.bad = locales.ReadingStorageError(), true
	}
	return true
}

type promptLayoutEditor struct {
	original, draft settings.PromptLayout
	selection       bool
	message         string
}

func (r *bookReader) openPromptLayout() {
	t := &r.tools
	if t.panel != sectionAI || t.cancel != nil || t.pending != nil || t.layout != nil {
		return
	}
	t.showPrompts, t.showScope = false, false
	// Edits replace one list with a freshly ordered copy. Neither the
	// visible shortcuts nor the other list changes before Save succeeds.
	layout := r.a.settings.PromptLayout
	t.layout = &promptLayoutEditor{original: layout, draft: layout}
	r.history.quick.failed = false
	r.loadQuickPrompts()
}

func (e *promptLayoutEditor) current() *[]string {
	if e.selection {
		return &e.draft.Selection
	}
	return &e.draft.Home
}

func (r *bookReader) editPromptLayout(id string, move int) {
	e := r.tools.layout
	if e == nil || r.history.quick.loading || r.history.quick.failed {
		return
	}
	order := r.orderedPrompts(e.draft, e.selection)
	index := slices.Index(order, id)
	e.message = ""
	switch {
	case move != 0:
		j := index + move
		if index < 0 || j < 0 || j >= len(order) {
			return
		}
		order[index], order[j] = order[j], order[index]
	case index >= 0:
		order = slices.Delete(order, index, index+1)
	case len(order) >= len(quickDefault(e.selection)):
		e.message = locales.ReadingQuickLimit()
		return
	default:
		if _, ok := r.history.quick.items[id]; !ok && !slices.Contains(quickBuiltins, id) {
			return
		}
		order = append(order, id)
	}
	*e.current() = order
}

// Merge independent edits in two reader windows. A nil list and an
// explicitly hidden list differ even though slices.Equal treats them alike.
func mergePromptIDs(original, draft, current []string) ([]string, bool) {
	same := func(a, b []string) bool { return (a == nil) == (b == nil) && slices.Equal(a, b) }
	if same(original, draft) {
		return current, true
	}
	return draft, same(current, original) || same(current, draft)
}

func (r *bookReader) savePromptLayout() {
	t := &r.tools
	if t.layout == nil {
		return
	}
	s := r.a.settings
	previous := s.PromptLayout
	e := t.layout
	home, homeOK := mergePromptIDs(e.original.Home, e.draft.Home, previous.Home)
	selection, selectionOK := mergePromptIDs(e.original.Selection, e.draft.Selection, previous.Selection)
	if !homeOK || !selectionOK {
		e.message = locales.ReadingStorageError()
		return
	}
	s.PromptLayout = settings.PromptLayout{Home: home, Selection: selection}
	if err := s.Save(); err != nil {
		s.PromptLayout = previous
		t.layout.message = locales.ReadingQuickSaveError()
		return
	}
	t.layout = nil
	for _, book := range r.a.readers.windows {
		if book.win != nil && !book.closed && !book.closing {
			book.win.Invalidate()
		}
	}
}

func (r *bookReader) promptLayoutPanel(c *ui.Context) {
	t := &r.tools
	e := t.layout
	if e == nil {
		return
	}
	r.loadQuickPrompts()
	q := &r.history.quick
	order := r.orderedPrompts(e.draft, e.selection)
	ui.Column(c.Key("quick-layout")).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Padding(16).Gap(12).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			widgets.IconButton(c, icons.ChevronLeft, locales.ReadingBack(), false).OnClick(func() { t.layout = nil })
			ui.Text(c, locales.ReadingManageQuick()).FontSize(18).FontWeight(600)
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			for i, label := range []string{locales.ReadingQuickHome(), locales.ReadingSelection()} {
				selection := i == 1
				b := widgets.Button(c.Key(label), widgets.Secondary, nil, label).MinWidth(80).OnClick(func() { e.selection, e.message = selection, "" })
				if selection == e.selection {
					b.TextColor(pal().TextAccent).Background(pal().AccentSubtle)
				}
			}
			ui.Box(c).Grow(1)
			ui.Text(c, fmt.Sprintf("%d / %d", len(order), len(quickDefault(e.selection)))).FontSize(13).TextColor(pal().TextSecondary)
		})
		if q.loading {
			ui.Progress(c, -1).Height(3).Label(locales.ReadingPrompts())
		} else if q.failed {
			serviceMessage(c, locales.ReadingStorageError(), true)
		} else if e.message != "" {
			serviceMessage(c, e.message, true)
		}
		ui.Scroll(c.Key(fmt.Sprint("quick-list-", e.selection))).Grow(1).MinHeight(0).Gap(12).AlignItems(ui.Stretch).Children(func() {
			row := func(id string, index int) {
				label := r.quickLabel(id)
				picked := index >= 0
				ui.Row(c.Key(id)).Height(42).Shrink(0).Padding(0, 10).Gap(4).AlignItems(ui.Center).Background(pal().Surface).Radius(8).Children(func() {
					icon, fg := icons.Plus, pal().TextSecondary
					if picked {
						icon, fg = icons.Check, pal().TextAccent
					}
					b := ui.ButtonBase(c.Key("toggle")).Height(36).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(8).Label(label).Tooltip(label).Disabled(q.loading || q.failed).OnClick(func() { r.editPromptLayout(id, 0) })
					b.Children(func() {
						ui.Icon(c, icon).FontSize(16).TextColor(fg)
						ui.Text(c, label).FontSize(14).MinWidth(0).Shrink(1).SingleLine()
					})
					for i, name := range []string{locales.ReadingQuickUp(), locales.ReadingQuickDown()} {
						delta := 2*i - 1
						widgets.ButtonSized(c.Key(name), widgets.Ghost, nil, name, theme.ControlS).Padding(0, 6).TextColor(pal().TextSecondary).Label(name + " · " + label).Disabled(q.loading || q.failed || !picked || index+delta < 0 || index+delta >= len(order)).OnClick(func() { r.editPromptLayout(id, delta) })
					}
				})
			}
			for i, id := range order {
				row(id, i)
			}
			for _, id := range slices.Concat(q.ids, quickBuiltins) {
				if !slices.Contains(order, id) {
					row(id, -1)
				}
			}
		})
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			widgets.Button(c, widgets.Ghost, nil, locales.ReadingQuickReset()).OnClick(func() { *e.current() = nil; e.message = "" })
			ui.Box(c).Grow(1)
			widgets.Button(c, widgets.Primary, icons.Check, locales.CommonDone()).OnClick(r.savePromptLayout)
		})
	})
}
