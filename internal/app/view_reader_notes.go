package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/edition"
	"dalibre/internal/readingrecord"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

func (r *bookReader) notesPanel(c *ui.Context) {
	t, shelf := &r.tools, &r.notes
	b := shelf.opened
	edit := shelf.editing()
	if edit {
		b = shelf.draft
	}
	if t.cancel != nil {
		ui.Progress(c, -1).Height(3).Label(locales.ReadingNotes())
		return
	}
	if shelf.older && len(shelf.previous) > 0 {
		r.previousNotesPanel(c)
		return
	}
	var rows []readingstate.NoteIndex
	if b == nil {
		rows = shelf.matches()
		r.noteFilters(c, len(rows))
	}
	if !edit && (b != nil || shelf.filter != "" || shelf.fromAssistant) {
		ui.Row(c.Key("nav")).Padding(theme.Space8, theme.Space16).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			widgets.ButtonSized(c, widgets.Ghost, icons.ChevronLeft, locales.ReadingBack(), theme.ControlS).OnClick(func() {
				t.message, t.bad = "", false
				if b != nil && !shelf.direct {
					shelf.opened = nil
					return
				}
				if shelf.filter != "" {
					shelf.filter = ""
					return
				}
				r.leaveNotes()
			})
			if b == nil && shelf.filter != "" {
				ui.Text(c, locales.ReadingRelatedNotes()).SingleLine().MinWidth(0).Grow(1).FontSize(13).TextColor(pal().TextSecondary)
			}
			if b != nil {
				ui.Text(c, b.label()).Grow(1).MinWidth(0).SingleLine().FontSize(13).TextColor(pal().TextAccent)
				widgets.ButtonSized(c, widgets.Secondary, nil, locales.ReadingEditNote(), theme.ControlS).OnClick(func() { r.editNote(*b) })
			}
		})
	}
	key := "notes"
	if b != nil {
		key = fmt.Sprintf("note/%s/%t", b.item.ID, edit)
	}
	scroll := ui.Scroll(c.Key(key)).Grow(1).MinHeight(0).Padding(theme.Space16).Gap(theme.Space12).AlignItems(ui.Stretch)
	if b == nil {
		scroll.Gap(6).TrackScroll(&shelf.scroll)
	} else {
		scroll.TrackScroll(&b.scroll)
	}
	scroll.Children(func() {
		if b == nil {
			r.noteList(c, rows)
			return
		}
		if edit {
			labeled(c, locales.ReadingNoteTitle(), func() { ui.TextInput(c.Key("title"), &b.item.Title).Label(locales.ReadingNoteTitle()) })
			widgets.Overline(c, b.label())
		} else {
			ui.Text(c, b.item.Title).FontSize(16).FontWeight(600).Selectable()
		}
		if b.data.Partial {
			serviceMessage(c, locales.ReadingPartialHits(), true)
		}
		r.noteSource(c, b, edit)
		if edit && b.item.ID == "" && b.data.Scope == "selection" && b.data.Body == "" && b.data.Thoughts == "" && len(shelf.previous) > 0 {
			widgets.ButtonSized(c, widgets.Ghost, icons.Refresh, locales.ReaderOldNotes(), theme.ControlS).OnClick(func() { r.loadPreviousNotes(0) })
		}
		if edit {
			labeled(c, locales.ReadingNoteBody(), func() {
				ui.TextArea(c.Key("body"), &b.data.Body).Label(locales.ReadingNoteBody()).Lines(3, 7)
			})
			labeled(c, locales.ReadingThoughts(), func() {
				ui.TextArea(c.Key("thoughts"), &b.data.Thoughts).Label(locales.ReadingThoughts()).Placeholder(locales.ReadingThoughtHint()).Lines(2, 5)
			})
		} else {
			if b.data.Body != "" {
				readerCard(c.Key("body"), func() {
					if b.data.Body == b.data.Answer {
						r.renderNoteAnswer(c.Key("note-body"), b.data)
					} else {
						ui.Text(c, b.data.Body).FontSize(14).Selectable()
					}
					widgets.ButtonSized(c, widgets.Ghost, icons.Copy, locales.ReadingCopyNote(), theme.ControlS).OnClick(func() { copyText(b.data.Body) })
				})
			}
			if b.data.Thoughts != "" {
				widgets.Overline(c, locales.ReadingThoughts())
				ui.Text(c, b.data.Thoughts).FontSize(14).Selectable()
			}
		}
		if b.data.Answer != "" {
			label := locales.ReadingOriginalAnswer()
			if b.original {
				label = locales.ReadingCollapse()
			}
			widgets.ButtonSized(c.Key("original"), widgets.Ghost, nil, label, theme.ControlS).OnClick(func() { b.original = !b.original })
			if b.original {
				if b.data.Generated > 0 {
					ui.Text(c, locales.ReadingGenerated()+" · "+time.Unix(0, b.data.Generated).Local().Format("2006-01-02 15:04")).FontSize(12).TextColor(pal().TextSecondary)
				}
				if b.data.Question != "" {
					ui.Text(c, b.data.Question).FontSize(13).TextColor(pal().TextAccent).Selectable()
				}
				r.renderNoteAnswer(c, b.data)
			}
		}
		if !edit {
			ui.Text(c, time.Unix(0, b.item.Updated).Local().Format("2006-01-02 15:04")).FontSize(12).TextColor(pal().TextSecondary)
		}
	})
	if t.message != "" {
		ui.Column(c).Padding(theme.Space6, theme.Space16).Children(func() { serviceMessage(c, t.message, t.bad) })
	}
	if edit {
		widgets.Hairline(c)
		ui.Row(c.Key("actions")).Padding(theme.Space12, theme.Space16).Gap(theme.Space8).Children(func() {
			widgets.Button(c, widgets.Secondary, nil, locales.ReadingCancelEdit()).OnClick(r.cancelNote)
			widgets.Button(c, widgets.Primary, icons.Bookmark, locales.ReadingCommitNote()).Grow(1).OnClick(r.saveNote)
		})
	} else if b != nil && b.data.Summary && r.a.connection(sectionAI).Enabled {
		ui.Column(c).Padding(theme.Space12, theme.Space16).AlignItems(ui.Stretch).Children(func() {
			widgets.Button(c, widgets.Secondary, icons.Refresh, locales.ReadingRegenerate()).OnClick(r.regenerateSummary)
		})
	}
}

