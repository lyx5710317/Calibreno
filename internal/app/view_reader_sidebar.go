//go:build !lite

package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/readingstate"
	"dalibre/internal/settings"
)

func (r *bookReader) assistantNavigation(c *ui.Context, conf settings.ReadingService, locked bool) {
	t := &r.tools
	ui.Row(c.Key("navigation")).Height(44).Shrink(0).Padding(0, 14, 0, 16).Gap(6).AlignItems(ui.Center).Children(func() {
		name := conf.Model
		if !conf.Enabled || name == "" {
			name = locales.ReadingConnectModel()
		}
		title := ui.ButtonBase(c.Key("model")).Grow(1).MinWidth(0).Gap(4).Height(32).AlignItems(ui.Center).Justify(ui.Start).Label(locales.ReadingManageModel()).Tooltip(name + " · " + locales.ReadingManageModel()).Disabled(locked).OnClick(r.openToolSettings)
		title.Children(func() {
			fg := pal().Text
			if title.Hovered() {
				fg = pal().TextAccent
			}
			ui.Text(c, name).MinWidth(0).Shrink(1).SingleLine().FontWeight(500).FontSize(14).TextColor(fg)
			ui.Icon(c, icons.ChevronDown).FontSize(14).TextColor(pal().TextSecondary)
		})
		widgets.IconButton(c.Key("history"), icons.Clock, locales.ReadingHistory(), false).Disabled(locked || t.confirmNew).OnClick(func() { r.browseAssistant(readingstate.Conversation) })
		widgets.IconButton(c.Key("new"), icons.Plus, locales.ReadingNewChat(), false).Disabled(locked || t.confirmNew).OnClick(r.newConversation)
		r.cloudMenu(c, locked || t.confirmNew)

	})
}

func (r *bookReader) shelfPanel(c *ui.Context) {
	t := &r.tools
	history := t.shelf == readingstate.Conversation
	title := locales.ReadingPrompts()
	if history {
		title = locales.ReadingHistoryTitle()
	}
	ui.Row(c.Key("shelf-nav")).Height(52).Padding(0, 16).Gap(6).AlignItems(ui.Center).Children(func() {
		widgets.IconButton(c, icons.ChevronLeft, locales.ReadingBack(), false).Disabled(t.cancel != nil).OnClick(r.backInSidebar)
		ui.Text(c, title).Grow(1).MinWidth(0).SingleLine().FontSize(14).FontWeight(600)
		if history {
			widgets.IconButton(c, icons.Plus, locales.ReadingNewChat(), false).Disabled(t.cancel != nil).OnClick(r.newConversation)
		}
	})
	if t.cancel != nil {
		if t.saving {
			ui.Progress(c, -1).Height(3).Label(title)
		} else {
			r.waitTool(c, r.stopAssistant)
		}
		return
	}
	if history {
		ui.Row(c.Key("history-search")).Padding(0, 16).Children(func() {
			if ui.TextInput(c, &r.history.query).Grow(1).Placeholder(locales.ReadingHistorySearch()).Label(locales.ReadingHistorySearch()).Changed() {
				r.history.scroll.Y = 0
			}
		})
	}
	list := ui.Scroll(c.Key("shelf/" + string(t.shelf))).Grow(1).MinHeight(0).Padding(16).Gap(12).AlignItems(ui.Stretch)
	if history {
		list.Gap(4).TrackScroll(&r.history.scroll)
	}
	list.Children(func() { serviceMessage(c, t.message, t.bad); r.assistantShelf(c) })
}

