package app

import (
	"math"
	"strconv"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
)

const readerFontStep = 10

func (r *bookReader) view(c *ui.Context) {
	sys := c.Theme()
	c.SetTheme(theme.Use(sys.Dark).Theme(sys))
	ready := r.state.Status == readerReady
	failed := r.state.Status == readerError
	if !ready || !isReadingTab(r.tools.panel) {
		r.sidebarDrag = 0
	}
	if ready && !r.askDiscard {
		r.shortcuts(c)
	}

	ui.Column(c).Fill().AlignItems(ui.Stretch).Background(pal().BgApp).TextColor(pal().Text).Children(func() {
		r.toolbar(c, ready, failed)
		ui.Row(c.Key("body")).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			if r.showContents && !failed && r.tools.panel == 0 {
				r.contents(c, ready)
			}
			ui.Column(c.Key("reading-pane")).Grow(1).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
				r.page(c, ready, failed)

				width, _ := c.Size()
				inset := float32(0)
				if ready && r.tools.panel == sectionDAV && width < 336+480 {
					inset = 336
				}
				ui.Column(c.Key("reading-controls")).Padding(0, inset, 0, 0).AlignItems(ui.Stretch).Children(func() {
					if r.tools.panel != sectionBookmarks {
						r.bookmarkNotice(c)
					}
					r.footer(c, ready)
				})
			})
			if ready && r.tools.panel != 0 {
				r.toolsPanel(c)
			}
		})
	})
	r.finishQuoteFrame()
	if r.askDiscard && ui.AlertDialog(c, &r.askDiscard, locales.ClipsDiscardTitle(), locales.ReadingDraftWarning(), locales.ReadingContinueDraft(), locales.ClipsDiscard()) == 1 {
		r.discardAndClose()
	}
}

func (r *bookReader) shortcuts(c *ui.Context) {
	if !r.state.FixedLayout && !r.notes.editing() {
		c.OnWindowShortcut(ui.Cmd, ui.KeyF, r.openFind)
	}
	if r.find.active && r.tools.panel == 0 {
		c.OnWindowShortcut(0, ui.KeyEscape, r.closeFind)
		c.OnWindowShortcut(0, ui.KeyF3, func() { r.stepFind(1) })
		c.OnWindowShortcut(ui.Shift, ui.KeyF3, func() { r.stepFind(-1) })
		return
	}
	if r.tools.panel != 0 {
		c.OnWindowShortcut(0, ui.KeyEscape, r.backInSidebar)
		return
	}
	if !r.showLayout {
		left, right := r.previous, r.next
		if r.state.RightToLeft {
			left, right = right, left
		}
		c.OnWindowShortcut(0, ui.KeyLeft, left)
		c.OnWindowShortcut(0, ui.KeyRight, right)
		c.OnWindowShortcut(0, ui.KeyPageUp, r.previous)
		c.OnWindowShortcut(0, ui.KeyPageDown, r.next)
		c.OnWindowShortcut(0, ui.KeySpace, r.next)
		c.OnWindowShortcut(ui.Shift, ui.KeySpace, r.previous)
	}
	if !r.state.FixedLayout {
		c.OnWindowShortcut(ui.Cmd, ui.KeyMinus, func() { r.changeFont(-readerFontStep) })
		c.OnWindowShortcut(ui.Cmd, ui.KeyEqual, func() { r.changeFont(readerFontStep) })
		c.OnWindowShortcut(ui.Cmd|ui.Shift, ui.KeyEqual, func() { r.changeFont(readerFontStep) })
		c.OnWindowShortcut(ui.Cmd, ui.Key0, r.resetFont)
	}
}

