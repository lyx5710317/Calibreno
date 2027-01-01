//go:build !lite

package app

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

// Render only while a turn is waiting for its first visible token. The
// timestamps belong to the request, so switching tabs doesn't restart it.
func (r *bookReader) replyIndicator(c *ui.Context) {
	t := &r.tools
	label, start := locales.ReadingGathering(), t.taskStarted
	if p := t.pending; p != nil && !p.started.IsZero() {
		label, start = locales.ReadingGenerating(), p.started
		if t.progress != "" {
			label = t.progress
		} else if r.a.settings.ReadingEffort != "off" && r.supportsBookService() {
			label = locales.ReadingReflecting()
		}
	}
	elapsed := max(time.Duration(0), c.Now().Sub(start))
	if start.IsZero() {
		elapsed = 0
	}
	const tick = 200 * time.Millisecond
	c.After(tick - elapsed%tick)
	ui.Row(c.Key("waiting")).Height(24).AlignItems(ui.Center).Gap(7).Children(func() {
		alpha := float32(0.72 + 0.28*math.Cos(elapsed.Seconds()*math.Pi))
		ui.Icon(c, icons.Sparkle).FontSize(16).TextColor(pal().TextAccent).Opacity(alpha)
		ui.Text(c, label).SingleLine().MinWidth(0).Shrink(1).FontSize(13).TextColor(pal().TextSecondary)
		ui.Text(c, fmt.Sprintf("· %d:%02d", elapsed/time.Minute, elapsed/time.Second%60)).FontSize(13).TextColor(pal().TextSecondary)
	})
}

func (r *bookReader) assistantAnswer(c *ui.Context, h assistantTurn, index int, streaming bool) {
	ui.Column(c.Key(index)).Gap(theme.Space8).AlignItems(ui.Stretch).Children(func() {
		r.answerContent(c, h, streaming)
		if !streaming {
			r.answerActions(c, h, index)
		}
	})
}

func (r *bookReader) answerContent(c *ui.Context, h assistantTurn, streaming bool) {
	window, height := c.Size()
	if h.Material.Scope.IsSearch() {
		label := fmt.Sprintf("%s · %s %d", h.Material.label(), locales.ReadingScopeCount(), len(h.Sources))
		if strings.TrimSpace(h.Question) != "" {
			label += " · " + assistantMode(h.Mode)
		}
		widgets.Overline(c, label)
		if h.Material.Partial {
			serviceMessage(c, locales.ReadingPartialHits(), true)
		}
	} else if len(h.Sources) > 1 {
		serviceMessage(c, locales.ReadingDigestHint(), false)
	}
	question := strings.TrimSpace(h.Question)
	if question == "" {
		question = assistantMode(h.Mode)
	}
	ui.Column(c.Key("question")).AlignSelf(ui.End).MaxWidth(r.sidebarWidth(window)*0.8).Gap(6).Padding(10, 12).Radius(10).Background(pal().Selected).Children(func() {
		if len(h.Sources) == 1 && height >= 600 {
			label := h.Material.label()
			if chapter := h.Sources[0].Chapter; chapter != "" {
				label += " · " + chapter
			}
			ui.Text(c, label).FontSize(12).TextColor(pal().TextAccent).SingleLine()
		}
		ui.Text(c, question).FontSize(14).FontWeight(500).Selectable()
	})
	if streaming && strings.TrimSpace(h.Answer) == "" {
		if r.tools.cancel != nil {
			r.replyIndicator(c)
		}
		return
	}
	if h.Answer == "" {
		return
	}
	ui.Column(c.Key("reply")).AlignItems(ui.Stretch).Gap(10).Children(func() {
		if !streaming && h.Material.Scope == readingai.Document {
			r.renderBookAnswer(c, h.Answer)
			return
		}
		renderReadingAnswer(c, h.Answer, h.Sources, func(src readingtext.Fragment) { r.visitSource(src.Locator, src.Range) })
		if streaming {
			return
		}
		if len(h.Sources) == 1 && height >= 600 {
			src := h.Sources[0]
			location := locales.ReadingLocate() + " [1]"
			ui.ButtonBase(c.Key("origin")).Column().AlignItems(ui.Stretch).Padding(12).Gap(6).Radius(8).Border(1, pal().BorderSubtle).Background(pal().Surface).Label(location).OnClick(func() { r.visitSource(src.Locator, src.Range) }).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					title := location
					if src.Chapter != "" {
						title += " · " + src.Chapter
					}
					ui.Text(c, title).SingleLine().Grow(1).MinWidth(0).FontSize(12).TextColor(pal().TextAccent)
					ui.Icon(c, icons.ChevronRight).FontSize(16).TextColor(pal().TextAccent)
				})
				excerpt := src.Quote
				if excerpt == "" {
					excerpt = src.Text
				}
				ui.Text(c, excerpt).FontSize(14).MaxLines(2).TextColor(pal().TextSecondary)
			})
		} else {
			ui.Row(c).Gap(theme.Space6).Wrap().Children(func() {
				for i, source := range h.Sources {
					label := fmt.Sprintf("[%d]", i+1)
					if i == 0 {
						label = locales.ReadingLocate() + " " + label
					}
					widgets.ButtonSized(c.Key(i), widgets.Secondary, nil, label, theme.ControlS).OnClick(func() { r.visitSource(source.Locator, source.Range) })
				}
			})
		}
		cited := false
		for _, ref := range readingai.ResolveAnswer(h.Answer, h.Sources).References {
			cited = cited || ref.Valid
			if !ref.Valid {
				serviceMessage(c, fmt.Sprintf("[%d] %s", ref.ID, locales.ReadingNoReference()), true)
			}
		}
		if h.Material.Scope.IsSearch() && !cited {
			serviceMessage(c, locales.ReadingNoEvidenceCitation(), true)
		}
	})
}