func (r *bookReader) assistantWelcome(c *ui.Context, enabled bool) {
	t := &r.tools
	window, height := c.Size()
	width := r.sidebarWidth(window)
	available := height - 402
	simple := !t.inBook && r.supportsAttachedBook()
	available += 10
	if t.source.Locator != "" && !t.automatic && !t.canFollowUp() {
		available -= 32
	}
	available -= max(0, t.composerHeight-54)
	if t.message != "" {
		available -= 54
	}
	ui.Column(c.Key("welcome")).MinHeight(max(0, available)).Grow(1).Shrink(0).Justify(ui.Center).AlignItems(ui.Center).Gap(12).Children(func() {
		title := locales.ReadingWelcome()
		if simple {
			ui.Text(c, locales.ReadingSimpleWelcome()).FontSize(22).FontWeight(600).TextAlign(ui.Center)
			ui.Text(c, locales.ReadingSimpleHint()).FontSize(13).TextColor(pal().TextSecondary).TextAlign(ui.Center)
			return
		}
		if !enabled {
			title = locales.ReadingConnectModel()
		}
		ui.Text(c, title).FontSize(22).FontWeight(600).TextAlign(ui.Center)
		ui.Row(c).MaxWidth(width - 54).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, r.book.Title).Tooltip(r.book.Title).MinWidth(0).Shrink(1).SingleLine().FontSize(13).TextColor(pal().TextSecondary)
			if loc := r.locationLabel(); t.inBook {
				ui.Text(c, "· "+locales.ReadingBookReady()).FontSize(13).TextColor(pal().TextSecondary)
			} else if loc != "" {
				ui.Text(c, "· "+loc).Tooltip(loc).MaxWidth(152).SingleLine().FontSize(13).TextColor(pal().TextSecondary)
			}
		})
		if !enabled {
			widgets.Button(c, widgets.Primary, icons.Settings, locales.ReadingConnect()).OnClick(r.openToolSettings)
			r.currentSummary(c)
			return
		}
		ids := r.promptIDs(false)
		chipWidth := min(172, (width-46)/2, 137+max(0, width-readerSidebarWidth)/3)
		ui.Column(c).Margin(10, 0, 0, 0).Gap(10).Children(func() {
			for row := 0; row < len(ids); row += 2 {
				ui.Row(c.Key(row)).Gap(10).Children(func() {
					for _, id := range ids[row:min(row+2, len(ids))] {
						title := r.quickLabel(id)
						icon := icons.MessageSquare
						switch id {
						case "chapter":
							icon = icons.File
						case "foreshadow":
							icon = icons.Search
						case "book":
							icon = icons.BookOpen
						case "people":
							icon = icons.User
						case "roles", "points":
							icon = icons.List
						case "annotate", "polish":
							icon = icons.Pencil
						case "outline":
							icon = icons.GitBranch
						case "report":
							icon = icons.Layers
						}
						button := ui.ButtonBase(c.Key(id)).Width(chipWidth).Height(40).Center().Gap(6).Padding(0, 8).Radius(20).Border(1, pal().Border).Background(pal().Surface).Label(title).Tooltip(title).OnClick(func() { r.applyQuickPrompt(id) })
						if button.Hovered() {
							button.Background(pal().Hover)
						}
						button.Children(func() {
							ui.Icon(c, icon).FontSize(16).TextColor(pal().Icon)
							ui.Text(c, title).FontSize(14).FontWeight(500).SingleLine().MinWidth(0).Shrink(1)
						})
					}
				})
			}
		})
		r.currentSummary(c)
	})
}

func (r *bookReader) currentSummary(c *ui.Context) {
	if saved, ok := r.notes.summaries[r.state.ActiveHref]; ok {
		widgets.ButtonSized(c, widgets.Secondary, icons.BookOpen, locales.ReadingCurrentSummary(), theme.ControlS).OnClick(func() {
			if r.enterNotes() {
				r.notes.direct = true
				r.openNote(saved)
			}
		})
	}
}

