//go:build !lite

package app

import (
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/aimemory"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
)

func (a *App) aiMemoryPane(c *ui.Context) {
	scope := a.aiMemoryScope()
	view := &a.aiMemoryView
	pane(c.Key(scope), func() {
		if scope == "" {
			heading(c, locales.SettingsSectionAIMemory(), locales.AiMemoryNoLibrary())
			return
		}
		disabled := view.busy || view.loading
		ui.Row(c.Key("header")).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			heading(c, locales.SettingsSectionAIMemory(), locales.AiMemoryLibrary(a.aiMemoryLibraryName()))
			if widgets.IconButton(c.Key("refresh"), icons.Refresh, locales.AiMemoryRefresh(), false).Disabled(disabled).Clicked() {
				a.reloadAIMemory()
			}
			if widgets.ButtonSized(c.Key("add"), widgets.Primary, icons.Plus, locales.AiMemoryAdd(), theme.ControlS).Disabled(disabled || view.draft != nil).Clicked() {
				a.openAIMemoryEditor(nil)
			}
		})
		widgets.Hairline(c.Key("access-divider"))
		ui.Row(c.Key("access")).Gap(theme.Space16).AlignItems(ui.Center).Children(func() {
			heading(c, locales.AiMemoryAccess(), locales.AiMemoryAccessHelp())
			access := a.aiMemoryAccess(scope)
			on := access
			ui.Switch(c, &on).Label(locales.AiMemoryAccess()).Disabled(view.busy)
			if on != access {
				a.setAIMemoryAccess(on)
			}
		})
		if view.err != nil {
			ui.Row(c.Key("error")).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				message := presentError(view.err)
				duplicate := errors.Is(view.err, aimemory.ErrDuplicate)
				if duplicate {
					message = locales.AiMemoryDuplicate()
				}
				ui.Text(c, message).Grow(1).MinWidth(0).FontSize(12).TextColor(pal().Danger.FG)
				if !duplicate && widgets.ButtonSized(c, widgets.Secondary, icons.Refresh, locales.AiMemoryRefresh(), theme.ControlS).Disabled(disabled).Clicked() {
					a.reloadAIMemory()
				}
			})
		}
		if view.draft != nil {
			a.aiMemoryEditor(c.Key("editor"))
		}
		widgets.Hairline(c.Key("memories-divider"))
		if view.loading && len(view.entries) == 0 {
			ui.Spinner(c.Key("loading")).Size(16, 16)
			return
		}
		a.aiMemoryList(c.Key("pending"), false, locales.AiMemoryPending(), locales.AiMemoryPendingEmpty())
		widgets.Hairline(c.Key("confirmed-divider"))
		a.aiMemoryList(c.Key("confirmed"), true, locales.AiMemoryConfirmed(), locales.AiMemoryConfirmedEmpty())
	})
}

func aiMemoryKindLabel(kind aimemory.Kind) string {
	switch kind {
	case aimemory.Rule:
		return locales.AiMemoryKindRule()
	case aimemory.Decision:
		return locales.AiMemoryKindDecision()
	default:
		return locales.AiMemoryKindPreference()
	}
}

func aiMemoryPlaceholder(kind aimemory.Kind) string {
	switch kind {
	case aimemory.Rule:
		return locales.AiMemoryRulePlaceholder()
	case aimemory.Decision:
		return locales.AiMemoryDecisionPlaceholder()
	default:
		return locales.AiMemoryPreferencePlaceholder()
	}
}

