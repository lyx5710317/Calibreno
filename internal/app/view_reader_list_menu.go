package app

import (
	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/widgets"
	"github.com/egoist/mygo/ui"
)

// Each list owns one menu. Keep its trigger in the focus order even before hover.
type readerListMenu struct {
	id   string
	open bool
}

func (m *readerListMenu) show(c *ui.Context, id, title string, visible bool, content func(closeMenu func())) {
	active := m.open && m.id == id
	b := widgets.IconButton(c.Key("overflow"), icons.More, locales.ReadingMore()+" · "+title, active).Size(28, 28)
	if !visible && !active && !b.Hovered() && !b.Focused() {
		b.Opacity(0)
	}
	if b.Clicked() {
		m.id, m.open = id, !active
	}
	if m.id != id {
		return
	}
	ui.PopoverBase(c.Key("actions"), b, &m.open, func(panel ui.Element) {
		popoverPanel(panel, b, 164).Padding(5).Gap(2).Children(func() {
			content(func() { m.open = false })
		})
	})
}
