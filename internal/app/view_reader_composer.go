//go:build !lite

package app

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/widgets"
	"dalibre/internal/readingai"
	"dalibre/internal/settings"
)

func (r *bookReader) assistantComposer(c *ui.Context, conf settings.ReadingService) {
	t := &r.tools
	_, h := c.Size()
	compact := h < 600
	busy := t.cancel != nil || t.saving
	follow := t.canFollowUp()
	attached := !busy && t.source.Locator != "" && !t.automatic && !follow
	label, placeholder := locales.ReadingQuestion(), locales.ReadingAskBook()
	if !t.inBook && r.supportsAttachedBook() {
		placeholder = locales.ReadingSimpleAsk()
	}
	if attached {
		placeholder = locales.ReadingComposeAsk()
	}
	if follow {
		label = locales.ReadingFollowUp()
		placeholder = label + "…"
	}
	card := ui.Column(c.Key("input-card")).Padding(8, 12, 10, 12).Gap(8).Radius(12).Border(1, pal().Border).Background(pal().Surface).AlignItems(ui.Stretch)
	if compact {
		card.Padding(4, 10).Gap(4)
	}
	card.Children(func() {
		grip := ui.Row(c.Key("resize")).Height(8).Center().Cursor(ui.CursorResizeNS).Label(locales.ReadingComposeSize()).Tooltip(locales.ReadingComposeSize())
		grip.Children(func() { ui.Box(c).Width(34).Height(3).Radius(2).Background(pal().BorderStrong) })
		if attached {
			r.composerSource(c)
		}
		before := t.question
		// Isolate the busy editor from the draft, including queued IME events.
		// Stop or a failed send must return exactly what the reader submitted.
		value, id := &t.question, "question"
		if busy {
			blank := ""
			value, id = &blank, "waiting-question"
		}
		input := ui.TextArea(c.Key(id), value).Disabled(busy).Label(label).Placeholder(placeholder).FontSize(14).BorderWidth(0).Padding(2).Background(pal().Surface)
		minH, maxH := float32(54), min(float32(200), max(float32(70), h-490))
		if compact {
			minH, maxH = 32, 50
		}
		if _, dy, drag := grip.Dragged(); drag && dy != 0 {
			start := t.composerHeight
			if start == 0 {
				start = input.Bounds().H
			}
			t.composerHeight = min(maxH, max(minH, start-dy))
		}
		if t.composerHeight != 0 {
			height := min(maxH, max(minH, t.composerHeight))
			input.Lines(1, 12).MinHeight(height).Height(height).MaxHeight(height)
		} else {
			input.Lines(1, 8).MinHeight(minH).MaxHeight(min(maxH, 150))
		}
		if busy {
			r.composerActions(c, conf.Enabled)
			return
		}
		if input.Changed() {
			t.onQuestionEdit(before, t.question)
			if !t.explicitMode && t.mode == readingai.Explain && strings.TrimSpace(t.question) != "" {
				t.mode = readingai.Ask
			}
		}
		if t.focusQuestion {
			input.Focus()
			if t.isQuickPrompt(t.quickID) {
				end := utf8.RuneCountInString(t.question)
				input.SetTextSelection(end, end)
			}
			t.focusQuestion = false
		}
		if input.Focused() || attached {
			card.BorderColor(pal().Focus)
		}
		// Track preedit events that arrive between frames as well. Elements
		// themselves are only valid while building the current frame.
		lo, hi := input.TextSelection()
		t.replaceAll = lo == 0 && hi > 0 && hi == utf8.RuneCountInString(t.question)
		composing := input.Composing()
		input.ObserveInput(func(ev ui.InputEvent) {
			switch ev.Kind {
			case ui.InputCommand:
				if ev.Text == "selectAll" {
					t.replaceAll = true
				}
			case ui.InputKeyDown:
				if ev.Key == ui.KeyA && ev.Mods == ui.Cmd {
					t.replaceAll = true
				}
			case ui.InputCompose:
				composing = ev.Text != ""
			case ui.InputText:
				composing = false
			}
		})
		input.OnTextKey(func(k ui.TextKey) bool {
			if k.Key != ui.KeyEnter || k.Mods != 0 {
				return false
			}
			// OnTextKey runs before the editor's own handling of IME keys.
			// A candidate confirmation is never an instruction to send.
			if composing {
				return true
			}
			t.onQuestionEdit(t.question, k.Text())
			r.submitComposer()
			return true
		})
		r.composerActions(c, conf.Enabled)
	})
	if !compact {
		hint := locales.ReadingComposeHint()
		if t.parkedQuestion {
			hint = locales.ReadingQuickEdited()
		}
		if attached && t.material.Scope == readingai.Section {
			hint = locales.ReadingSectionHint()
		}
		ui.Text(c, hint).TextAlign(ui.Center).FontSize(12).TextColor(pal().TextSecondary).MaxLines(2)
	}
}

