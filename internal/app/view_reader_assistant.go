package app

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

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
	case readingai.Characters:
		return locales.ReadingCharacters()
	case readingai.Outline:
		return locales.ReadingOutline()
	case readingai.Report:
		return locales.ReadingReport()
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

func (m assistantMaterial) label() string {
	var name string
	switch m.Scope {
	case readingai.ReadSoFar, readingai.WholeBook:
		name = locales.ReadingThroughPage()
		if m.Scope == readingai.WholeBook {
			name = locales.ReadingAllBook()
		}
		if m.Sample {
			name += " · " + locales.ReadingSampled()
		} else {
			name += " · " + locales.ReadingMatched()
		}
	case readingai.Page:
		name = locales.ReadingPage()
	case readingai.Selection:
		name = locales.ReadingSelection()
	case readingai.Chapter:
		name = locales.ReadingChapter()
	case readingai.Section:
		name = locales.ReadingSection()
	case readingai.ChapterPart:
		name = locales.ReadingChapterPart()
	case readingai.Digest:
		name = locales.ReadingDigest()
	default:
		name = locales.ReadingScopeCount()
	}
	if m.Parts > 1 {
		name += fmt.Sprintf(" %d/%d", m.Part, m.Parts)
	}
	return name
}

func (m assistantMaterial) sizeLabel(count int) string {
	return fmt.Sprintf("%s · %d %s", m.label(), count, locales.ReadingChars())
}

func (t *readerTools) materialSize() int {
	if t.material.Scope.IsSearch() {
		size := 0
		for _, src := range t.lookup.selected() {
			size += utf8.RuneCountInString(src.Text)
		}
		return size
	}
	if len(t.digest) != 0 {
		n := 0
		for _, src := range t.digest {
			n += utf8.RuneCountInString(src.Text)
		}
		return n
	}
	n := utf8.RuneCountInString(t.source.Text)
	if t.allParts {
		for i, part := range t.parts {
			if i != t.source.Part {
				n += utf8.RuneCountInString(part.Text)
			}
		}
	}
	return n
}

