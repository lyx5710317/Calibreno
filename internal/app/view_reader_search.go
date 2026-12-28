package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/readingai"
)

func (r *bookReader) lookupForm(c *ui.Context) {
	t := &r.tools
	s := &t.lookup
	widgets.Overline(c, locales.ReadingQuery())
	input := ui.TextInput(c.Key("query"), &s.query).Label(locales.ReadingQuery()).Placeholder(locales.ReadingQueryHint())
	if s.focus {
		input.Focus()
		s.focus = false
	}
	ui.Checkbox(c, &s.whole, locales.ReadingAllowUnread())
	if s.whole {
		serviceMessage(c, locales.ReadingLookupWide(), true)
	} else {
		serviceMessage(c, locales.ReadingLookupHint(), false)
	}
	label := locales.ReadingFindHits()
	if strings.TrimSpace(s.query) == "" {
		label = locales.ReadingSample()
	}
	ui.Row(c).Gap(theme.Space8).Children(func() {
		widgets.Button(c, widgets.Secondary, nil, locales.ReadingBack()).OnClick(func() {
			query := s.query
			t.clearMaterial()
			t.lookup.query = query
			t.focusQuestion = true
		})
		widgets.Button(c, widgets.Primary, nil, label).Grow(1).OnClick(r.searchBook)
	})
}

func (r *bookReader) evidenceCard(c *ui.Context) {
	t := &r.tools
	s := &t.lookup
	if t.material.Partial {
		serviceMessage(c, locales.ReadingPartialHits(), true)
	}
	ui.Row(c.Key("tasks")).Gap(theme.Space4).Wrap().Children(func() {
		for _, mode := range []readingai.Mode{readingai.Ask, readingai.Characters, readingai.Outline, readingai.Report} {
			variant := widgets.Secondary
			if t.mode == mode {
				variant = widgets.Primary
			}
			widgets.ButtonSized(c.Key(mode), variant, nil, assistantMode(mode), theme.ControlS).OnClick(func() {
				t.mode = mode
				t.focusQuestion = true
			})
		}
	})
	readerCard(c.Key("hits"), func() {
		readerPager(c.Key("passages"), locales.ReadingPart(), s.index, len(s.hits.Sources), func(i int) { s.index = i })
		src := s.hits.Sources[s.index]
		ui.Row(c.Key("jump")).AlignItems(ui.Center).Children(func() {
			ui.Text(c, fmt.Sprintf("%s %d", locales.ReadingSection(), src.Section)).FontSize(12).TextColor(pal().TextSecondary).Grow(1)
			widgets.ButtonSized(c, widgets.Ghost, nil, locales.ReadingCheckHit(), theme.ControlS).OnClick(func() { r.visitCitation(src.Locator) })
		})
		ui.Text(c.Key(s.index), src.Text).FontSize(13).Selectable()
		ui.Checkbox(c.Key(fmt.Sprintf("pick/%d", s.index)), &s.include[s.index], locales.ReadingIncludeHit())
	})
	ui.Row(c.Key("count")).Gap(theme.Space4).AlignItems(ui.Center).Children(func() {
		ui.Text(c, fmt.Sprintf("%s %d / %d", locales.ReadingSelectedHits(), len(s.selected()), len(s.include))).FontSize(13).Grow(1).TextColor(pal().TextSecondary)
		widgets.ButtonSized(c, widgets.Secondary, nil, locales.ReadingFindAgain(), theme.ControlS).OnClick(t.beginLookup)
	})
}

func (r *bookReader) reviewEvidence(c *ui.Context) {
	t := &r.tools
	if !t.preview.material.Scope.IsSearch() {
		return
	}
	src := t.preview.origins[t.reviewIndex]
	ui.Row(c.Key("origin")).AlignItems(ui.Center).Children(func() {
		ui.Text(c, fmt.Sprintf("[%d] %s %d", t.reviewIndex+1, locales.ReadingSection(), src.Section)).FontSize(12).TextColor(pal().TextSecondary).Grow(1)
		widgets.ButtonSized(c, widgets.Ghost, nil, locales.ReadingCheckHit(), theme.ControlS).OnClick(func() { r.visitCitation(src.Locator) })
	})
}
