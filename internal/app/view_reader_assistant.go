package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
	"dalibre/internal/settings"
)

func assistantMode(mode readingai.Mode) string {
	switch mode {
	case readingai.Ask:
		return locales.ReadingAsk()
	case readingai.Summarize:
		return locales.ReadingSummary()
	case readingai.Translate:
		return locales.ReadingTranslate()
	case readingai.CloseRead:
		return locales.ReadingCloseRead()
	case readingai.KeyPoints:
		return locales.ReadingKeyPoints()
	}
	return locales.ReadingExplain()
}

func assistantCard(c *ui.Context, body func()) {
	ui.Column(c).Gap(theme.Space8).Padding(theme.Space16).Radius(theme.RadiusMD).Border(1, pal().BorderSubtle).Background(pal().Surface).AlignItems(ui.Stretch).Children(body)
}

func assistantPager(c *ui.Context, label string, index, total int, change func(int)) {
	if total < 2 {
		return
	}
	ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
		prev, next := locales.ReadingPrevPart(), locales.ReadingNextPart()
		if label == locales.ReadingTurn() {
			prev, next = locales.ReadingPrevTurn(), locales.ReadingNextTurn()
		}
		widgets.IconButton(c.Key("prev"), icons.ChevronLeft, prev, false).Disabled(index == 0).OnClick(func() { change(index - 1) })
		ui.Text(c, fmt.Sprintf("%s %d / %d", label, index+1, total)).Grow(1).TextAlign(ui.Center).FontSize(12)
		widgets.IconButton(c.Key("next"), icons.ChevronRight, next, false).Disabled(index+1 >= total).OnClick(func() { change(index + 1) })
	})
}

func (r *bookReader) assistantPanel(c *ui.Context, conf settings.ReadingService) {
	t := &r.tools
	// Independent scroll positions keep a long preview from hiding the next answer.
	key := fmt.Sprintf("%s/%t/%t/%d/%d/%s", t.shelf, t.preview != nil, t.cancel != nil, t.turn, t.reviewIndex, t.item.ID)
	ui.Scroll(c.Key(key)).Grow(1).MinHeight(0).Padding(theme.Space20).Gap(theme.Space12).AlignItems(ui.Stretch).Children(func() {
		switch {
		case t.cancel != nil:
			if t.saving {
				ui.Progress(c, -1).Height(3).Label(locales.ReadingSaveHistory())
				return
			}
			r.waitTool(c, r.stopAssistant)
			if t.preview != nil {
				serviceMessage(c, strings.TrimSpace(locales.ReadingResponding()+" "+t.progress), false)
			}
			if t.streaming != "" {
				ui.Text(c, t.streaming).FontSize(14).Selectable()
			}
		case t.shelf != "":
			r.assistantShelf(c)
		case t.preview != nil:
			r.assistantReview(c)
		default:
			ui.Row(c).Gap(theme.Space6).Wrap().Children(func() {
				widgets.ButtonSized(c, widgets.Secondary, nil, locales.ReadingHistory(), theme.ControlS).OnClick(func() { r.browseAssistant(readingstate.Conversation) })
				widgets.ButtonSized(c, widgets.Secondary, nil, locales.ReadingNotes(), theme.ControlS).OnClick(func() { r.browseAssistant(readingstate.Note) })
				if t.source.Locator != "" {
					widgets.ButtonSized(c, widgets.Ghost, nil, locales.ReadingNewChat(), theme.ControlS).OnClick(t.resetAssistant)
				}
			})
			if t.answer.Text != "" {
				r.assistantAnswer(c)
			}
			if !conf.Enabled {
				serviceMessage(c, locales.ReadingDisabled(), false)
				widgets.Button(c, widgets.Secondary, icons.Settings, locales.ReadingConnect()).OnClick(r.openToolSettings)
			} else if t.answer.Text == "" {
				r.assistantSelection(c, conf)
			}
		}
	})
	if t.message != "" {
		ui.Column(c).Padding(theme.Space8, theme.Space20).AlignItems(ui.Stretch).Children(func() { serviceMessage(c, t.message, t.bad) })
	}
	if t.cancel != nil || t.shelf != "" || !conf.Enabled || t.source.Locator == "" || t.isNote {
		return
	}
	if t.preview == nil && len(t.thread.Turns) > 0 && t.turn != len(t.thread.Turns)-1 {
		return
	}
	widgets.Hairline(c)
	ui.Column(c.Key("compose")).Padding(theme.Space12, theme.Space20).Gap(theme.Space8).AlignItems(ui.Stretch).Children(func() {
		if t.preview != nil {
			if len(t.thread.Turns) == 0 {
				ui.Checkbox(c, &t.keep, locales.ReadingSaveHistory())
			}
			ui.Row(c).Gap(theme.Space8).Children(func() {
				widgets.Button(c, widgets.Secondary, nil, locales.ReadingEdit()).OnClick(func() { t.preview = nil })
				widgets.Button(c, widgets.Primary, icons.Send, locales.ReadingSend()).Grow(1).OnClick(r.sendQuestion)
			})
			return
		}
		label := locales.ReadingQuestion()
		if len(t.thread.Turns) > 0 {
			label = locales.ReadingFollowUp()
		}
		ui.Row(c).Gap(theme.Space4).AlignItems(ui.Center).Children(func() {
			ui.Text(c, label).FontSize(13).FontWeight(600).Grow(1)
			widgets.ButtonSized(c, widgets.Ghost, nil, locales.ReadingPrompts(), theme.ControlS).OnClick(func() { r.browseAssistant(readingstate.Prompt) })
			if strings.TrimSpace(t.question) != "" {
				widgets.ButtonSized(c, widgets.Ghost, nil, locales.ReadingSavePrompt(), theme.ControlS).OnClick(func() { r.saveAssistantItem(readingstate.Prompt) })
			}
		})
		_, height := c.Size()
		if height < 600 {
			ui.TextArea(c.Key(label), &t.question).Lines(1, 2).Label(label)
		} else {
			ui.TextArea(c.Key(label), &t.question).Lines(2, 4).Label(label)
			serviceMessage(c, locales.ReadingReviewHint(), false)
		}
		widgets.Button(c, widgets.Primary, icons.Send, locales.ReadingPreview()).Disabled(strings.TrimSpace(t.source.Text) == "" || (!t.allParts && t.mode == readingai.Ask && strings.TrimSpace(t.question) == "")).OnClick(r.reviewQuestion)
	})
}