func (r *bookReader) assistantPanel(c *ui.Context, conf settings.ReadingService) {
	t := &r.tools
	if t.shelf != "" {
		ui.Scroll(c.Key("shelf/" + string(t.shelf))).Grow(1).MinHeight(0).Padding(theme.Space16).Gap(theme.Space12).AlignItems(ui.Stretch).Children(func() {
			if t.cancel == nil {
				r.assistantShelf(c)
			} else {
				r.waitTool(c, r.stopAssistant)
			}
			serviceMessage(c, t.message, t.bad)
		})
		return
	}
	busy := t.cancel != nil
	locked := busy || t.preview != nil
	ui.Row(c.Key("navigation")).Padding(theme.Space8, theme.Space16).Gap(theme.Space6).AlignItems(ui.Center).Wrap().Children(func() {
		widgets.ButtonSized(c, widgets.Secondary, nil, locales.ReadingLookup(), theme.ControlS).Disabled(locked || t.lookup.open).OnClick(t.beginLookup)
		widgets.ButtonSized(c, widgets.Secondary, nil, locales.ReadingHistory(), theme.ControlS).Disabled(locked).OnClick(func() { r.browseAssistant(readingstate.Conversation) })
		widgets.ButtonSized(c, widgets.Secondary, nil, locales.ReadingNotes(), theme.ControlS).Disabled(locked).OnClick(func() { r.showNotes() })
		if len(t.thread.Turns) > 0 || t.source.Locator != "" || t.question != "" {
			widgets.ButtonSized(c, widgets.Ghost, nil, locales.ReadingNewChat(), theme.ControlS).Disabled(locked).OnClick(func() {
				keep := t.keep
				t.resetAssistant()
				t.keep, t.focusQuestion = keep, true
			})
		}
	})
	// A stable scroll handle survives opening notes, hiding the panel and
	// streaming. Follow output only while the reader is at the bottom.
	if busy && t.scroll.Y >= t.scroll.MaxY-1 {
		t.scroll.Y = math.MaxFloat32
	}
	// Keep the results pager at the top, independent of the conversation's
	// scroll-to-bottom behavior. Collapsing the sources restores the thread.
	evidence := t.material.Scope.IsSearch() && (t.expanded || t.preview != nil) && !busy
	scrollKey := "conversation"
	if evidence {
		scrollKey = fmt.Sprintf("evidence/%t/%d/%d", t.preview != nil, t.lookup.index, t.reviewIndex)
	}
	scroll := ui.Scroll(c.Key(scrollKey)).Grow(1).MinHeight(0).Padding(theme.Space12, theme.Space20).Gap(theme.Space12).AlignItems(ui.Stretch)
	if !evidence {
		scroll.TrackScroll(&t.scroll)
	}
	scroll.Children(func() {
		if !evidence {
			for i, turn := range t.thread.Turns {
				ui.Column(c.Key(i)).Gap(theme.Space8).AlignItems(ui.Stretch).Children(func() { r.assistantAnswer(c, turn, i, !locked) })
			}
		}
		if t.preview != nil && (len(t.thread.Turns) == 0 || evidence) {
			v := t.preview.request.Preview()
			widgets.Overline(c, t.preview.material.label())
			readerCard(c.Key("frozen"), func() {
				readerPager(c.Key("frozen-parts"), locales.ReadingPart(), t.reviewIndex, len(v.Sources), func(i int) { t.reviewIndex = i })
				r.reviewEvidence(c)
				txt := ui.Text(c, v.Sources[t.reviewIndex].Text).Selectable().FontSize(13)
				if !t.reviewDetails {
					txt.MaxLines(6)
				}
			})
			if v.Question != "" {
				q := ui.Text(c, v.Question).Selectable().FontSize(14).FontWeight(600).TextColor(pal().TextAccent)
				if !t.reviewDetails {
					q.MaxLines(3)
				}
			}
		}
		if busy && t.preview != nil && t.streaming != "" {
			readerCard(c.Key("stream"), func() { ui.Text(c, t.streaming).FontSize(14).Selectable() })
		}
		if locked {
			return
		}
		if len(t.thread.Turns) == 0 && t.source.Locator == "" {
			ui.Text(c, r.book.Title).FontSize(15).FontWeight(600).MaxLines(2)
			if t.lookup.open {
				serviceMessage(c, locales.ReadingLookupIntro(), false)
			} else {
				if saved, ok := r.notes.summaries[r.state.ActiveHref]; ok {
					widgets.ButtonSized(c, widgets.Secondary, icons.BookOpen, locales.ReadingCurrentSummary(), theme.ControlS).OnClick(func() {
						if r.enterNotes() {
							r.notes.direct = true
							r.openNote(saved)
						}
					})
				}
				serviceMessage(c, locales.ReadingDraftHint(), false)
			}
		}
		if t.source.Locator != "" && t.expanded {
			r.assistantSelection(c)
		}
	})
	if t.message != "" {
		ui.Column(c).Padding(theme.Space6, theme.Space16).AlignItems(ui.Stretch).Children(func() { serviceMessage(c, t.message, t.bad) })
	}
	widgets.Hairline(c)
	composer := ui.Column(c.Key("compose")).Padding(theme.Space12, theme.Space16).Gap(theme.Space8).AlignItems(ui.Stretch)
	if _, h := c.Size(); h < 600 {
		composer.Padding(theme.Space6, theme.Space16).Gap(theme.Space4)
	}
	composer.Children(func() {
		switch {
		case t.saving:
			ui.Progress(c, -1).Height(3).Label(locales.ReadingSaveHistory())
		case busy:
			// Keep the current step next to Stop even while reading an older turn.
			if t.preview != nil {
				status := t.progress
				if status == "" {
					status = locales.ReadingResponding()
				}
				serviceMessage(c, status, false)
			}
			r.waitTool(c, r.stopAssistant)
		case t.preview != nil:
			r.assistantReview(c)
		case t.lookup.open:
			r.lookupForm(c)
		default:
			r.assistantComposer(c, conf)
		}
	})
}