func (r *bookReader) toolbar(c *ui.Context, ready, failed bool) {
	bar := c.TitleBar()
	ui.Row(c.Key("toolbar")).Height(56).Padding(0, bar.Right+theme.Space16, 0, bar.Left+theme.Space16).
		Gap(theme.Space10).AlignItems(ui.Center).Background(pal().Chrome).
		BorderWidth(0, 0, 1, 0).BorderColor(pal().BorderSubtle).DragWindow().Children(func() {
		if !failed {
			label := locales.ReaderShowContents()
			if r.showContents && r.tools.panel == 0 {
				label = locales.ReaderHideContents()
			}
			widgets.IconButton(c.Key("toggle-contents"), icons.List, label, r.showContents && r.tools.panel == 0).
				OnClick(func() {
					if r.find.active {
						r.find.stop()
						r.find = bookFind{}
					}
					r.showContents = !r.showContents || r.tools.panel != 0
					r.hideTools()
					r.a.settings.ReaderContentsHidden = !r.showContents
					_ = r.a.settings.Save()
				})
		}
		ui.Text(c.Key("title"), r.book.Title).Grow(1).MinWidth(0).SingleLine().FontSize(16).FontWeight(600)
		widgets.FormatBadge(c.Key("format"), r.format, false)
		if !failed {
			if ready && r.state.CanReturn {
				widgets.IconButton(c.Key("reading-return"), icons.ChevronLeft, locales.ReadingReturn(), false).OnClick(func() { r.action("returnFromCitation()") })
			}
			if r.tools.collapsed && r.tools.cancel != nil && !r.tools.saving {
				widgets.ButtonSized(c.Key("stop-request"), widgets.Secondary, nil, locales.ReadingStop(), theme.ControlS).OnClick(r.stopAssistant)
			}
			_, marked := r.currentBookmark()
			label := locales.ReadingAddBookmark()
			if marked {
				label = locales.ReadingRemoveBookmark()
			}
			widgets.IconButton(c.Key("bookmark"), icons.Bookmark, label, marked).Disabled(!ready || !r.canBookmark()).OnClick(r.toggleBookmark)
			sidebarIcon := icons.PanelRight
			if isReadingTab(sectionAI) {
				sidebarIcon = icons.Sparkle
			}
			sidebar := widgets.IconButton(c.Key("sidebar"), sidebarIcon, locales.ReadingSidebar(), isReadingTab(r.tools.panel)).Disabled(!ready).OnClick(r.toggleSidebar)
			if r.unreadReply {
				sidebar.Tooltip(locales.ReadingReadReply()).Border(1, pal().Accent)
			}
			widgets.IconButton(c.Key("sync"), icons.Refresh, locales.ReadingDav(), r.tools.panel == sectionDAV).Disabled(!ready || r.tools.saving || r.assistantTools().saving).OnClick(func() { r.toggleTools(sectionDAV) })
		}
		if !failed && !r.state.FixedLayout {
			r.layoutPopover(c, ready)
		}
		if !failed {
			widgets.IconButton(c.Key("external"), icons.External, locales.ReaderOpenExternal(), false).OnClick(r.openExternally)
		}
	})
}

func (r *bookReader) layoutPopover(c *ui.Context, ready bool) {
	label := locales.ReaderLayout()
	button := widgets.Button(c.Key("layout"), widgets.Ghost, nil, "Aa").Label(label).Tooltip(label).Disabled(!ready).
		Expanded(r.showLayout)
	if r.showLayout {
		button.Background(pal().Selected).TextColor(pal().TextAccent)
	}
	if button.Clicked() {
		r.showLayout = !r.showLayout
	}
	ui.PopoverBase(c.Key("layout-popover"), button, &r.showLayout, func(panel ui.Element) {
		popoverPanel(panel, button, 296).Padding(theme.Space16).Gap(theme.Space16).Children(func() {
			ui.Row(c.Key("font-size")).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, locales.ReaderFontSize()).Grow(1).FontSize(13).FontWeight(600)
				r.fontControls(c, ready)
			})
			ui.Column(c.Key("page-mode")).Gap(theme.Space6).AlignItems(ui.Stretch).Children(func() {
				readerLayoutChoices(c, locales.ReaderPageMode(), r.state.PageMode, []readerLayoutChoice{
					{"single", locales.ReaderSingleColumn()},
					{"double", locales.ReaderDoubleColumn()},
					{"scroll", locales.ReaderScrollMode()},
				}, r.setPageMode)
				if r.state.PageMode == "double" && !r.state.DoubleSpread {
					ui.Text(c, locales.ReaderSingleColumnFallback()).FontSize(12).TextColor(pal().TextSecondary)
				}
			})
			if r.state.CanSetWritingMode {
				readerLayoutChoices(c.Key("writing-mode"), locales.ReaderWritingMode(), r.state.WritingMode, []readerLayoutChoice{
					{"original", locales.ReaderOriginalWritingMode()},
					{"horizontal", locales.ReaderHorizontalWritingMode()},
					{"vertical", locales.ReaderVerticalWritingMode()},
				}, r.setWritingMode)
			}
		})
	})
}

type readerLayoutChoice struct {
	value string
	label string
}

