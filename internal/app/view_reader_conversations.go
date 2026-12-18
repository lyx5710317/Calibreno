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
	"dalibre/internal/readingstate"
)

var assistantCitation = regexp.MustCompile(`\[([0-9]{1,9})\]`)

// Numbered links resolve only to local fragments from the confirmed request.
// Models cannot supply destinations, open URLs or load remote images.
func (r *bookReader) renderAssistantAnswer(c *ui.Context, text string) {
	sources := r.tools.thread.Sources
	linked := assistantCitation.ReplaceAllStringFunc(text, func(s string) string {
		id, _ := strconv.Atoi(s[1 : len(s)-1])
		if id < 1 || id > len(sources) {
			return s
		}
		return fmt.Sprintf(`[【%d】](#source-%d)`, id, id)
	})
	md := markdown.View(c.Key("markdown"), linked, &markdown.Options{
		Theme: &markdown.Theme{FontSize: 14},
		OnLink: func(url string) {
			idText, ok := strings.CutPrefix(url, "#source-")
			if !ok {
				return
			}
			id, err := strconv.Atoi(idText)
			if err == nil && id >= 1 && id <= len(sources) {
				r.goTo(sources[id-1].Locator)
			}
		},
	})
	if !strings.Contains(text, "\n") && len(text) < 1024 {
		md.Label(text)
	}
}

func (r *bookReader) assistantAnswer(c *ui.Context) {
	t := &r.tools
	assistantPager(c.Key("turn"), locales.ReadingTurn(), t.turn, len(t.thread.Turns), t.showTurn)
	_, height := c.Size()
	if len(t.thread.Sources) > 1 {
		serviceMessage(c, locales.ReadingDigestHint(), false)
	} else if height >= 600 {
		widgets.Overline(c, locales.ReadingExcerpt())
		assistantCard(c.Key("excerpt"), func() {
			ui.Text(c, t.source.Text).FontSize(13).MaxLines(4).Selectable()
			if t.source.Chapter != "" {
				ui.Text(c, t.source.Chapter).FontSize(12).TextColor(pal().TextSecondary).MaxLines(1)
			}
		})
	}
	h := t.thread.Turns[t.turn]
	question := strings.TrimSpace(h.Question)
	if question == "" {
		question = assistantMode(h.Mode)
	}
	ui.Text(c, question).FontSize(14).FontWeight(600).TextColor(pal().TextAccent).Selectable()
	assistantCard(c.Key("reply"), func() {
		r.renderAssistantAnswer(c, h.Answer)
		ui.Row(c).Gap(theme.Space6).Wrap().Children(func() {
			for i, source := range t.thread.Sources {
				label := fmt.Sprintf("[%d]", i+1)
				if i == 0 {
					label = locales.ReadingLocate() + " " + label
				}
				widgets.ButtonSized(c.Key(i), widgets.Secondary, nil, label, theme.ControlS).OnClick(func() { r.goTo(source.Locator) })
			}
			widgets.ButtonSized(c, widgets.Secondary, icons.Copy, locales.ReadingCopy(), theme.ControlS).OnClick(func() { copyText(h.Answer) })
		})
		for _, ref := range t.answer.References {
			if !ref.Valid {
				serviceMessage(c, fmt.Sprintf("[%d] %s", ref.ID, locales.ReadingNoReference()), true)
			}
		}
	})
	if !t.isNote {
		ui.Row(c).Gap(theme.Space8).Children(func() {
			widgets.ButtonSized(c, widgets.Secondary, icons.Bookmark, locales.ReadingSaveNote(), theme.ControlS).OnClick(func() { r.saveAssistantItem(readingstate.Note) })
			widgets.ButtonSized(c, widgets.Ghost, nil, locales.ReadingAgain(), theme.ControlS).OnClick(t.restartQuestion)
		})
	}
}

func (r *bookReader) assistantShelf(c *ui.Context) {
	t := &r.tools
	title := locales.ReadingHistory()
	switch t.shelf {
	case readingstate.Note:
		title = locales.ReadingNotes()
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
		serviceMessage(c, locales.ReadingPromptHint(), false)
	}
	if len(t.entries) == 0 {
		serviceMessage(c, locales.ReadingEmptyList(), false)
	}
	for _, item := range t.entries {
		row := c.Key(item.ID)
		assistantCard(row, func() {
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