func (r *bookReader) assistantComposer(c *ui.Context, conf settings.ReadingService) {
	t := &r.tools
	_, height := c.Size()
	if t.source.Locator != "" {
		ui.Row(c.Key("attached")).Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
			title := t.activeMaterial().sizeLabel(t.materialSize())
			if t.expanded || t.material.Scope.IsSearch() {
				title += " · " + assistantMode(t.mode)
			} else {
				title += " · " + shortReadingTitle(t.source.Text)
			}
			ui.Text(c, title).FontSize(12).TextColor(pal().TextAccent).SingleLine().MinWidth(0).Grow(1)
			label := locales.ReadingExpand()
			if t.expanded {
				label = locales.ReadingCollapse()
			}
			widgets.ButtonSized(c, widgets.Ghost, nil, label, theme.ControlS).OnClick(func() {
				t.expanded = !t.expanded
				if t.expanded {
					t.scroll.Y = math.MaxFloat32
				}
			})
			widgets.IconButton(c.Key("detach"), icons.X, locales.ReadingDetach(), false).OnClick(t.clearMaterial)
		})
	}
	if !t.material.Scope.IsSearch() {
		ui.Row(c.Key("scope")).Gap(theme.Space4).AlignItems(ui.Center).Wrap().Children(func() {
			widgets.ButtonSized(c, widgets.Secondary, nil, locales.ReadingSelection(), theme.ControlS).OnClick(func() { r.readPassage(false, 0) })
			widgets.ButtonSized(c, widgets.Secondary, nil, locales.ReadingPage(), theme.ControlS).OnClick(r.readVisiblePage)
			widgets.ButtonSized(c, widgets.Secondary, nil, locales.ReadingChapter(), theme.ControlS).OnClick(func() { r.readPassage(true, -1) })
			widgets.ButtonSized(c, widgets.Ghost, nil, locales.ReadingPrompts(), theme.ControlS).OnClick(func() { r.browseAssistant(readingstate.Prompt) })
		})
	}
	turns := t.thread.Turns
	searchNext := t.source.Locator == "" && len(turns) > 0 && turns[len(turns)-1].Material.Scope.IsSearch()
	label := locales.ReadingQuestion()
	if searchNext {
		label = locales.ReadingSearchQuestion()
	} else if t.canFollowUp() {
		label = locales.ReadingFollowUp()
	}
	ui.Row(c).Gap(theme.Space4).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(13).FontWeight(600)
		model := ""
		if conf.Enabled {
			model = " · " + conf.Model
		}
		ui.Text(c, model).FontSize(12).SingleLine().MinWidth(0).Grow(1).TextColor(pal().TextSecondary)
		if strings.TrimSpace(t.question) != "" {
			widgets.ButtonSized(c, widgets.Ghost, nil, locales.ReadingSavePrompt(), theme.ControlS).OnClick(func() { r.saveAssistantItem(readingstate.Prompt) })
		}
	})
	input := ui.TextArea(c.Key("question"), &t.question).Label(label).Placeholder(locales.ReadingDraftPlaceholder())
	if height < 600 {
		input.Lines(1, 2).MinHeight(36).Height(40).MaxHeight(40)
	} else {
		input.Lines(2, 4).MinHeight(54).MaxHeight(72)
	}
	if input.Changed() && !t.explicitMode && t.mode == readingai.Explain && strings.TrimSpace(t.question) != "" {
		t.mode = readingai.Ask
	}
	if t.focusQuestion {
		input.Focus()
		t.focusQuestion = false
	}
	if !conf.Enabled {
		widgets.Button(c, widgets.Secondary, icons.Settings, locales.ReadingConnect()).OnClick(r.openToolSettings)
		return
	}
	if searchNext {
		if height >= 600 {
			serviceMessage(c, locales.ReadingSearchReset(), false)
		}
		widgets.Button(c, widgets.Primary, icons.Search, locales.ReadingSearchNext()).OnClick(t.beginLookup)
		return
	}
	if height >= 600 {
		serviceMessage(c, locales.ReadingReviewHint(), false)
	}
	action := locales.ReadingPreview()
	if t.retry {
		action = locales.ReadingRetryPreview()
	}
	disabled := strings.TrimSpace(t.source.Text) == "" || (t.material.Scope.IsSearch() && len(t.lookup.selected()) == 0) ||
		(!t.allParts && t.mode == readingai.Ask && strings.TrimSpace(t.question) == "")
	widgets.Button(c, widgets.Primary, icons.Send, action).Disabled(disabled).OnClick(r.reviewQuestion)
}

