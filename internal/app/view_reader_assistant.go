//go:build !lite

package app

import (
	"fmt"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/readingai"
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
	case readingai.Document:
		name = locales.ReadingBookDialog()
	case readingai.Chat:
		name = locales.ReadingChat()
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
	if t.layout != nil {
		r.promptLayoutPanel(c)
		return
	}
	if t.shelf != "" {
		r.shelfPanel(c)
		return
	}
	busy := t.cancel != nil
	locked := busy || t.pending != nil
	if t.cloudPanel || t.confirmFile.Reference != "" {
		r.cloudActions(c)
		return
	}
	r.assistantNavigation(c, conf, locked)
	if t.inBook && !r.bookAvailable() && !t.confirmNew && t.pending == nil && !t.saving && len(t.thread.Turns) == 0 {
		r.bookAuthorization(c)
		return
	}
	if t.confirmNew {
		ui.Column(c.Key("draft-confirm")).Padding(16).Gap(10).AlignItems(ui.Stretch).Children(func() {
			serviceMessage(c, locales.ReadingDraftWarning(), false)
			ui.Row(c).Gap(8).Wrap().Children(func() {
				widgets.Button(c, widgets.Secondary, nil, locales.ReadingContinueDraft()).OnClick(func() { t.confirmNew = false; t.focusQuestion = true })
				widgets.Button(c, widgets.Primary, nil, locales.ReadingKeepDraft()).OnClick(r.newConversation)
			})
		})
		return
	}
	// A stable scroll handle survives opening notes, hiding the panel and
	// streaming. Follow output only while the reader is at the bottom.
	if busy && !t.saving {
		t.followIfAtEnd()
	}
	// Keep the results pager at the top, independent of the conversation's
	// scroll-to-bottom behavior. Collapsing the sources restores the thread.
	evidence := t.material.Scope.IsSearch() && t.expanded && !locked
	scrollKey := "conversation"
	if evidence {
		scrollKey = fmt.Sprintf("evidence/%d", t.lookup.index)
	}
	scroll := ui.Scroll(c.Key(scrollKey)).Grow(1).MinHeight(0).Padding(theme.Space12, theme.Space16).Gap(theme.Space12).AlignItems(ui.Stretch)
	if !evidence {
		scroll.TrackScroll(&t.scroll)
	}
	scroll.Children(func() {
		if !evidence {
			for i, turn := range t.thread.Turns {
				r.assistantAnswer(c, turn, i, false)
			}
		}
		if t.pending != nil {
			v := t.pending.request.Preview()
			// Use the same geometry and source numbering while streaming.
			// The provisional turn never enters history or note storage.
			turn := assistantTurn{
				Exchange: readingai.Exchange{Question: v.Question, Mode: v.Mode, Answer: t.streaming},
				Material: t.pending.material, Sources: t.pending.origins,
			}
			r.assistantAnswer(c, turn, len(t.thread.Turns), true)
		}
		if busy && !t.saving && t.pending == nil {
			if t.pendingScope != "" || t.question != "" {
				r.assistantAnswer(c, assistantTurn{Exchange: readingai.Exchange{Question: t.question, Mode: t.mode}}, len(t.thread.Turns), true)
			} else {
				r.replyIndicator(c)
			}
		}
		if locked {
			return
		}
		if len(t.thread.Turns) == 0 && (t.source.Locator == "" || !t.expanded) {
			if t.lookup.open {
				ui.Text(c, r.book.Title).FontSize(15).FontWeight(600).MaxLines(2)
				serviceMessage(c, locales.ReadingLookupIntro(), false)
				if t.mode != readingai.Ask {
					widgets.Overline(c, assistantMode(t.mode))
				}
			} else {
				r.assistantWelcome(c, conf.Enabled)
			}
		}
		if t.source.Locator != "" && t.expanded {
			r.assistantSelection(c)
		}
	})
	if t.message != "" {
		ui.Column(c).Padding(theme.Space6, theme.Space16).AlignItems(ui.Stretch).Children(func() { serviceMessage(c, t.message, t.bad) })
	}
	composer := ui.Column(c.Key("compose")).Padding(theme.Space12, theme.Space16).Gap(theme.Space8).AlignItems(ui.Stretch)
	if _, h := c.Size(); h < 600 {
		composer.Padding(theme.Space6, theme.Space16).Gap(theme.Space4)
	}
	composer.Children(func() {
		switch {
		case busy || t.saving:
			r.assistantComposer(c, conf)
		case t.pending != nil && t.pending.inline:
			r.inlineConfirmation(c)
		case t.inBook && !r.bookAvailable():
			r.connectButton(c)
		case t.lookup.open:
			r.lookupForm(c)
		default:
			r.assistantComposer(c, conf)
		}
	})
}

func (r *bookReader) assistantSelection(c *ui.Context) {
	t := &r.tools
	if t.material.Scope.IsSearch() {
		r.evidenceCard(c)
		return
	}
	if t.material.Scope == readingai.Chapter {
		serviceMessage(c, locales.ReadingChapterWarning(), false)
	}
	if t.material.Scope == readingai.Section {
		serviceMessage(c, locales.ReadingSectionHint(), false)
	}
	if len(t.parts) > 1 {
		readerPager(c.Key("part"), locales.ReadingPart(), t.source.Part, t.source.Parts, func(index int) {
			t.parts[t.source.Part] = t.source
			t.source = t.parts[index]
		})
		if t.material.Scope != readingai.Selection && (t.mode == readingai.Summarize || t.mode == readingai.Ask) {
			name := locales.ReadingSummaryAll()
			if t.mode == readingai.Ask {
				name = locales.ReadingQuickAll()
			}
			ui.Checkbox(c, &t.allParts, name)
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
}

// Only the two explicit decisions stay fixed below the scrolling preview.
// prepared request. The original draft remains untouched until confirmation.