func readerLayoutChoices(c *ui.Context, label, value string, choices []readerLayoutChoice, selectValue func(string)) {
	ui.Column(c).Gap(theme.Space6).AlignItems(ui.Stretch).Children(func() {
		ui.Text(c, label).FontSize(13).FontWeight(600)
		selected := 0
		for i, choice := range choices {
			if choice.value == value {
				selected = i
				break
			}
		}
		before := selected
		segments := ui.SegmentedBase(c, &selected, len(choices))
		segments.Track.Padding(theme.Space2).Gap(theme.Space2).AlignItems(ui.Stretch).
			Radius(theme.RadiusMD).Background(pal().Subtle).Label(label).Children(func() {
			for i, choice := range choices {
				button := segments.Segment(i).Grow(1).Basis(0).MinWidth(0).Height(theme.ControlS).Radius(theme.RadiusSM).Label(choice.label)
				fg := pal().TextSecondary
				if i == selected {
					button.Background(pal().SurfaceRaised).Shadow(0, 1, 2, 0, ui.RGBA(26, 23, 18, 0.08))
					fg = pal().Text
				} else if button.Hovered() {
					fg = pal().Text
				}
				button.Children(func() { ui.Text(c, choice.label).SingleLine().FontSize(12).FontWeight(500).TextColor(fg) })
			}
		})
		if selected != before {
			selectValue(choices[selected].value)
		}
	})
}

func (r *bookReader) fontControls(c *ui.Context, ready bool) {
	size := r.state.FontSize
	if size == 0 {
		size = readerDefaultFont
	}
	ui.Row(c.Key("font")).Height(theme.ControlM).Gap(theme.Space2).Padding(theme.Space2).AlignItems(ui.Center).
		Background(pal().Subtle).Radius(theme.RadiusMD).Children(func() {
		widgets.ButtonSized(c.Key("smaller"), widgets.Ghost, nil, "A−", theme.ControlS).
			Label(locales.ReaderSmallerText()).Tooltip(locales.ReaderSmallerText()).Disabled(!ready || size <= readerMinFont).
			OnClick(func() { r.changeFont(-readerFontStep) })
		widgets.ButtonSized(c.Key("reset"), widgets.Ghost, nil, strconv.Itoa(size)+"%", theme.ControlS).
			MinWidth(58).Font(theme.FontMono).Label(locales.ReaderResetText()).Tooltip(locales.ReaderResetText()).
			Disabled(!ready).OnClick(r.resetFont)
		widgets.ButtonSized(c.Key("larger"), widgets.Ghost, nil, "A+", theme.ControlS).
			Label(locales.ReaderLargerText()).Tooltip(locales.ReaderLargerText()).Disabled(!ready || size >= readerMaxFont).
			OnClick(func() { r.changeFont(readerFontStep) })
	})
}

func (r *bookReader) contents(c *ui.Context, ready bool) {
	ui.Column(c.Key("contents")).Width(theme.SidebarWidth).Shrink(0).AlignItems(ui.Stretch).
		Background(pal().BgSidebar).BorderWidth(0, 1, 0, 0).BorderColor(pal().BorderSubtle).Children(func() {
		if ready && r.find.active {
			r.findPanel(c)
			return
		}
		ui.Row(c).Padding(theme.Space12, theme.Space16).AlignItems(ui.Center).Children(func() {
			widgets.Overline(c, locales.EditorContents()).Grow(1)
			if ready && !r.state.FixedLayout {
				widgets.IconButton(c.Key("find"), icons.Search, locales.ReaderFind(), false).OnClick(r.openFind)
			}
		})
		if !ready {
			return
		}
		if len(r.state.TOC) == 0 {
			ui.Text(c, locales.ReaderNoContents()).Margin(0, theme.Space16).
				FontSize(12).TextColor(pal().TextSecondary)
			return
		}
		ui.List(c.Key("chapters"), nil, len(r.state.TOC), func(i int) {
			chapter := r.state.TOC[i]
			saved, ok := r.notes.summaries[chapter.Href]
			if !ok {
				r.chapter(c, chapter)
				return
			}
			ui.Row(c.Key(i)).AlignItems(ui.Center).Gap(theme.Space4).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).AlignItems(ui.Stretch).Children(func() { r.chapter(c, chapter) })
				widgets.ButtonSized(c.Key("summary"), widgets.Ghost, nil, locales.ReadingSummary(), theme.ControlS).
					Label(locales.ReadingChapterSummary() + " · " + chapter.Label).OnClick(func() {
					if r.enterNotes() {
						r.openNote(saved)
					}
				})
			})
		}).Grow(1).MinHeight(0).Gap(theme.Space2).
			Padding(0, theme.Space8, theme.Space16, theme.Space8).AlignItems(ui.Stretch)
	})
}