func (r *bookReader) assistantSelection(c *ui.Context) {
	t := &r.tools
	if t.material.Scope.IsSearch() {
		r.evidenceCard(c)
		return
	}
	if t.material.Scope == readingai.Section {
		serviceMessage(c, locales.ReadingSectionHint(), false)
	}
	if len(t.parts) > 1 {
		readerPager(c.Key("part"), locales.ReadingPart(), t.source.Part, t.source.Parts, func(index int) {
			t.parts[t.source.Part] = t.source
			t.source = t.parts[index]
		})
		if t.material.Scope != readingai.Selection {
			ui.Checkbox(c, &t.allParts, locales.ReadingSummaryAll())
		}
		if !t.allParts {
			serviceMessage(c, locales.ReadingOnlyPart(), false)
		}
	}
	if len(t.digest) > 1 {
		serviceMessage(c, locales.ReadingDigestHint(), false)
	} else {
		excerpt := func() { ui.TextArea(c.Key(t.source.Part), &t.source.Text).Lines(3, 5).Label(locales.ReadingSource()) }
		if _, height := c.Size(); height < 600 {
			ui.TextArea(c.Key(t.source.Part), &t.source.Text).Lines(1, 2).MinHeight(38).Height(44).MaxHeight(44).Label(locales.ReadingSource())
		} else {
			label := t.source.Chapter
			if label == "" {
				label = t.activeMaterial().label()
			}
			labeled(c, label, excerpt)
		}
	}
	if t.allParts {
		return
	}
	modes, other := readingai.RecommendedModes(t.activeMaterial().Scope, t.source.Text)
	draw := func(modes []readingai.Mode) {
		for _, mode := range modes {
			variant := widgets.Secondary
			if t.mode == mode {
				variant = widgets.Primary
			}
			widgets.ButtonSized(c.Key(mode), variant, nil, assistantMode(mode), theme.ControlS).OnClick(func() { t.mode = mode; t.focusQuestion = true; t.explicitMode = true })
		}
	}
	ui.Row(c.Key("modes")).Gap(theme.Space4).Wrap().Children(func() {
		draw(modes)
		more := locales.ReadingMore()
		if t.showModes {
			more = locales.ReadingCollapse()
		}
		widgets.ButtonSized(c.Key("more"), widgets.Ghost, nil, more, theme.ControlS).OnClick(func() { t.showModes = !t.showModes; t.scroll.Y = math.MaxFloat32 })
	})
	if t.showModes {
		ui.Row(c.Key("other-modes")).Gap(theme.Space6).Wrap().Children(func() {
			draw(other)
		})
	}
}