func (r *bookReader) renderNoteAnswer(c *ui.Context, n readingstate.NoteData) {
	if n.Scope == string(readingrecord.Document) {
		r.renderBookAnswer(c, n.Answer)
		return
	}
	renderReadingAnswer(c, n.Answer, n.Sources, r.visitNoteSource)
}

func (r *bookReader) noteSource(c *ui.Context, b *bookNote, edit bool) {
	if len(b.data.Sources) == 0 {
		if b.data.Scope == string(readingrecord.Document) && b.data.Locator != "" {
			ui.Row(c.Key("chapter-location")).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Text(c, b.data.Chapter).FontSize(13).MinWidth(0).Grow(1).SingleLine().TextColor(pal().TextSecondary)
				widgets.ButtonSized(c, widgets.Secondary, nil, locales.ReadingLocate(), theme.ControlS).OnClick(func() { r.visitNote(b.data.Locator) })
			})
		}
		return
	}
	readerCard(c.Key("source"), func() {
		readerPager(c.Key("part"), locales.ReadingPart(), b.source, len(b.data.Sources), func(i int) { b.source = i; b.fullText = false })
		src := b.data.Sources[b.source]
		text := src.Quote
		if text == "" {
			text = src.Text
		}
		if src.Section > 0 {
			ui.Text(c, fmt.Sprintf("%s %d", locales.ReadingSection(), src.Section)).FontSize(12).TextColor(pal().TextSecondary)
		}
		if src.Chapter != "" {
			ui.Text(c, src.Chapter).FontSize(12).TextColor(pal().TextSecondary).MaxLines(2)
		}
		body := ui.Text(c, text).FontSize(13).Selectable()
		if !b.fullText {
			body.MaxLines(4)
		}
		ui.Row(c).Gap(theme.Space6).Children(func() {
			label := fmt.Sprintf("%s [%d]", locales.ReadingLocate(), b.source+1)
			widgets.ButtonSized(c, widgets.Secondary, nil, label, theme.ControlS).OnClick(func() { r.visitNote(src.Locator) })
			if len([]rune(text)) > 60 {
				more := locales.ReadingExpand()
				if b.fullText {
					more = locales.ReadingCollapse()
				}
				widgets.ButtonSized(c, widgets.Ghost, nil, more, theme.ControlS).OnClick(func() { b.fullText = !b.fullText })
			}
		})
		if edit && src.Range != "" {
			r.markStylePicker(c, b)
		} else if !edit && slices.Contains(b.data.Marks, src.Range) {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				markChip(c, b.data.MarkStyle, b.data.MarkColor)
				ui.Text(c, markStyleLabel(b.data.MarkStyle)).FontSize(12).TextColor(pal().TextSecondary)
			})
		}
	})
}

