//go:build !lite

package app

import (
	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/widgets"
	"dalibre/internal/readingstate"
	"github.com/egoist/mygo/ui"
	"time"
)

func (r *bookReader) cloudMenu(c *ui.Context, locked bool) {
	t := &r.tools
	b := widgets.IconButton(c.Key("more"), icons.More, locales.ReadingMore(), t.more).Disabled(locked)
	if b.Clicked() {
		t.more = !t.more
		t.thinking, t.showPrompts = false, false
	}
	ui.PopoverBase(c.Key("chat-options"), b, &t.more, func(panel ui.Element) {
		popoverPanel(panel, b, 226).Padding(8).Gap(4).Children(func() {
			ui.Checkbox(c, &t.keep, locales.ReadingSaveHistory()).MinWidth(0)
			if !r.supportsBookService() {
				return
			}
			widgets.Hairline(c)
			connected := t.inBook && r.bookAvailable()
			if connected {
				ui.Text(c, locales.ReadingBookReady()+" · DeepSeek").FontSize(12).TextColor(pal().TextSecondary)
				widgets.Button(c, widgets.Ghost, icons.Refresh, locales.ReadingBookReconnect()).Justify(ui.Start).OnClick(func() {
					t.more = false
					t.confirmFile = r.history.link
					t.replacing = true
				})
			}
			widgets.Button(c, widgets.Ghost, icons.BookOpen, locales.ReadingCloudManage()).Justify(ui.Start).OnClick(r.listCloud)
			if connected {
				widgets.Button(c, widgets.Ghost, icons.Trash, locales.ReadingCloudDelete()).Justify(ui.Start).OnClick(func() {
					t.more = false
					t.confirmFile = r.history.link
				})
			}
		})
	})
}

func (r *bookReader) cloudActions(c *ui.Context) {
	t := &r.tools
	ui.Row(c).Height(48).Gap(8).Padding(0, 16).AlignItems(ui.Center).Children(func() {
		widgets.IconButton(c, icons.ChevronLeft, locales.ReadingBack(), false).Disabled(t.cancel != nil).OnClick(r.backInSidebar)
		ui.Text(c, locales.ReadingCloudTitle()).FontSize(16).FontWeight(600)
	})
	ui.Scroll(c.Key("cloud-list")).Padding(8, 16).Grow(1).MinHeight(0).Gap(12).AlignItems(ui.Stretch).Children(func() {
		ui.Text(c, locales.ReadingCloudAccount()).TextColor(pal().TextSecondary).FontSize(13)
		serviceMessage(c, t.message, t.bad)
		if t.cancel != nil {
			ui.Progress(c, -1).Height(3)
			return
		}
		if u := t.confirmFile; u.Reference != "" {
			r.cloudItem(c, u, false)
			label, action := locales.ReadingCloudConfirm(), locales.ReadingCloudDelete()
			if t.replacing {
				label, action = locales.ReadingCloudReplace(), locales.ReadingBookReconnect()
			}
			ui.Text(c, label).FontSize(14)
			ui.Row(c).Wrap().Justify(ui.End).Gap(6).Children(func() {
				widgets.Button(c, widgets.Ghost, nil, locales.ReadingCancelRemove()).OnClick(r.backInSidebar)
				widgets.Button(c, widgets.Secondary, nil, action).OnClick(func() {
					if t.replacing {
						r.uploadBook(u)
					} else {
						r.deleteUpload()
					}
				})
			})
			return
		}
		if len(t.cloudFiles) == 0 && !t.bad {
			serviceMessage(c, locales.ReadingCloudEmpty(), false)
		}
		for i, u := range t.cloudFiles {
			r.cloudItem(c.Key(i), u, true)
			widgets.Hairline(c)
		}
	})
}

func (r *bookReader) cloudItem(c *ui.Context, u readingstate.Upload, remove bool) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Column(c).MinWidth(0).Grow(1).Gap(4).Children(func() {
			ui.Text(c, u.Title).FontSize(14).FontWeight(500).MaxLines(2).Tooltip(u.Title)
			info := u.Format
			if u.Uploaded != 0 {
				info += " · " + time.Unix(0, u.Uploaded).Format("2006-01-02 15:04")
			}
			ui.Text(c, info).FontSize(12).TextColor(pal().TextSecondary)
		})
		if remove {
			widgets.IconButton(c, icons.Trash, locales.ReadingCloudDelete(), false).Label(locales.ReadingCloudDelete() + " · " + u.Title).OnClick(func() { r.tools.confirmFile = u })
		}
	})
}
