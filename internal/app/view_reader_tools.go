package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/readingai"
	"dalibre/internal/readingsync"
	"dalibre/internal/settings"
)

func (r *bookReader) toolsPanel(c *ui.Context) {
	t := &r.tools
	kind := t.panel
	title := serviceTitle(kind)
	conf := r.a.connection(kind)
	ui.Column(c.Key("tools")).Width(336).Shrink(0).AlignItems(ui.Stretch).
		Background(pal().BgSidebar).BorderWidth(0, 0, 0, 1).BorderColor(pal().BorderSubtle).Children(func() {
		ui.Row(c).Padding(theme.Space10, theme.Space16).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(14).FontWeight(600).Grow(1)
			widgets.IconButton(c.Key("close-tools"), icons.X, locales.ReadingClosePanel(), false).OnClick(r.closeTools)
		})
		widgets.Hairline(c)
		ui.Scroll(c.Key(title)).Grow(1).MinHeight(0).Padding(theme.Space16).Gap(theme.Space12).AlignItems(ui.Stretch).Children(func() {
			switch {
			case !conf.Enabled:
				serviceMessage(c, locales.ReadingDisabled(), false)
				widgets.Button(c, widgets.Secondary, icons.Settings, locales.ReadingConnect()).OnClick(r.openToolSettings)
			case kind == sectionAI:
				r.assistantPanel(c, conf)
			case kind == sectionDAV:
				r.syncPanel(c, conf)
			}
			serviceMessage(c, t.message, t.bad)
		})
	})
}

func (r *bookReader) waitTool(c *ui.Context) {
	ui.Row(c).Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
		ui.Progress(c, -1).Grow(1).Height(3).Label(serviceTitle(r.tools.panel))
		widgets.ButtonSized(c, widgets.Secondary, nil, locales.ReadingStop(), theme.ControlS).OnClick(func() {
			r.stopTool()
			r.tools.preview = false
			r.tools.answer = readingai.Answer{}
		})
	})
}

func assistantMode(mode readingai.Mode) string {
	switch mode {
	case readingai.Ask:
		return locales.ReadingAsk()
	case readingai.Summarize:
		return locales.ReadingSummary()
	}
	return locales.ReadingExplain()
}