func markStyleLabel(style string) string {
	if style == "highlight" {
		return locales.ReadingHighlight()
	}
	return locales.ReadingLineMark()
}

func markTint(name string) ui.Color {
	switch name {
	case "yellow":
		return ui.Hex("#e8b528")
	case "orange":
		return ui.Hex("#ef8b42")
	case "green":
		return ui.Hex("#40b778")
	case "blue":
		return ui.Hex("#5d87ef")
	case "purple":
		return ui.Hex("#af80e8")
	}
	return pal().TextAccent
}

func markChip(c *ui.Context, style, color string) {
	ui.Box(c).Size(16, 16).Center().Children(func() {
		h := float32(3)
		if style == "highlight" {
			h = 11
		}
		ui.Box(c).Size(14, h).Radius(2).Background(markTint(color))
	})
}

func (r *bookReader) markStylePicker(c *ui.Context, b *bookNote) {
	on := b.checked[b.source]
	if len(b.data.Sources) > 1 && len([]rune(b.data.Sources[b.source].Quote)) >= 160 {
		ui.Text(c, locales.ReadingUnderlineFull()).FontSize(12).TextColor(pal().TextSecondary)
	}
	ui.Row(c.Key("styles")).Gap(4).Wrap().Children(func() {
		for i, label := range []string{locales.ReadingNoMark(), locales.ReadingHighlight(), locales.ReadingLineMark()} {
			active := []bool{!on, on && b.data.MarkStyle == "highlight", on && b.data.MarkStyle != "highlight"}[i]
			btn := widgets.ButtonSized(c.Key(i), widgets.Ghost, nil, label, theme.ControlS).Selected(active)
			if active {
				btn.Background(pal().Selected).TextColor(pal().TextAccent)
			}
			btn.OnClick(func() {
				b.checked[b.source] = i != 0
				if i != 0 {
					style := []string{"", "highlight", "underline"}[i]
					if style != b.data.MarkStyle || !readingstate.ValidMarkColor(b.data.MarkColor) {
						b.data.MarkColor = r.markColor(style)
					}
					b.data.MarkStyle = style
				}
			})
		}
	})
	if !on {
		return
	}
	labels := markColorLabels()
	ui.Row(c.Key("colors")).Gap(8).Children(func() {
		for i, name := range markColorNames {
			selected := name == b.data.MarkColor
			dot := ui.ButtonBase(c.Key(name)).Size(26, 26).Radius(13).Center().Label(labels[i]).Tooltip(labels[i]).Selected(selected)
			if selected || dot.Hovered() {
				dot.Background(pal().Surface).Border(1, pal().TextAccent)
			}
			dot.OnClick(func() { b.data.MarkColor = name }).Children(func() { ui.Box(c).Size(18, 18).Radius(9).Background(markTint(name)) })
		}
	})
}