func (a *App) aiMemoryEditor(c *ui.Context) {
	view := &a.aiMemoryView
	draft := view.draft
	editor := ui.Column(c).Padding(theme.Space12).Gap(theme.Space10).Radius(theme.RadiusMD).Background(pal().Subtle).AlignItems(ui.Stretch)
	if draft.reveal {
		editor.ScrollIntoView()
		draft.reveal = false
	}
	editor.Children(func() {
		title := locales.AiMemoryAdd()
		if draft.id != "" {
			title = locales.AiMemoryEdit()
		}
		heading(c, title, "")
		labeled(c, locales.AiMemoryKind(), func() {
			kinds := []aimemory.Kind{aimemory.Preference, aimemory.Rule, aimemory.Decision}
			labels := []string{locales.AiMemoryKindPreference(), locales.AiMemoryKindRule(), locales.AiMemoryKindDecision()}
			selected := aiMemoryKindLabel(draft.kind)
			if ui.Select(c, &selected, labels).Width(200).Label(locales.AiMemoryKind()).Disabled(view.busy).Changed() {
				for i, label := range labels {
					if selected == label {
						draft.kind = kinds[i]
						break
					}
				}
			}
		})
		labeled(c, locales.AiMemoryText(), func() {
			ui.TextArea(c, &draft.text).Lines(3, 6).Label(locales.AiMemoryText()).
				Placeholder(aiMemoryPlaceholder(draft.kind)).AutoFocus().Disabled(view.busy)
		})
		content := strings.TrimSpace(draft.text)
		tooLong := utf8.RuneCountInString(content) > aimemory.MaxTextRunes
		if tooLong {
			ui.Text(c, locales.AiMemoryTextTooLong(strconv.Itoa(aimemory.MaxTextRunes))).FontSize(12).TextColor(pal().Danger.FG)
		}
		ui.Row(c).Gap(theme.Space8).Justify(ui.End).Children(func() {
			if widgets.ButtonSized(c, widgets.Secondary, nil, locales.CommonCancel(), theme.ControlS).Disabled(view.busy).Clicked() {
				view.draft = nil
			}
			if widgets.ButtonSized(c, widgets.Primary, nil, locales.CommonSave(), theme.ControlS).Disabled(view.busy || content == "" || tooLong).Clicked() {
				a.saveAIMemoryDraft()
			}
		})
	})
}

func (a *App) aiMemoryList(c *ui.Context, confirmed bool, title, empty string) {
	view := &a.aiMemoryView
	ui.Column(c).Gap(theme.Space8).AlignItems(ui.Stretch).Children(func() {
		heading(c, title, "")
		found := false
		for _, entry := range view.entries {
			if entry.Confirmed == confirmed {
				a.aiMemoryRow(c.Key(entry.ID), entry)
				found = true
			}
		}
		if !found && view.err == nil {
			ui.Text(c, empty).FontSize(12).TextColor(pal().TextTertiary)
		}
	})
}

func (a *App) aiMemoryRow(c *ui.Context, entry aimemory.Entry) {
	view := &a.aiMemoryView
	disabled := view.loading || view.busy || view.draft != nil
	ui.Column(c).Gap(theme.Space6).Padding(theme.Space8, theme.Space12).Radius(theme.RadiusMD).Background(pal().Subtle).AlignItems(ui.Stretch).Children(func() {
		ui.Text(c, entry.Text).FontSize(13).Selectable()
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).Wrap().Children(func() {
			label := locales.AiMemorySourceManual()
			if entry.Source == aimemory.Agent {
				label = locales.AiMemorySourceAgent()
			}
			meta := aiMemoryKindLabel(entry.Kind) + " · " + label
			if !entry.UpdatedAt.IsZero() {
				meta += " · " + entry.UpdatedAt.Local().Format(time.DateOnly)
			}
			ui.Text(c, meta).Grow(1).MinWidth(0).FontSize(12).TextColor(pal().TextSecondary)
			remove := locales.AiMemoryDelete()
			if !entry.Confirmed {
				remove = locales.AiMemoryDiscard()
			}
			if view.deleting == entry.ID {
				question := locales.AiMemoryDeleteQuestion()
				if !entry.Confirmed {
					question = locales.AiMemoryDiscardQuestion()
				}
				ui.Text(c, question).FontSize(12).TextColor(pal().TextSecondary)
				if widgets.ButtonSized(c.Key("cancel"), widgets.Secondary, nil, locales.CommonCancel(), theme.ControlS).Disabled(view.busy).Clicked() {
					view.deleting = ""
				}
				if widgets.ButtonSized(c.Key("confirm-delete"), widgets.Danger, nil, remove, theme.ControlS).Disabled(disabled).Clicked() {
					a.deleteAIMemory(entry.ID)
				}
				return
			}
			if !entry.Confirmed && widgets.ButtonSized(c.Key("approve"), widgets.Secondary, icons.Check, locales.AiMemoryApprove(), theme.ControlS).Disabled(disabled).Clicked() {
				a.confirmAIMemory(entry)
			}
			if widgets.ButtonSized(c.Key("edit"), widgets.Ghost, icons.Pencil, locales.AiMemoryEdit(), theme.ControlS).Disabled(disabled).Clicked() {
				a.openAIMemoryEditor(&entry)
			}
			if widgets.ButtonSized(c.Key("delete"), widgets.Ghost, nil, remove, theme.ControlS).Disabled(disabled).Clicked() {
				view.deleting = entry.ID
			}
		})
	})
}