// Keep completed turns at their original height while another is loading.
func (r *bookReader) answerActions(c *ui.Context, h assistantTurn, index int) {
	locked := r.tools.cancel != nil
	ui.Row(c).Gap(2).Children(func() {
		saveLabel := locales.ReadingSaveNote()
		saveIcon := icons.Pencil
		if h.ChapterSummary {
			saveLabel = locales.ReadingSaveSummary()
		}
		if _, saved := r.notes.byID[h.noteID]; saved {
			saveLabel = locales.ReadingOpenNote()
			saveIcon = icons.Check
			if h.ChapterSummary {
				saveLabel = locales.ReadingOpenSummary()
			}
		}
		widgets.IconButton(c.Key("note"), saveIcon, saveLabel, false).Size(28, 28).Label(fmt.Sprintf("%s · %d", saveLabel, index+1)).Disabled(locked).OnClick(func() { r.saveAnswer(h) })
		copyIcon, copyTip := icons.Copy, locales.ReadingCopy()
		if r.history.copied == h.noteID && c.Now().Before(r.history.copiedUntil) {
			copyIcon, copyTip = icons.Check, locales.ReadingCopiedAnswer()
			c.After(r.history.copiedUntil.Sub(c.Now()))
		}
		widgets.IconButton(c.Key("copy"), copyIcon, copyTip, false).Size(28, 28).Label(locales.ReadingCopy()).OnClick(func() {
			copyText(h.Answer)
			r.history.copied, r.history.copiedUntil = h.noteID, c.Now().Add(1400*time.Millisecond)
		})
		widgets.IconButton(c.Key("again"), icons.Refresh, locales.ReadingAgain(), false).Size(28, 28).Label(fmt.Sprintf("%s · %d", locales.ReadingAgain(), index+1)).Disabled(locked).OnClick(func() {
			t := &r.tools
			if t.hasDraft() && (t.question != h.draftQuestion() || !h.matches(t.turnSources(), t.activeMaterial(), t.access)) {
				r.parkDraft()
			}
			t.restartQuestion(index)
		})
	})
}

