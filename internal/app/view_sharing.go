package app

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/smartdevice"
)

// Sharing and AI agents (Figma "13 · Sharing & AI agents"): what
// Dalibre serves has two buttons in the toolbar. Sharing is the library
// shared with reading apps over OPDS; AI agents is MCP, which shows the
// agent at work and what it did (view_agents.go). Each opens a popover to
// turn its server on and off, copy its address and reach its Settings
// section.

// The servers are named by their protocols, in every language.
const nameOPDS = "OPDS"

// sharingButton is the SharingIndicator in a toolbar, with its popover:
// OPDS, then wireless devices (device.go). It is on while either is, and
// is named for wireless devices when only they are on.
func (a *App) sharingButton(c *ui.Context) {
	sh, w := a.settings.OPDS.Share, a.settings.Wireless
	failed := sh.On && a.share != nil && a.share.err != nil
	if _, bad := a.deviceStatus(); w.On && bad {
		failed = true
	}
	label := nameOPDS
	if w.On && !sh.On {
		label = locales.WirelessName()
	}
	dot := pal().Success.FG
	if failed {
		dot = pal().Danger.FG
	}
	b := widgets.IndicatorButton(c, icons.Wifi, label, a.sharingOpen, sh.On || w.On, dot)
	if b.Clicked() {
		a.sharingOpen = !a.sharingOpen
	}
	ui.PopoverBase(c, b, &a.sharingOpen, func(panel ui.Element) {
		popoverPanel(panel, b, 360).Children(func() {
			a.shareBlock(c)
			widgets.Hairline(c)
			a.wirelessBlock(c)
		})
	})
}

// popoverPanel gives a toolbar button's popover its look, under the
// button's end.
func popoverPanel(panel, anchor ui.Element, width float32) ui.Element {
	return panel.AttachTo(anchor, ui.AnchorBottomEnd, ui.AnchorTopEnd).Margin(theme.Space6, 0, 0, 0).
		Width(width).Radius(theme.RadiusLG).Background(pal().SurfaceRaised).Border(1, pal().Border).
		Shadow(0, 2, 6, 0, ui.RGBA(26, 23, 18, 0.08)).Shadow(0, 24, 48, -8, ui.RGBA(26, 23, 18, 0.18)).AlignItems(ui.Stretch)
}

// sharingBlock is a server's head in its popover: its name and status,
// its Settings section, its switch, and its address while it runs; close
// closes the popover.
func (a *App) sharingBlock(c *ui.Context, title, status string, statusColor ui.Color, on *bool, openSettings func(), address string, close *bool) {
	ui.Column(c.Key(title)).Padding(theme.Space12, theme.Space12, theme.Space12, theme.Space16).Gap(theme.Space10).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).Gap(theme.Space10).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
				ui.Text(c, title).FontSize(14).FontWeight(600)
				ui.Text(c, status).FontSize(12).TextColor(statusColor).MaxLines(2)
			})
			if widgets.IconButton(c, icons.Settings, locales.SharingSettingsTooltip(title), false).Clicked() {
				*close = false
				openSettings()
			}
			ui.Switch(c, on).Label(title)
		})
		if address != "" {
			ui.Row(c).Padding(0, 0, 0, theme.Space10).Radius(theme.RadiusSM).Background(pal().Subtle).AlignItems(ui.Center).Children(func() {
				ui.Text(c, address).Font(theme.FontMono).FontSize(12).Selectable().SingleLine().Grow(1).MinWidth(0)
				if widgets.IconButton(c, icons.Copy, locales.SettingsCopyAddress(), false).Clicked() {
					mygo.Clipboard.Write(transfer.TextData(address))
					a.toast("%s", locales.SettingsCopied(address))
				}
			})
		}
	})
}

// shareBlock is sharing over OPDS in the Sharing popover.
func (a *App) shareBlock(c *ui.Context) {
	sh := &a.settings.OPDS.Share
	status, color, address := locales.SharingOff(), pal().TextTertiary, ""
	if st := a.share; sh.On {
		switch {
		case st != nil && st.err != nil:
			status, color = presentError(st.err), pal().Danger.FG
		case st == nil || st.server == nil:
			status, color = locales.SettingsStarting(), pal().TextSecondary
		default:
			status, color, address = locales.SettingsSharing(), pal().Success.FG, a.shareAddress()
			if a.lib == nil {
				status = locales.SettingsSharingNoLibrary()
			} else if n := st.opds.Readers(); n > 0 {
				status = locales.SettingsSharingReaders(n)
			}
		}
	}
	on := sh.On
	a.sharingBlock(c, nameOPDS, status, color, &on, func() { a.openSettings(sectionOPDS) }, address, &a.sharingOpen)
	if on != sh.On {
		sh.On = on
		a.saveSettings()
		a.applyShare()
	}
}