func (r *bookReader) composerSource(c *ui.Context) {
	t := &r.tools
	title := shortReadingTitle(t.source.Text)
	if t.material.Scope != readingai.Selection {
		title = t.activeMaterial().sizeLabel(t.materialSize())
	}
	label := locales.ReadingExpand()
	if t.expanded {
		label = locales.ReadingCollapse()
		title = label
	}
	ui.Row(c.Key("selected")).Height(26).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.ButtonBase(c.Key("quote")).Grow(1).MinWidth(0).Justify(ui.Start).Label(label).Tooltip(locales.ReadingComposeInfo()).OnClick(func() { t.expanded = !t.expanded }).Children(func() {
			ui.Text(c, title).SingleLine().FontSize(13).Shrink(1).MinWidth(0).TextColor(pal().TextSecondary)
		})
		widgets.IconButton(c.Key("detach"), icons.X, locales.ReadingDetach(), false).OnClick(t.clearMaterial)
	})
}

// Keep the same target for send, stop and retry. The accessible button
// name remains available to keyboard users even with no text on the face.
func composerButton(c *ui.Context, icon *ui.SVG, label, hint string, disabled bool, run func()) {
	b := ui.ButtonBase(c).Size(32, 32).Shrink(0).Center().Radius(16).Label(label).Tooltip(hint).Disabled(disabled).OnClick(run)
	bg, fg := pal().Text, pal().Surface
	if disabled {
		bg, fg = pal().BorderSubtle, pal().TextSecondary
	} else if b.Hovered() {
		bg = bg.Alpha(0.83)
	}
	b.Background(bg).Children(func() {
		if icon == nil {
			ui.Box(c).Size(12, 12).Radius(2).Background(fg)
		} else {
			ui.Icon(c, icon).FontSize(18).TextColor(fg)
		}
	})
}

func (r *bookReader) composerActions(c *ui.Context, enabled bool) {
	t := &r.tools
	ui.Row(c.Key("actions")).AlignItems(ui.Center).Gap(4).Children(func() {
		if enabled && r.supportsBookService() {
			r.effortPicker(c)
		}
		r.promptsMenu(c)
		ui.Box(c).Grow(1)
		if t.saving {
			composerButton(c.Key("saving"), icons.ArrowUp, locales.ReadingComposeSend(), locales.ReadingSaveHistory(), true, r.submitComposer)
			return
		}
		if t.cancel != nil {
			composerButton(c.Key("stop"), nil, locales.ReadingStop(), locales.ReadingStop(), false, r.stopAssistant)
			return
		}
		if !enabled {
			if len(t.thread.Turns) > 0 || t.source.Locator != "" {
				widgets.IconButton(c, icons.Settings, locales.ReadingConnect(), false).OnClick(r.openToolSettings)
			}
			return
		}
		if t.retry {
			disabled := strings.TrimSpace(t.question) == "" && (t.source.Locator == "" || t.mode == readingai.Ask)
			composerButton(c.Key("direct-retry"), icons.Refresh, locales.ReadingDirectRetry(), locales.ReadingDirectRetry(), disabled, r.submitComposer)
			return
		}
		disabled := strings.TrimSpace(t.question) == "" || t.material.Scope.IsSearch() && len(t.lookup.selected()) == 0
		composerButton(c.Key("send"), icons.ArrowUp, locales.ReadingComposeSend(), locales.ReadingComposeEnter(), disabled, r.submitComposer)
	})
}

func (r *bookReader) inlineConfirmation(c *ui.Context) {
	t := &r.tools
	v := t.pending.request.Preview()
	size := 0
	for _, source := range v.Sources {
		size += utf8.RuneCountInString(source.Text)
	}
	label := t.pending.material.sizeLabel(size)
	if t.pending.shortened {
		label = locales.ReadingAnswerOnly()
	}
	if v.Requests > 1 {
		label += fmt.Sprintf(" · %s %d", locales.ReadingRequestCount(), v.Requests)
	}
	ui.Text(c, label).SingleLine().FontSize(13).TextColor(pal().TextSecondary)
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		widgets.Button(c, widgets.Ghost, nil, locales.ReadingEdit()).OnClick(func() { t.dismissRequest(); t.focusQuestion = true })
		ui.Box(c).Grow(1)
		composerButton(c.Key("confirm"), icons.ArrowUp, locales.ReadingSend(), locales.ReadingSend(), false, r.sendQuestion)
	})
}