func (r *bookReader) assistantShelf(c *ui.Context) {
	t := &r.tools
	if t.shelf == readingstate.Prompt {
		r.promptVariables(c)
		serviceMessage(c, locales.ReadingPromptHint(), false)
		if len(t.entries) == 0 {
			serviceMessage(c, locales.ReadingEmptyList(), false)
		}
		for _, item := range t.entries {
			r.promptRow(c.Key(item.ID), item)
		}
		return
	}
	h := &r.history
	query := strings.ToLower(strings.TrimSpace(h.query))
	shown := 0
	for i := len(r.drafts) - 1; i >= 0; i-- {
		d := r.drafts[i]
		if r.supportsAttachedBook() && d.inBook != t.inBook {
			continue
		}
		title := conversationTitle(d.question)
		if title == "" {
			title = shortReadingTitle(d.source.Text)
		}
		if title == "" {
			title = assistantMode(d.mode)
		}
		if !strings.Contains(strings.ToLower(title), query) {
			continue
		}
		shown++
		widgets.Button(c.Key(i), widgets.Ghost, icons.Pencil, locales.ReadingDraft()+" · "+title).Justify(ui.Start).OnClick(func() { r.restoreDraft(i) })
	}
	now := time.Now()
	group := ""
	for _, item := range t.entries {
		info := h.labels[item.ID]
		stamp := time.Unix(0, item.Updated).Local()
		if info.Question != "" && item.Title == shortReadingTitle(info.Question) {
			item.Title = conversationTitle(info.Question)
		}
		search := strings.Join([]string{item.Title, info.Question, info.Chapter, info.Excerpt, stamp.Format("2006-01-02 15:04")}, " ")
		if !strings.Contains(strings.ToLower(search), query) {
			continue
		}
		shown++
		header := conversationDate(now, stamp)
		if group != header {
			ui.Row(c.Key("date/"+header)).Padding(7, 4, 2, 4).Children(func() {
				ui.Text(c, header).FontSize(12).FontWeight(500).TextColor(pal().TextSecondary)
			})
			group = header
		}
		r.conversationRow(c.Key(item.ID), item)
	}
	if shown == 0 {
		if query == "" {
			serviceMessage(c, locales.ReadingNoChats(), false)
		} else {
			serviceMessage(c, locales.ReadingNoResults(), false)
			widgets.Button(c, widgets.Secondary, nil, locales.MainClearFilters()).OnClick(func() { h.query = "" })
		}
	}
}

func (r *bookReader) conversationRow(c *ui.Context, item readingstate.Item) {
	t, h := &r.tools, &r.history
	if h.renaming == item.ID {
		ui.TextInput(c.Key("rename"), &h.title).Label(locales.ReadingRename())
		ui.Row(c).Gap(8).Children(func() {
			widgets.Button(c, widgets.Secondary, nil, locales.CommonCancel()).OnClick(func() { h.renaming = "" })
			widgets.Button(c, widgets.Primary, nil, locales.CommonSave()).Disabled(strings.TrimSpace(h.title) == "").OnClick(func() { r.renameConversation(item) })
		})
		return
	}
	current := t.item.ID == item.ID
	row := ui.Row(c).Padding(3, 6, 3, 10).Gap(4).Radius(7).AlignItems(ui.Center)
	fg := pal().Text
	if current {
		row.Background(pal().Selected)
		fg = pal().TextAccent
	} else if row.Hovered() {
		row.Background(pal().Hover)
	}
	row.Children(func() {
		b := ui.ButtonBase(c.Key("open")).Grow(1).MinWidth(0).Height(30).Justify(ui.Start).AlignItems(ui.Center).Label(item.Title).Tooltip(item.Title).OnClick(func() { r.openAssistantItem(item) })
		b.Children(func() { ui.Text(c, item.Title).SingleLine().MinWidth(0).FontSize(14).TextColor(fg) })
		h.menu.show(c, item.ID, item.Title, current || row.Hovered() || b.Hovered() || b.Focused(), func(closeMenu func()) {
			widgets.Button(c, widgets.Ghost, icons.Pencil, locales.ReadingRename()).Justify(ui.Start).OnClick(func() { closeMenu(); h.renaming, h.title, t.removing = item.ID, item.Title, "" })
			widgets.Button(c, widgets.Ghost, icons.Trash, locales.ReadingRemoveItem()).Justify(ui.Start).OnClick(func() { closeMenu(); t.removing = item.ID; h.renaming = "" })
		})
	})
	r.removePromptOrChat(c, item)
}

