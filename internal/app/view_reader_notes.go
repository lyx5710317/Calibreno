package app

import (
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/readingstate"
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
	if !edit {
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
	ui.Scroll(c.Key(key)).Grow(1).MinHeight(0).Padding(theme.Space16).Gap(theme.Space12).AlignItems(ui.Stretch).Children(func() {
		if b == nil {
			r.noteList(c)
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
						renderReadingAnswer(c.Key("note-body"), b.data.Answer, b.data.Sources, r.visitNote)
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
				renderReadingAnswer(c, b.data.Answer, b.data.Sources, r.visitNote)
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

func (r *bookReader) noteSource(c *ui.Context, b *bookNote, edit bool) {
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
			label := locales.ReadingUnderline()
			if len(b.data.Sources) > 1 && len([]rune(src.Quote)) >= 160 {
				label = locales.ReadingUnderlineFull()
			}
			ui.Checkbox(c.Key(b.source), &b.checked[b.source], label)
		} else if !edit && slices.Contains(b.data.Marks, src.Range) {
			serviceMessage(c, locales.ReadingUnderlined(), false)
		}
	})
}

func (r *bookReader) noteList(c *ui.Context) {
	n := &r.notes
	shown := 0
	for _, row := range n.items {
		if n.filter != "" && !slices.Contains(row.Marks, n.filter) {
			continue
		}
		shown++
		ctx := c.Key(row.ID)
		readerCard(ctx, func() {
			if row.SummaryHref != "" {
				widgets.Overline(ctx, locales.ReadingChapterSummary())
			}
			ui.ButtonBase(ctx).Label(row.Title).AlignItems(ui.Stretch).OnClick(func() { r.openNote(row.Item) }).Children(func() {
				ui.Text(ctx, row.Title).FontSize(14).FontWeight(600).MaxLines(3)
			})
			r.noteActions(ctx, row.Item)
		})
	}
	if shown == 0 {
		serviceMessage(c, locales.ReadingNoNotes(), false)
	}
}

func (r *bookReader) noteActions(c *ui.Context, item readingstate.Item) {
	ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
		if r.notes.removing == item.ID {
			widgets.ButtonSized(c, widgets.Secondary, nil, locales.ReadingCancelRemove(), theme.ControlS).OnClick(func() { r.notes.removing = "" })
			widgets.ButtonSized(c, widgets.Danger, nil, locales.ReadingConfirmRemove(), theme.ControlS).OnClick(func() { r.deleteNote(item) })
			return
		}
		ui.Text(c, time.Unix(0, item.Updated).Local().Format("2006-01-02 15:04")).FontSize(12).TextColor(pal().TextSecondary).Grow(1)
		widgets.ButtonSized(c, widgets.Ghost, nil, locales.ReadingRemoveItem(), theme.ControlS).OnClick(func() { r.notes.removing = item.ID })
	})
}