func (r *bookReader) chapter(c *ui.Context, chapter readerChapter) {
	pad := float32(theme.Space8 + min(chapter.Depth, 5)*theme.Space12)
	if chapter.Href == "" {
		ui.Text(c, chapter.Label).Padding(theme.Space6, theme.Space8, theme.Space6, pad).
			FontSize(12).FontWeight(600).MaxLines(2).TextColor(pal().TextSecondary)
		return
	}
	selected := chapter.Href == r.state.ActiveHref
	render := ui.ButtonBase(c).MinHeight(theme.ControlS).Padding(theme.Space6, theme.Space8, theme.Space6, pad).
		Radius(theme.RadiusSM).AlignItems(ui.Center).Label(chapter.Label).Tooltip(chapter.Label).Selected(selected)
	fg := pal().Text
	if selected {
		render.Background(pal().Selected)
		fg = pal().TextAccent
	} else if render.Hovered() {
		render.Background(pal().Hover)
	}
	render.OnClick(func() { r.goTo(chapter.Href) }).Children(func() {
		line := ui.Text(c, chapter.Label).Grow(1).MinWidth(0).MaxLines(2).FontSize(13).TextColor(fg)
		if selected {
			line.FontWeight(600)
		}
	})
}

func (r *bookReader) page(c *ui.Context, ready, failed bool) {
	ui.Column(c.Key("page")).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Background(pal().Surface).Children(func() {
		if r.web != nil && !failed {
			ui.WebView(c.Key("book"), r.web).Grow(1).MinWidth(0).MinHeight(0).HandleInput(r.wheelInput)
		}
		if ready {
			return
		}
		// Keep the WebView laid out while the engine starts so the restored
		// page uses the same viewport as it will when shown.
		ui.Column(c.Key("page-status")).Absolute().Top(0).Right(0).Bottom(0).Left(0).
			Background(pal().Surface).Center().Gap(theme.Space12).Padding(theme.Space32).Children(func() {
			if failed {
				ui.Icon(c, icons.Alert).FontSize(26).TextColor(pal().Warning.FG)
				ui.Text(c, locales.ReaderError()).TextAlign(ui.Center).FontSize(16).FontWeight(600)
				if r.state.Error != "" {
					ui.Text(c, r.state.Error).MaxWidth(420).TextAlign(ui.Center).FontSize(13).TextColor(pal().TextSecondary).Selectable()
				}
				widgets.Button(c, widgets.Secondary, icons.External, locales.ReaderOpenExternal()).OnClick(r.openExternally)
				return
			}
			ui.Icon(c, icons.BookOpen).FontSize(26).TextColor(pal().IconMuted)
			ui.Text(c, locales.ReaderLoading()).FontSize(14).FontWeight(500).TextColor(pal().TextSecondary)
			ui.Progress(c, -1).Width(92).Height(3).Label(locales.ReaderLoading())
		})
	})
}

func (r *bookReader) footer(c *ui.Context, ready bool) {
	showPaging := r.state.FixedLayout || r.state.PageMode != "scroll"
	leftIcon, rightIcon := icons.ChevronLeft, icons.ChevronRight
	leftLabel, rightLabel := locales.ReaderPreviousPage(), locales.ReaderNextPage()
	leftAction, rightAction := r.previous, r.next
	if r.state.RightToLeft {
		leftLabel, rightLabel = rightLabel, leftLabel
		leftAction, rightAction = rightAction, leftAction
	}
	ui.Row(c.Key("footer")).Height(48).Padding(0, theme.Space16).Gap(theme.Space12).AlignItems(ui.Center).
		Background(pal().Chrome).BorderWidth(1, 0, 0, 0).BorderColor(pal().BorderSubtle).Children(func() {
		if showPaging {
			widgets.IconButton(c.Key("left"), leftIcon, leftLabel, false).Disabled(!ready).OnClick(leftAction)
		}
		ui.Row(c).Grow(1).MinWidth(0).Gap(theme.Space10).AlignItems(ui.Center).Children(func() {
			if ready && r.state.Progress != nil {
				fraction := min(1, max(0, *r.state.Progress))
				percent := int(math.Round(fraction * 100))
				ui.Progress(c.Key("progress"), fraction).Grow(1).Height(3).Label(locales.ReaderProgress(percent))
				ui.Text(c, strconv.Itoa(percent)+"%").Font(theme.FontMono).FontSize(12).TextColor(pal().TextSecondary)
			}
		})
		if ready {
			r.finishBookButton(c)
		}
		if showPaging {
			widgets.IconButton(c.Key("right"), rightIcon, rightLabel, false).Disabled(!ready).OnClick(rightAction)
		}
	})
}
