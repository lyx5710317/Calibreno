package app

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

var assistantCitation = regexp.MustCompile(`\[([0-9]{1,9})\]`)

// Older reports often start with a single bold title and a soft break.
// Separate the title for display, preserving the source for copying and notes.
func readingMarkdown(text string, count int) string {
	if first, rest, ok := strings.Cut(text, "\n"); ok && !strings.HasPrefix(rest, "\n") {
		title := strings.TrimSpace(first)
		if len(title) > 4 && strings.HasPrefix(title, "**") && strings.HasSuffix(title, "**") && strings.Count(title, "**") == 2 {
			text = first + "\n\n" + rest
		}
	}
	return assistantCitation.ReplaceAllStringFunc(text, func(s string) string {
		id, _ := strconv.Atoi(s[1 : len(s)-1])
		if id < 1 || id > count {
			return s
		}
		return fmt.Sprintf(`[【%d】](#source-%d)`, id, id)
	})
}

// Only local fragments from the reviewed request are navigable. A note
// uses its own sources even after the conversation has been deleted.
func renderReadingAnswer(c *ui.Context, text string, sources []readingtext.Fragment, visit func(string)) {
	const body = 14
	style := markdown.Theme{FontSize: body, LineHeight: 1.6, Link: pal().TextAccent, LinkWeight: 600,
		BlockSpacing: float32(theme.Space12) / body, ItemSpacing: float32(theme.Space6) / body}
	for level, size := range []float32{18, 17, 16, 15, 14, 14} {
		style.Headings[level] = markdown.HeadingStyle{Size: size / body, Weight: 600,
			Top: float32(theme.Space16) / body, Bottom: float32(theme.Space6) / body}
	}
	md := markdown.View(c.Key("markdown"), readingMarkdown(text, len(sources)), &markdown.Options{
		Theme: &style,
		OnLink: func(url string) {
			idText, ok := strings.CutPrefix(url, "#source-")
			if !ok {
				return
			}
			id, err := strconv.Atoi(idText)
			if err == nil && id >= 1 && id <= len(sources) {
				visit(sources[id-1].Locator)
			}
		},
	})
	if !strings.Contains(text, "\n") && len(text) < 1024 {
		md.Label(text)
	}
}

func (r *bookReader) assistantAnswer(c *ui.Context, h assistantTurn, index int, actions bool) {
	_, height := c.Size()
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
	} else if height >= 600 {
		source := h.Sources[0]
		ui.Column(c.Key("excerpt")).Padding(theme.Space10).Gap(theme.Space4).Radius(theme.RadiusMD).Background(pal().Subtle).AlignItems(ui.Stretch).Children(func() {
			ui.Text(c, source.Text).FontSize(13).MaxLines(2).Selectable()
			if source.Chapter != "" {
				ui.Text(c, source.Chapter).FontSize(12).TextColor(pal().TextSecondary).SingleLine()
			}
		})
	}
	question := strings.TrimSpace(h.Question)
	if question == "" {
		question = assistantMode(h.Mode)
	}
	ui.Text(c, question).FontSize(14).FontWeight(600).TextColor(pal().TextAccent).Selectable()
	readerCard(c.Key("reply"), func() {
		renderReadingAnswer(c, h.Answer, h.Sources, r.visitCitation)
		ui.Row(c).Gap(theme.Space6).Wrap().Children(func() {
			for i, source := range h.Sources {
				label := fmt.Sprintf("[%d]", i+1)
				if i == 0 {
					label = locales.ReadingLocate() + " " + label
				}
				widgets.ButtonSized(c.Key(i), widgets.Secondary, nil, label, theme.ControlS).OnClick(func() { r.visitCitation(source.Locator) })
			}
			widgets.ButtonSized(c, widgets.Secondary, icons.Copy, locales.ReadingCopy(), theme.ControlS).OnClick(func() { copyText(h.Answer) })
		})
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
	if actions {
		ui.Row(c).Gap(theme.Space8).Wrap().Children(func() {
			saveLabel := locales.ReadingSaveNote()
			if h.ChapterSummary {
				saveLabel = locales.ReadingSaveSummary()
			}
			if _, saved := r.notes.byID[h.noteID]; saved {
				saveLabel = locales.ReadingOpenNote()
				if h.ChapterSummary {
					saveLabel = locales.ReadingOpenSummary()
				}
			}
			widgets.ButtonSized(c, widgets.Secondary, icons.Bookmark, saveLabel, theme.ControlS).Label(fmt.Sprintf("%s · %d", saveLabel, index+1)).OnClick(func() { r.noteFromAnswer(h) })
			widgets.ButtonSized(c, widgets.Ghost, nil, locales.ReadingAgain(), theme.ControlS).Label(fmt.Sprintf("%s · %d", locales.ReadingAgain(), index+1)).OnClick(func() { r.tools.restartQuestion(index) })
		})
	}
}

func (r *bookReader) assistantShelf(c *ui.Context) {
	t := &r.tools
	title := locales.ReadingHistory()
	switch t.shelf {
	case readingstate.Prompt:
		title = locales.ReadingPrompts()
	}
	ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
		widgets.ButtonSized(c, widgets.Ghost, icons.ChevronLeft, locales.ReadingBack(), theme.ControlS).OnClick(func() {
			t.shelf, t.entries, t.removing, t.message = "", nil, "", ""
		})
		ui.Text(c, title).FontSize(14).FontWeight(600)
	})
	if t.shelf == readingstate.Prompt {
		r.promptVariables(c)
		serviceMessage(c, locales.ReadingPromptHint(), false)
	}
	if len(t.entries) == 0 {
		serviceMessage(c, locales.ReadingEmptyList(), false)
	}
	for _, item := range t.entries {
		row := c.Key(item.ID)
		readerCard(row, func() {
			b := ui.ButtonBase(row).Label(item.Title).AlignItems(ui.Stretch).OnClick(func() { r.openAssistantItem(item) })
			fg := pal().Text
			if b.Hovered() {
				fg = pal().TextAccent
			}
			b.Children(func() { ui.Text(row, item.Title).FontSize(13).TextColor(fg).FontWeight(500).MaxLines(3) })
			ui.Row(row).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				if t.removing == item.ID {
					widgets.ButtonSized(row, widgets.Secondary, nil, locales.ReadingCancelRemove(), theme.ControlS).OnClick(func() { t.removing = "" })
					widgets.ButtonSized(row, widgets.Danger, nil, locales.ReadingConfirmRemove(), theme.ControlS).OnClick(func() { r.removeAssistant(item) })
				} else {
					ui.Text(row, time.Unix(0, item.Updated).Local().Format("2006-01-02 15:04")).FontSize(12).TextColor(pal().TextSecondary).Grow(1)
					widgets.ButtonSized(row, widgets.Ghost, nil, locales.ReadingRemoveItem(), theme.ControlS).OnClick(func() { t.removing = item.ID })
				}
			})
		})
	}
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
			} {
				widgets.ButtonSized(c.Key(field.key), widgets.Secondary, nil, field.label, theme.ControlS).OnClick(func() {
					t.question += "{{" + field.key + "}}"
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