func noteCategoryLabels() []string {
	return []string{locales.ReadingAllNotes(), locales.ReadingLineMark(), locales.ReadingAiNotes(), locales.ReadingHighlight(), locales.ReadingNotePersonal(), locales.ReadingProfiles(), locales.ReadingBookReport(), locales.ReadingBookTimeline()}
}

func (r *bookReader) noteFilters(c *ui.Context, count int) {
	n := &r.notes
	ui.Column(c.Key("filters")).Padding(10, 16, 0, 16).Gap(6).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(2).Children(func() {
			labels := noteCategoryLabels()
			title := locales.ReadingNotes()
			if n.category != 0 {
				title = labels[n.category]
			}
			ui.Text(c, fmt.Sprintf("%s  %d", title, count)).Grow(1).MinWidth(0).SingleLine().FontSize(14).FontWeight(600)
			btn := widgets.IconButton(c.Key("filter"), icons.Sliders, locales.ReadingFilterNotes(), n.filterOpen || n.category != 0)
			if btn.Clicked() {
				n.filterOpen = !n.filterOpen
			}
			ui.PopoverBase(c.Key("filter-list"), btn, &n.filterOpen, func(panel ui.Element) {
				popoverPanel(panel, btn, 154).Padding(6).Gap(2).Children(func() {
					for _, i := range []int{0, 3, 1, 4, 2, noteProfiles, noteTimeline, noteReports} {
						if !n.hasNoteCategory(i) {
							continue
						}
						if i == 2 && edition.Lite && !n.hasSavedAnswers {
							continue
						}
						b := widgets.Button(c.Key(i), widgets.Ghost, nil, labels[i]).Justify(ui.Start).Selected(n.category == i)
						if n.category == i {
							b.Background(pal().Selected).TextColor(pal().TextAccent)
						}
						b.OnClick(func() { n.category = i; n.filterOpen = false; n.scroll.Y = 0; n.folded = nil })
					}
				})
			})
			readingSortButton(c.Key("sort-notes"), n.order, orderNewest, len(n.items), func(order readerListOrder) {
				n.order = order
				n.scroll.Y = 0
			})
			r.readingExportButton(c.Key("export-notes"), sectionNotes, count)
		})
		if len(n.previous) > 0 {
			widgets.ButtonSized(c.Key("previous-edition"), widgets.Ghost, icons.ChevronLeft, locales.ReaderOldNotes(), theme.ControlS).OnClick(func() { r.loadPreviousNotes(0) })
		}
		if ui.TextInput(c.Key("find-note"), &n.query).Placeholder(locales.ReadingNoteSearch()).Label(locales.ReadingNoteSearch()).Changed() {
			n.scroll.Y = 0
			n.folded = nil
		}
	})
}

func (n *readerNotes) matches() []readingstate.NoteIndex {
	q := strings.ToLower(strings.TrimSpace(n.query))
	var out []readingstate.NoteIndex
	isRange := readingtext.IsTextRange(n.filter)
	// Cache only pointers. Parsing every CFI on every frame becomes
	// expensive in books with hundreds of highlighted passages.
	if n.order == orderPosition && n.byPosition == nil {
		n.byPosition = orderedReportRows(n.items)
	}
	for i := range n.items {
		row := n.items[i]
		if n.order == orderPosition {
			row = *n.byPosition[i]
		}
		if n.filter != "" && !(isRange && noteHasPassage(row, n.filter)) && !slices.Contains(row.Marks, n.filter) || !row.MatchesText(q) {
			continue
		}
		switch n.category {
		case 1:
			if len(row.Marks) == 0 || row.MarkStyle == "highlight" {
				continue
			}
		case 2:
			if !row.FromAI {
				continue
			}
		case 3:
			if len(row.Marks) == 0 || row.MarkStyle != "highlight" {
				continue
			}
		case noteProfiles:
			if row.Preset != "people" && row.Preset != "roles" {
				continue
			}
		case noteTimeline:
			if row.Preset != "timeline" {
				continue
			}
		case noteReports:
			if row.Preset != "report" {
				continue
			}
		case 4:
			if row.FromAI || row.Preview == "" {
				continue
			}
		}
		out = append(out, row)
	}
	if n.order == orderOldest {
		slices.Reverse(out)
	}
	return out
}