// The review is part of the fixed composer. Every field comes from the
// prepared request. The original draft remains untouched until confirmation.
func (r *bookReader) assistantReview(c *ui.Context) {
	t := &r.tools
	v := t.preview.request.Preview()
	_, height := c.Size()
	limit := min(float32(310), height*0.40)
	if !t.reviewDetails {
		limit = min(limit, 160)
	}
	ui.Scroll(c.Key(fmt.Sprintf("review/%t/%d", t.reviewDetails, t.reviewIndex))).MaxHeight(limit).MinHeight(0).Gap(theme.Space6).AlignItems(ui.Stretch).Children(func() {
		count := 0
		for _, source := range v.Sources {
			count += utf8.RuneCountInString(source.Text)
		}
		ui.Text(c, t.preview.material.sizeLabel(count)).FontSize(13).FontWeight(600).TextColor(pal().TextAccent)
		ui.Text(c, v.Endpoint+" · "+v.Model).FontSize(12).TextColor(pal().TextSecondary).Selectable()
		ui.Text(c, fmt.Sprintf("%s · %s %d · %s %d · %s %d", assistantMode(v.Mode), locales.ReadingScopeCount(), len(v.Sources), locales.ReadingTurnCount(), len(v.History), locales.ReadingRequestCount(), v.Requests)).FontSize(13).FontWeight(600)
		if t.preview.material.Partial {
			serviceMessage(c, locales.ReadingPartialHits(), true)
		}
		if t.preview.material.Scope.IsSearch() {
			serviceMessage(c, locales.ReadingExcerptsOnly(), false)
		}
		if t.preview.material.Scope == readingai.Section {
			serviceMessage(c, locales.ReadingSectionHint(), false)
		}
		if v.Requests > 1 {
			serviceMessage(c, locales.ReadingBatchHint(), false)
		} else if !t.preview.material.Scope.IsSearch() && len(t.thread.Turns) > 0 && len(v.History) == 0 {
			serviceMessage(c, locales.ReadingScopeChanged(), false)
		}
		if len(t.thread.Turns) == 0 || t.preview.material.Scope.IsSearch() {
			return
		}
		if v.Question != "" {
			q := ui.Text(c, v.Question).FontSize(13).FontWeight(600).TextColor(pal().TextAccent).Selectable()
			if !t.reviewDetails {
				q.MaxLines(2)
			}
		}
		if len(v.Sources) > 1 && v.Requests == 1 {
			serviceMessage(c, locales.ReadingDigestHint(), false)
		}
		readerPager(c.Key("review"), locales.ReadingPart(), t.reviewIndex, len(v.Sources), func(i int) { t.reviewIndex = i })
		source := v.Sources[t.reviewIndex]
		if t.reviewDetails {
			widgets.Overline(c, fmt.Sprintf("%s [%d]", locales.ReadingSource(), source.ID))
		}
		txt := ui.Text(c, source.Text).FontSize(13).Selectable()
		if !t.reviewDetails {
			txt.MaxLines(2)
		}
		if t.reviewDetails && len(v.History) > 0 {
			widgets.Overline(c, locales.ReadingHistorySent())
			serviceMessage(c, locales.ReadingContextHint(), false)
			for i, h := range v.History {
				readerCard(c.Key(i), func() {
					ui.Text(c, strings.TrimSpace(assistantMode(h.Mode)+" "+h.Question)).FontSize(13).TextColor(pal().TextAccent).Selectable()
					ui.Text(c, h.Answer).FontSize(13).Selectable()
				})
			}
		}
	})
	ui.Row(c).Gap(theme.Space4).AlignItems(ui.Center).Children(func() {
		if len(t.thread.Turns) == 0 {
			ui.Checkbox(c, &t.keep, locales.ReadingSaveHistory()).Grow(1).MinWidth(0)
		}
		label := locales.ReadingReviewDetails()
		if t.reviewDetails {
			label = locales.ReadingCollapse()
		}
		widgets.ButtonSized(c, widgets.Ghost, nil, label, theme.ControlS).OnClick(func() { t.reviewDetails = !t.reviewDetails })
	})
	ui.Row(c).Gap(theme.Space8).Children(func() {
		widgets.Button(c, widgets.Secondary, nil, locales.ReadingEdit()).OnClick(func() { t.preview = nil; t.focusQuestion = true })
		widgets.Button(c, widgets.Primary, icons.Send, locales.ReadingSend()).Grow(1).OnClick(r.sendQuestion)
	})
}
