package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
)

func serviceTitle(kind settingsSection) string {
	if kind == sectionAI {
		return locales.ReadingAssistant()
	}
	return locales.ReadingDav()
}
func serviceSummary(c *ui.Context, endpoint, detail string) {
	ui.Column(c).Padding(theme.Space12).Gap(theme.Space4).Background(pal().Subtle).Radius(theme.RadiusMD).AlignItems(ui.Stretch).Children(func() {
		ui.Text(c, endpoint).FontSize(12).Selectable()
		if detail != "" {
			ui.Text(c, detail).FontSize(12).TextColor(pal().TextSecondary).Selectable()
		}
	})
}

func serviceMessage(c *ui.Context, s string, bad bool) {
	if s == "" {
		return
	}
	fg := pal().TextSecondary
	if bad {
		fg = pal().Warning.FG
	}
	ui.Text(c, s).FontSize(12).TextColor(fg)
}

func (a *App) readingServicePane(c *ui.Context, kind settingsSection) {
	e, _ := a.service(kind)
	conf := a.connection(kind)
	ai := kind == sectionAI
	hint, testHint, placeholder := locales.ReadingDavHint(), locales.ReadingTestDav(), "https://example.org/dav/"
	if ai {
		hint, testHint, placeholder = locales.ReadingAiHint(), locales.ReadingTestAI(), "https://example.org/v1"
	}
	pane(c.Key(serviceTitle(kind)), func() {
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
			heading(c, serviceTitle(kind), hint)
			if conf.Enabled {
				label := locales.ReadingActive()
				if e.session.Enabled {
					label = locales.ReadingSessionOnly()
				}
				ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(pal().TextAccent)
			}
		})
		widgets.Hairline(c)
		if conf.Enabled {
			detail := conf.Model
			if !ai {
				detail = conf.Account + " · " + conf.Space
			}
			serviceSummary(c, conf.Endpoint, detail)
			if !ai {
				unavailable := a.lib == nil || a.busy != "" || a.loading || a.batch.loading
				ids := a.selectedIDs()
				serviceMessage(c, locales.CloudGuide(), false)
				ui.Row(c).Gap(theme.Space8).Wrap().Children(func() {
					widgets.Button(c, widgets.Primary, icons.Upload, locales.CloudBackup()).Disabled(unavailable || len(ids) == 0).OnClick(func() { a.openCloud(ids, false) })
					widgets.Button(c, widgets.Secondary, icons.Download, locales.CloudRestore()).Disabled(unavailable).OnClick(func() { a.openCloud(nil, true) })
				})
				widgets.Hairline(c)
			}
			ui.Row(c).Children(func() {
				widgets.Button(c, widgets.Secondary, icons.X, locales.ReadingDisconnect()).OnClick(func() { a.disconnectReading(kind) })
			})
			serviceMessage(c, e.message, true)
			return
		}
		d := &e.draft
		before, pw := *d, e.password
		labeled(c, locales.ReadingEndpoint(), func() {
			ui.TextInput(c, &d.Endpoint).Label(locales.ReadingEndpoint()).Placeholder(placeholder)
		})
		ui.Row(c).Gap(theme.Space12).Children(func() {
			label := locales.ReadingToken()
			if ai {
				widgets.Field(c, locales.ReadingModel(), "", func() { ui.TextInput(c, &d.Model).Label(locales.ReadingModel()) })
			} else {
				label = locales.ReadingAppPassword()
				widgets.Field(c, locales.CommonUsername(), "", func() { ui.TextInput(c, &d.Account).Label(locales.CommonUsername()) })
			}
			widgets.Field(c, label, "", func() { ui.TextInput(c, &e.password).Label(label).Password() })
		})
		if !ai {
			labeled(c, locales.ReadingSpace(), func() {
				ui.TextInput(c, &d.Space).Label(locales.ReadingSpace()).Placeholder("calibreno")
				serviceMessage(c, locales.ReadingSpaceHint(), false)
			})
		}
		ui.Column(c).Gap(theme.Space8).Children(func() {
			ui.Checkbox(c, &d.Local, locales.ReadingLocal())
			ui.Checkbox(c, &e.remember, locales.ReadingRemember())
		})
		if *d != before || pw != e.password {
			e.resetTest()
			if before.Endpoint != d.Endpoint || before.Account != d.Account {
				e.password = ""
			}
		}
		widgets.Hairline(c)
		ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			if e.cancel != nil {
				ui.Progress(c, -1).Width(84).Height(3).Label(locales.ReadingTest())
				widgets.Button(c, widgets.Secondary, nil, locales.CommonCancel()).OnClick(e.resetTest)
				return
			}
			incomplete := strings.TrimSpace(d.Endpoint) == "" || ai && strings.TrimSpace(d.Model) == "" || !ai && strings.TrimSpace(d.Space) == ""
			widgets.Button(c, widgets.Secondary, icons.Refresh, locales.ReadingTest()).Disabled(incomplete).OnClick(func() { a.probeReading(kind) })
			widgets.Button(c, widgets.Primary, nil, locales.ReadingEnable()).Disabled(!e.verified).OnClick(func() { a.enableReading(kind) })
		})
		switch {
		case e.message != "":
			serviceMessage(c, e.message, true)
		case e.verified:
			serviceMessage(c, locales.ReadingTestOK(), false)
		default:
			serviceMessage(c, testHint, false)
		}
	})
}