func (r *bookReader) assistantSelection(c *ui.Context, conf settings.ReadingService) {
	t := &r.tools
	serviceMessage(c, locales.ReadingModel()+" · "+conf.Model, false)
	ui.Row(c).Gap(theme.Space8).Children(func() {
		widgets.Button(c, widgets.Secondary, nil, locales.ReadingSelection()).Grow(1).OnClick(func() { r.readPassage(false, 0) })
		widgets.Button(c, widgets.Secondary, nil, locales.ReadingChapter()).Grow(1).OnClick(func() { r.readPassage(true, -1) })
	})
	if t.source.Locator == "" {
		if t.message == "" {
			serviceMessage(c, locales.ReadingNoText(), false)
		}
		return
	}
	if t.source.Parts > 1 {
		assistantPager(c.Key("part"), locales.ReadingPart(), t.source.Part, t.source.Parts, func(index int) {
			if len(t.parts) > 0 {
				t.parts[t.source.Part] = t.source
				t.source = t.parts[index]
			} else {
				r.readPassage(t.chapter, index)
			}
		})
		if len(t.parts) > 0 {
			ui.Checkbox(c, &t.allParts, locales.ReadingSummaryAll())
		}
		if !t.allParts {
			serviceMessage(c, locales.ReadingOnlyPart(), false)
		}
	}
	if len(t.thread.Sources) > 1 {
		serviceMessage(c, locales.ReadingDigestHint(), false)
	} else {
		labeled(c, locales.ReadingExcerpt(), func() {
			ui.TextArea(c.Key(t.source.Part), &t.source.Text).Lines(3, 5).Label(locales.ReadingSource())
		})
	}
	if t.source.Chapter != "" {
		ui.Text(c, t.source.Chapter).FontSize(12).TextColor(pal().TextSecondary).MaxLines(2)
	}
	if t.allParts {
		return
	}
	modes := []readingai.Mode{readingai.Explain, readingai.Translate, readingai.Summarize, readingai.CloseRead, readingai.KeyPoints, readingai.Ask}
	for _, row := range [][]readingai.Mode{modes[:3], modes[3:]} {
		ui.Row(c.Key(row[0])).Gap(theme.Space6).Children(func() {
			for _, mode := range row {
				variant := widgets.Secondary
				if t.mode == mode {
					variant = widgets.Primary
				}
				widgets.ButtonSized(c.Key(mode), variant, nil, assistantMode(mode), theme.ControlS).Grow(1).Basis(0).MinWidth(0).OnClick(func() { t.mode = mode })
			}
		})
	}
}

func (r *bookReader) assistantReview(c *ui.Context) {
	t := &r.tools
	v := t.preview.request.Preview()
	serviceSummary(c, v.Endpoint, v.Model+" · "+assistantMode(v.Mode))
	if v.Question != "" {
		ui.Text(c, v.Question).Selectable().FontSize(14).FontWeight(600).TextColor(pal().TextAccent)
	}
	if v.Requests > 1 {
		ui.Text(c, fmt.Sprintf("%s · %d", locales.ReadingChapterBatch(), v.Requests)).FontWeight(600).FontSize(13)
		serviceMessage(c, locales.ReadingBatchHint(), false)
	} else if len(v.Sources) > 1 {
		serviceMessage(c, locales.ReadingDigestHint(), false)
	}
	if len(v.History) > 0 {
		widgets.Overline(c, locales.ReadingHistorySent())
		serviceMessage(c, locales.ReadingContextHint(), false)
		for i, h := range v.History {
			assistantCard(c.Key(i), func() {
				ui.Text(c, strings.TrimSpace(assistantMode(h.Mode)+" "+h.Question)).FontSize(13).TextColor(pal().TextAccent).Selectable()
				ui.Text(c, h.Answer).FontSize(13).Selectable()
			})
		}
	}
	assistantPager(c.Key("review"), locales.ReadingPart(), t.reviewIndex, len(v.Sources), func(i int) { t.reviewIndex = i })
	source := v.Sources[t.reviewIndex]
	widgets.Overline(c, fmt.Sprintf("%s [%d]", locales.ReadingSource(), source.ID))
	assistantCard(c.Key("source"), func() { ui.Text(c, source.Text).FontSize(13).Selectable() })
}