func (r *bookReader) removePromptOrChat(c *ui.Context, item readingstate.Item) {
	if r.tools.removing == item.ID {
		ui.Row(c.Key("confirm")).Gap(6).Children(func() {
			widgets.ButtonSized(c, widgets.Secondary, nil, locales.ReadingCancelRemove(), theme.ControlS).OnClick(func() { r.tools.removing = "" })
			widgets.ButtonSized(c, widgets.Danger, nil, locales.ReadingConfirmRemove(), theme.ControlS).OnClick(func() { r.removeAssistant(item) })
		})
	}
}

func (r *bookReader) promptRow(c *ui.Context, item readingstate.Item) {
	readerCard(c, func() {
		ui.Row(c.Key("row")).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.ButtonBase(c.Key("open")).Grow(1).MinWidth(0).Label(item.Title).OnClick(func() { r.openAssistantItem(item) }).Children(func() { ui.Text(c, item.Title).FontSize(14).MaxLines(2) })
			widgets.IconButton(c.Key("remove"), icons.Trash, locales.ReadingRemoveItem(), false).OnClick(func() { r.tools.removing = item.ID })
		})
		r.removePromptOrChat(c, item)
	})
}

// Variable buttons append the placeholder to the editable draft. Reading
// a prompt never invokes the book bridge or authorizes a provider.
func (r *bookReader) promptVariables(c *ui.Context) {
	t := &r.tools
	readerCard(c.Key("variables"), func() {
		widgets.Overline(c, locales.ReadingPromptVariables())
		ui.Row(c).Gap(theme.Space4).Wrap().Children(func() {
			for _, field := range []struct{ key, label string }{
				{"title", locales.ReadingPromptTitle()}, {"author", locales.ReadingPromptAuthor()},
				{"selection", locales.ReadingSelection()}, {"page", locales.ReadingPage()},
				{"chapterText", locales.ReadingPromptBody()}, {"chapter", locales.ReadingPromptChapter()},
				{"chapterNumber", locales.ReadingPromptNumber()}, {"chapterCount", locales.ReadingPromptCount()},
				{"progress", locales.ReadingPromptProgress()},
				{"language", locales.ReadingComposeLanguage()}, {"word_count", locales.ReadingComposeWords()},
				{"read_content", locales.ReadingReadScope()}, {"book_content", locales.ReadingAllBook()},
			} {
				widgets.ButtonSized(c.Key(field.key), widgets.Secondary, nil, field.label, theme.ControlS).OnClick(func() {
					t.releaseAutomaticSource()
					t.question += "{{" + field.key + "}}"
					if t.source.Locator == "" && t.pendingScope == "" {
						t.pendingScope = templateScope(t.question)
					}
					t.shelf, t.entries, t.removing, t.message = "", nil, "", ""
					if !t.allParts && !t.explicitMode {
						t.mode = readingai.Ask
					}
					t.focusQuestion = true
				})
			}
		})
		serviceMessage(c, locales.ReadingVariableHint(), false)
		ui.Checkbox(c, &t.access.Contents, locales.ReadingPermitContents())
		ui.Checkbox(c, &t.access.Position, locales.ReadingPermitPosition())
	})
}