func (r *bookReader) noteList(c *ui.Context, rows []readingstate.NoteIndex) {
	n := &r.notes
	if len(rows) == 0 {
		ui.Column(c).Padding(32, 12).Center().Gap(12).Children(func() {
			ui.Icon(c, icons.Pencil).FontSize(28).TextColor(pal().IconMuted)
			if n.query != "" || n.filter != "" || n.category != 0 {
				ui.Text(c, locales.ReadingNoResults()).FontSize(14)
				widgets.Button(c, widgets.Secondary, nil, locales.MainClearFilters()).OnClick(func() { n.query, n.filter, n.category = "", "", 0; n.folded = nil })
			} else {
				ui.Text(c, locales.ReadingNoNotes()).FontSize(13).TextAlign(ui.Center).TextColor(pal().TextSecondary)
			}
		})
		return
	}
	var groups []noteReportSection
	byChapter := make(map[noteReportSection][]readingstate.NoteIndex)
	for _, row := range rows {
		section := reportSection(row)
		if byChapter[section] == nil {
			groups = append(groups, section)
		}
		byChapter[section] = append(byChapter[section], row)
	}
	for _, section := range groups {
		entries := byChapter[section]
		title := section.title
		key := section.kind + "/" + title
		group := c.Key(key)
		folded := n.folded[key]
		ui.ButtonBase(group).Justify(ui.Start).Height(26).Gap(6).AlignItems(ui.Center).Label(title).OnClick(func() {
			if n.folded == nil {
				n.folded = make(map[string]bool)
			}
			n.folded[key] = !folded
		}).Children(func() {
			icon := icons.ChevronDown
			if folded {
				icon = icons.ChevronRight
			}
			ui.Icon(c, icon).FontSize(14).TextColor(pal().IconMuted)
			ui.Text(c, title).FontSize(13).FontWeight(500).SingleLine().MinWidth(0).Grow(1).TextColor(pal().TextSecondary)
			ui.Text(c, fmt.Sprint(len(entries))).FontSize(12).TextColor(pal().TextSecondary)
		})
		if !folded {
			for _, entry := range entries {
				r.noteRow(group.Key(entry.ID), entry)
			}
		}
	}
}