// wirelessBlock is wireless devices in the Sharing popover.
func (a *App) wirelessBlock(c *ui.Context) {
	w := &a.settings.Wireless
	status, bad := a.deviceStatus()
	color := pal().TextTertiary
	switch {
	case bad:
		color = pal().Danger.FG
	case a.connectedDevice() != nil:
		color = pal().Success.FG
	case w.On:
		color = pal().TextSecondary
	}
	on := w.On
	a.sharingBlock(c, locales.WirelessName(), status, color, &on, func() { a.openTransferSettings(transferKOReader) }, a.deviceAddress(), &a.sharingOpen)
	if on != w.On {
		w.On = on
		a.saveSettings()
		a.applyDevice()
	}
}

// ---- Settings › Transfer › KOReader

// wirelessEdit is the wireless connection's fields while they are edited.
type wirelessEdit struct {
	loaded   bool
	port, pw string
}

func (a *App) wirelessPane(c *ui.Context) {
	w := &a.settings.Wireless
	ed := &a.wirelessEdit
	if !ed.loaded {
		ed.loaded = true
		ed.port = ""
		if w.Port > 0 {
			ed.port = strconv.Itoa(w.Port)
		}
		if w.Password && a.secrets != nil {
			secrets := a.secrets
			a.run(func() {
				pw, _ := secrets.Get(wirelessSecret)
				a.post(func() { ed.pw = pw })
			})
		}
	}
	pane(c, func() {
		ui.Column(c).Gap(theme.Space10).AlignItems(ui.Stretch).Children(func() {
			ui.Row(c).Gap(theme.Space16).AlignItems(ui.Start).Children(func() {
				heading(c, locales.WirelessName(), locales.WirelessBody())
				on := w.On
				ui.Switch(c, &on).Label(locales.WirelessName())
				if on != w.On {
					w.On = on
					a.saveSettings()
					a.applyDevice()
				}
			})
			if !w.On {
				return
			}
			status, bad := a.deviceStatus()
			color, ic := pal().TextSecondary, icons.Wifi
			switch {
			case bad:
				color, ic = pal().Danger.FG, icons.Alert
			case a.connectedDevice() != nil:
				color = pal().Success.FG
			}
			addr := a.deviceAddress()
			ui.Row(c).Padding(theme.Space6, theme.Space6, theme.Space6, theme.Space12).MinHeight(44).Gap(theme.Space10).Radius(theme.RadiusMD).Background(pal().Subtle).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, ic).FontSize(16).TextColor(color)
				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
					if addr != "" {
						ui.Text(c, addr).Font(theme.FontMono).FontSize(12).Selectable()
					}
					ui.Text(c, status).FontSize(12).TextColor(color)
				})
				if addr != "" && widgets.IconButton(c, icons.Copy, locales.SettingsCopyAddress(), false).Clicked() {
					mygo.Clipboard.Write(transfer.TextData(addr))
					a.toast("%s", locales.SettingsCopied(addr))
				}
			})
			req := w.Password
			ui.Checkbox(c, &req, locales.WirelessRequirePassword())
			ui.Row(c).Gap(theme.Space12).AlignItems(ui.End).Children(func() {
				ui.Column(c).Width(120).AlignItems(ui.Stretch).Children(func() {
					labeled(c, locales.SettingsPortLabel(), func() {
						ui.TextInput(c, &ed.port).Label(locales.SettingsPortLabel()).Placeholder(strconv.Itoa(smartdevice.DefaultPort))
					})
				})
				if req {
					widgets.Field(c, locales.CommonPassword(), "", func() { ui.TextInput(c, &ed.pw).Label(locales.CommonPassword()).Password() })
				}
				port := 0
				text := strings.TrimSpace(ed.port)
				var perr error
				if text != "" {
					port, perr = strconv.Atoi(text)
				}
				bad := perr != nil || port < 0 || port > 65535 || req && ed.pw == ""
				changed := req != w.Password || port != w.Port || req
				if widgets.Button(c, widgets.Primary, nil, locales.SettingsApply()).Disabled(bad || !changed).Clicked() {
					w.Port, w.Password = port, req
					a.saveSettings()
					pw, secrets := ed.pw, a.secrets
					a.run(func() {
						if secrets != nil && req {
							secrets.Set(wirelessSecret, pw)
						}
						a.post(a.restartDevice)
					})
				}
			})
			ui.Text(c, locales.WirelessNote()).FontSize(12).TextColor(pal().TextTertiary)
		})
	})
}