// The same actions remain in place for every preset. Extra commands are
// opened intentionally, and never become a second row below the question.
func (r *bookReader) promptsMenu(c *ui.Context) {
	t := &r.tools
	b := widgets.Button(c.Key("prompts"), widgets.Ghost, icons.Sliders, locales.ReadingPrompts()).Padding(0, 6).TextColor(pal().TextSecondary).Disabled(t.cancel != nil || t.saving).Expanded(t.showPrompts)
	if b.Clicked() {
		t.showPrompts = !t.showPrompts
		t.showScope = false
	}
	ui.PopoverBase(c.Key("prompt-menu"), b, &t.showPrompts, func(panel ui.Element) {
		popoverPanel(panel, b, 196).AttachTo(b, ui.AnchorTopStart, ui.AnchorBottomStart).Padding(6).Gap(2).Children(func() {
			action := func(label string, icon *ui.SVG, run func()) {
				widgets.ButtonSized(c.Key(label), widgets.Ghost, icon, label, theme.ControlS).Justify(ui.Start).OnClick(func() { t.showPrompts, t.showScope = false, false; run() })
			}
			if t.showScope {
				action(locales.ReadingChat(), icons.MessageSquare, t.clearMaterial)
				action(locales.ReadingSelection(), nil, func() { r.readPassage(false, 0) })
				action(locales.ReadingPage(), nil, r.readVisiblePage)
				action(locales.ReadingChapter(), nil, func() { r.readPassage(true, -1) })
				action(locales.ReadingLookup(), nil, t.beginLookup)
				action(locales.ReadingAllBook(), nil, func() { t.beginLookup(); t.lookup.whole = true })
				return
			}
			ids := r.promptIDs(true)
			if t.inBook && t.source.Locator == "" {
				ids = r.promptIDs(false)
				if !slices.Contains(ids, "report") {
					ids = append(ids, "report")
				}
				ids = append(ids, "timeline")
				if t.canFollowUp() {
					ids = append(ids, "shorter")
					if t.canReviewBookAnswer() {
						ids = append(ids, "reviewLast")
					}
				}
			}
			if !t.inBook && t.canFollowUp() {
				ids = []string{"deeper", "example", "shorter"}
			}
			if t.canLink(false) && t.link.turnID == "" {
				action(locales.ReadingLinkSearch(), icons.MessageSquare, func() { r.linkQuestion(false) })
				ids = nil
			}
			if t.canLink(true) {
				action(locales.ReadingLinkChapter(), icons.BookOpen, func() { r.linkQuestion(true) })
			}
			if !t.allParts && !t.material.Scope.IsSearch() {
				if len(ids) > 0 {
					ui.Scroll(c.Key("preset-list")).MaxHeight(316).Gap(2).AlignItems(ui.Stretch).Children(func() {
						for _, id := range ids {
							label := r.quickLabel(id)
							widgets.ButtonSized(c.Key(id), widgets.Ghost, nil, label, theme.ControlS).Justify(ui.Start).OnClick(func() { t.showPrompts = false; r.applyQuickPrompt(id) })
						}
					})
				}
			}
			if !t.inBook && !r.supportsAttachedBook() {
				widgets.ButtonSized(c.Key("scope"), widgets.Ghost, icons.BookOpen, locales.ReadingPromptScope(), theme.ControlS).Label(locales.ReadingReadScope()).Justify(ui.Start).OnClick(func() { t.showScope = true })
			}
			widgets.Hairline(c)
			action(locales.ReadingManageQuick(), icons.Sliders, r.openPromptLayout)
			widgets.ButtonSized(c.Key("templates"), widgets.Ghost, icons.List, locales.ReadingPrompts(), theme.ControlS).Label(locales.ReadingPromptVariables()).Justify(ui.Start).OnClick(func() { t.showPrompts = false; r.browseAssistant(readingstate.Prompt) })
			widgets.ButtonSized(c.Key("save"), widgets.Ghost, icons.Plus, locales.ReadingSavePrompt(), theme.ControlS).Justify(ui.Start).Disabled(strings.TrimSpace(t.question) == "").OnClick(func() { t.showPrompts = false; r.saveAssistantItem(readingstate.Prompt) })
		})
	})
}