func (r *bookReader) noteRow(c *ui.Context, row readingstate.NoteIndex) {
	n := &r.notes
	title := row.Title
	// The selection is the default title. Show it once, as the jump target.
	if title == shortReadingTitle(row.Excerpt) && !row.FromAI {
		title = locales.ReadingNotePersonal()
		if len(row.Marks) > 0 {
			title = markStyleLabel(row.MarkStyle)
		}
	}
	slot := ui.Column(c).AlignItems(ui.Stretch).Gap(4).Padding(5, 8).Radius(7)
	if slot.Hovered() {
		slot.Background(pal().Hover)
	}
	slot.Children(func() {
		ui.Row(c.Key("head")).Gap(6).AlignItems(ui.Center).Children(func() {
			if row.FromAI {
				ui.Icon(c, icons.Sparkle).FontSize(15).TextColor(pal().TextAccent)
			} else if len(row.Marks) > 0 {
				markChip(c, row.MarkStyle, row.MarkColor)
			} else {
				ui.Icon(c, icons.Pencil).FontSize(15).TextColor(pal().IconMuted)
			}
			btn := ui.ButtonBase(c.Key("open")).Grow(1).MinWidth(0).Height(28).Justify(ui.Start).AlignItems(ui.Center).Label(row.Title).Tooltip(row.Title).OnClick(func() { r.openNote(row.Item) })
			btn.Children(func() { ui.Text(c, title).SingleLine().MinWidth(0).FontSize(14).FontWeight(500) })
			n.menu.show(c, row.ID, row.Title, true, func(closeMenu func()) {
				if span := n.relatedPassage(row); n.filter == "" && span != "" {
					widgets.Button(c, widgets.Ghost, icons.BookOpen, locales.ReadingRelatedNotes()).Justify(ui.Start).OnClick(func() { closeMenu(); n.showRelated(span) })
				}
				widgets.Button(c, widgets.Ghost, icons.Pencil, locales.ReadingEditNote()).Justify(ui.Start).OnClick(func() { closeMenu(); r.openNoteWith(row.Item, "edit") })
				widgets.Button(c, widgets.Ghost, icons.Copy, locales.ReadingCopyNote()).Justify(ui.Start).OnClick(func() { closeMenu(); r.openNoteWith(row.Item, "copy") })
				widgets.Button(c, widgets.Ghost, icons.Trash, locales.ReadingRemoveItem()).Justify(ui.Start).OnClick(func() { closeMenu(); n.removing = row.ID })
			})
		})
		excerpt := row.Excerpt
		if excerpt != "" && row.Locator != "" {
			ui.ButtonBase(c.Key("excerpt")).Justify(ui.Start).AlignItems(ui.Stretch).Gap(8).Padding(2, 0).Label(locales.ReadingJumpPassage() + " · " + row.Title).Tooltip(locales.ReadingJumpPassage()).OnClick(func() { r.visitNote(row.Locator) }).Children(func() {
				tint := pal().Border
				if len(row.Marks) > 0 {
					tint = markTint(row.MarkColor)
				}
				ui.Box(c).Width(3).Radius(1).Background(tint)
				ui.Text(c, excerpt).Grow(1).MinWidth(0).MaxLines(2).FontSize(13).TextColor(pal().TextSecondary)
			})
		} else if excerpt != "" && excerpt != row.Title {
			ui.Text(c, excerpt).FontSize(13).MaxLines(2).TextColor(pal().TextSecondary)
		}
		if row.Preview != "" && row.Preview != row.Title {
			ui.Text(c, row.Preview).MaxLines(2).FontSize(13).TextColor(pal().TextSecondary)
		}
		if n.removing == row.ID {
			ui.Row(c.Key("confirm")).Gap(6).Children(func() {
				widgets.ButtonSized(c, widgets.Secondary, nil, locales.ReadingCancelRemove(), theme.ControlS).OnClick(func() { n.removing = "" })
				widgets.ButtonSized(c, widgets.Danger, nil, locales.ReadingConfirmRemove(), theme.ControlS).OnClick(func() { r.deleteNote(row.Item) })
			})
		}
	})
}

func (r *bookReader) readingExportButton(c *ui.Context, panel settingsSection, count int) {
	label := locales.ReadingExportMatchingNotes()
	if panel == sectionBookmarks {
		label = locales.ReadingExportBookmarks()
	}
	widgets.IconButton(c, icons.Download, label, false).Disabled(r.notes.exporting).PopoverMenuButton(func(m *ui.Menu) {
		if m.Item(label).Disabled(count == 0).Chosen() {
			if panel == sectionBookmarks {
				r.exportReading(readingExport{source: r.positionKey(), bookmarks: r.bookmarks.results()}, label)
			} else {
				r.exportReaderNotes()
			}
		}
		if m.Item(locales.ReadingExportAll()).Chosen() {
			r.exportReading(readingExport{source: r.positionKey(), all: true}, locales.ReadingExportAll())
		}
	})
}

type readerListOrder uint8

const (
	orderPosition readerListOrder = iota + 1
	orderNewest
	orderOldest
)

// Zero preserves the default ordering returned by each local query.
func readingSortButton(c *ui.Context, order, initial readerListOrder, count int, choose func(readerListOrder)) {
	if order == 0 {
		order = initial
	}
	labels := [...]string{orderPosition: locales.ReadingReadingOrder(), orderNewest: locales.ReadingRecent(), orderOldest: locales.ReadingOldest()}
	widgets.IconButton(c, icons.Sort, labels[order], order != initial).Disabled(count < 2).PopoverMenuButton(func(m *ui.Menu) {
		for _, option := range []readerListOrder{orderPosition, orderNewest, orderOldest} {
			if m.Item(labels[option]).Checked(order == option).Chosen() {
				choose(option)
			}
		}
	})
}