func (r *bookReader) assistantPanel(c *ui.Context, conf settings.ReadingService) {
	t := &r.tools
	if t.cancel != nil {
		r.waitTool(c)
		if t.preview {
			serviceMessage(c, locales.ReadingResponding(), false)
		}
		if t.answer.Text != "" {
			ui.Text(c, t.answer.Text).FontSize(14).Selectable()
		}
		return
	}
	if t.answer.Text != "" {
		ui.Row(c).Gap(theme.Space8).Children(func() {
			widgets.ButtonSized(c, widgets.Secondary, icons.Copy, locales.ReadingCopy(), theme.ControlS).OnClick(func() { copyText(t.answer.Text) })
			widgets.ButtonSized(c, widgets.Secondary, nil, locales.ReadingAgain(), theme.ControlS).OnClick(func() { t.answer = readingai.Answer{} })
		})
		ui.Text(c, t.answer.Text).FontSize(14).Selectable()
		widgets.Hairline(c)
		widgets.Button(c, widgets.Ghost, icons.Bookmark, locales.ReadingLocate()+" [1]").OnClick(func() { r.goTo(t.source.Locator) })
		for _, ref := range t.answer.References {
			if !ref.Valid {
				serviceMessage(c, fmt.Sprintf("[%d] %s", ref.ID, locales.ReadingNoReference()), true)
			}
		}
		return
	}
	if t.preview {
		serviceSummary(c, conf.Endpoint, conf.Model+" · "+assistantMode(t.mode))
		if t.question != "" {
			widgets.Overline(c, locales.ReadingQuestion())
			ui.Text(c, t.question).Selectable().FontSize(13)
		}
		widgets.Overline(c, locales.ReadingSource()+" [1]")
		ui.Text(c, t.source.Text).FontSize(13).Selectable()
		if t.source.Parts > 1 {
			serviceMessage(c, locales.ReadingOnlyPart(), false)
		}
		ui.Row(c).Gap(theme.Space8).Children(func() {
			widgets.Button(c, widgets.Secondary, nil, locales.ReadingEdit()).OnClick(func() { t.preview = false })
			widgets.Button(c, widgets.Primary, icons.Send, locales.ReadingSend()).OnClick(r.sendQuestion)
		})
		return
	}
	serviceMessage(c, locales.ReadingModel()+" · "+conf.Model, false)
	ui.Row(c).Gap(theme.Space8).Children(func() {
		widgets.Button(c, widgets.Secondary, nil, locales.ReadingSelection()).Grow(1).OnClick(func() { r.readPassage(false, 0) })
		widgets.Button(c, widgets.Secondary, nil, locales.ReadingChapter()).Grow(1).OnClick(func() { r.readPassage(true, 0) })
	})
	if t.source.Locator == "" {
		if t.message == "" {
			serviceMessage(c, locales.ReadingNoText(), false)
		}
		return
	}
	if t.source.Chapter != "" {
		ui.Text(c, t.source.Chapter).FontSize(12).FontWeight(500).MaxLines(2)
	}
	if t.source.Parts > 1 {
		i, n := t.source.Part, t.source.Parts
		ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			widgets.IconButton(c.Key("prev-part"), icons.ChevronLeft, locales.ReaderPreviousPage(), false).Disabled(i == 0).OnClick(func() { r.readPassage(t.chapter, i-1) })
			ui.Text(c, fmt.Sprintf("%s %d / %d", locales.ReadingPart(), i+1, n)).Grow(1).TextAlign(ui.Center).FontSize(12)
			widgets.IconButton(c.Key("next-part"), icons.ChevronRight, locales.ReaderNextPage(), false).Disabled(i == n-1).OnClick(func() { r.readPassage(t.chapter, i+1) })
		})
		serviceMessage(c, locales.ReadingOnlyPart(), false)
	}
	labeled(c, locales.ReadingSource(), func() {
		ui.TextArea(c, &t.source.Text).Lines(4, 6).Label(locales.ReadingSource())
	})
	readerLayoutChoices(c.Key("ai-mode"), locales.ReadingOperation(), string(t.mode), []readerLayoutChoice{
		{string(readingai.Explain), locales.ReadingExplain()},
		{string(readingai.Ask), locales.ReadingAsk()},
		{string(readingai.Summarize), locales.ReadingSummary()},
	}, func(v string) { t.mode = readingai.Mode(v) })
	labeled(c, locales.ReadingQuestion(), func() {
		ui.TextArea(c, &t.question).Lines(2, 4).Label(locales.ReadingQuestion())
	})
	widgets.Button(c, widgets.Primary, nil, locales.ReadingPreview()).Disabled(strings.TrimSpace(t.source.Text) == "").OnClick(r.reviewQuestion)
}

func (r *bookReader) syncPanel(c *ui.Context, conf settings.ReadingService) {
	t := &r.tools
	serviceSummary(c, conf.Endpoint, conf.Space)
	if t.cancel != nil {
		r.waitTool(c)
		return
	}
	p := t.plan
	if p == nil {
		serviceMessage(c, locales.ReadingSyncInfo(), false)
		widgets.Button(c, widgets.Primary, icons.Refresh, locales.ReadingSyncNow()).OnClick(func() { r.syncPosition(syncCompare) })
		return
	}
	title := locales.ReadingConfirmJump()
	if p.Action == readingsync.Conflict {
		title = locales.ReadingConflict()
	}
	ui.Text(c, title).FontWeight(600).FontSize(13)
	if local := p.LocalPosition(); local != nil {
		serviceSummary(c, fmt.Sprintf("%s  %.2f%%", locales.ReadingThisDevice(), local.Fraction*100), t.locations[0].label())
	}
	if remote := p.Remote; remote != nil {
		serviceSummary(c, fmt.Sprintf("%s  %.2f%%  ·  %s", locales.ReadingRemote(), remote.Position.Fraction*100, remote.Updated.Local().Format("01-02 15:04")), t.locations[1].label())
	}
	if p.LocalPosition() != nil && p.Action == readingsync.Conflict {
		widgets.Button(c, widgets.Secondary, icons.Upload, locales.ReadingUseLocal()).OnClick(func() { r.syncPosition(syncLocal) })
	}
	if p.Remote != nil {
		widgets.Button(c, widgets.Secondary, icons.Download, locales.ReadingUseCloud()).OnClick(func() { r.syncPosition(syncRemote) })
	}
	widgets.Button(c, widgets.Ghost, nil, locales.ReadingLater()).OnClick(r.closeTools)
}
