//go:build !lite

package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/widgets"
)

func (r *bookReader) bookAuthorization(c *ui.Context) {
	t := &r.tools
	window, h := c.Size()
	width := r.sidebarWidth(window)
	ui.Scroll(c.Key("book-consent")).Grow(1).MinHeight(0).Padding(12, 24).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Width(min(420, width-48)).MinHeight(max(0, h-202)).Gap(12).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			if h >= 590 {
				coverOf(c, r.book, r.a.cover(r.book, 252), 90, 124, false)
			}
			ui.Text(c, r.book.Title).FontSize(21).FontWeight(600).MaxLines(2).Tooltip(r.book.Title).TextAlign(ui.Center)
			info := strings.ToUpper(r.positionKey().Format)
			if r.file.Size > 0 {
				info += " · " + humanSize(r.file.Size)
			}
			if len(r.book.Authors) > 0 {
				info = strings.Join(r.book.Authors, "、") + " · " + info
			}
			ui.Text(c, info).FontSize(13).TextColor(pal().TextSecondary).MaxLines(2).TextAlign(ui.Center)
			ui.Column(c).Width(max(268, min(336, width-92))).Gap(10).AlignItems(ui.Stretch).Children(func() {

				if t.cancel != nil {
					status := locales.ReadingBookUpload()
					if t.checking {
						status = locales.ReadingCloudCheck()
					}
					serviceMessage(c, status, false)
					r.waitTool(c, r.stopAssistant)
					return
				}
				serviceMessage(c, t.message, t.bad)
				r.connectButton(c)

			})
		})
	})
}

func (r *bookReader) connectButton(c *ui.Context) {
	if r.history.checkFailed {
		widgets.Button(c, widgets.Primary, icons.Refresh, locales.ReadingCloudRetry()).Height(40).OnClick(func() { r.resumeDialog(false) })
		return
	}
	title := locales.ReadingBookDialog()
	label := locales.ReadingBookApprove()
	if len(r.tools.thread.Turns) > 0 {
		title = locales.ReadingBookReconnect()
		label = title
	}
	widgets.Button(c, widgets.Primary, icons.BookOpen, title).Label(label).Height(40).Disabled(!r.supportsAttachedBook()).OnClick(r.authorizeBook)
	ui.Text(c, locales.ReadingBookConsent()).FontSize(12).TextAlign(ui.Center).TextColor(pal().TextSecondary)
}

func (r *bookReader) effortPicker(c *ui.Context) {
	t := &r.tools
	b := widgets.MenuButton(c.Key("thinking"), widgets.Ghost, nil, locales.ReadingThink()).Padding(0, 8).TextColor(pal().TextSecondary).Disabled(t.cancel != nil || t.saving).Expanded(t.thinking)
	if b.Clicked() {
		t.thinking = !t.thinking
		t.showPrompts = false
	}
	ui.PopoverBase(c.Key("thinking-options"), b, &t.thinking, func(panel ui.Element) {
		popoverPanel(panel, b, 264).AttachTo(b, ui.AnchorTopStart, ui.AnchorBottomStart).Padding(14).Gap(10).Children(func() {
			value := r.a.settings.ReadingEffort
			mode := "on"
			if value == "" || value == "off" {
				mode = value
			}
			group := func(title, selected string, values, labels []string) {
				ui.Text(c, title).FontSize(13).FontWeight(600)
				ui.Row(c.Key(title)).Gap(6).Children(func() {
					for i, id := range values {
						active := id == selected
						fg, bg := pal().Text, pal().Surface
						if active {
							fg, bg = pal().TextOnAccent, pal().Accent
						}
						chip := ui.ButtonBase(c.Key(i)).MinWidth(50).Height(32).Grow(1).Center().Radius(8).Background(bg).Label(title + " · " + labels[i]).Selected(active)
						if !active {
							chip.Border(1, pal().Border)
							if chip.Hovered() {
								chip.Background(pal().Hover)
							}
						}
						chip.OnClick(func() {
							if active {
								return
							}
							r.a.settings.ReadingEffort = id
							r.a.saveSettings()
						}).Children(func() { ui.Text(c, labels[i]).FontSize(13).TextColor(fg) })
					}
				})
			}
			group(locales.ReadingThink(), mode, []string{"", "on", "off"}, []string{locales.ReadingThinkDefault(), locales.ReadingThinkOn(), locales.ReadingEffortOff()})
			if mode != "off" {
				if value == "" {
					value = "on"
				}
				group(locales.ReadingEffort(), value, []string{"on", "low", "high", "max"}, []string{locales.ReadingThinkDefault(), locales.ReadingEffortLow(), locales.ReadingEffortHigh(), locales.ReadingEffortMax()})
			}
		})
	})
}
