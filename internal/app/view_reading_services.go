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
	hint, testHint := locales.ReadingDavHint(), locales.ReadingTestDav()
	if ai {
		hint, testHint = locales.ReadingAiHint(), locales.ReadingTestAI()
	}
	pane(c.Key(serviceTitle(kind)), func() {
		if ai && a.readers.modelWindow != nil {
			serviceMessage(c, locales.ReadingModelInUse(), false)
			return
		}
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
			if ai {
				ui.Text(c, hint).FontSize(12).TextColor(pal().TextSecondary).Grow(1)
			} else {
				heading(c, serviceTitle(kind), hint)
			}
			if conf.Enabled {
				label := locales.ReadingActive()
				if e.session.Enabled {
					label = locales.ReadingSessionOnly()
				}
				ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(pal().TextAccent)
			}
		})
		widgets.Hairline(c)
		if conf.Enabled && !e.editing {
			detail := conf.Model
			if !ai {
				detail = conf.Account + " · " + conf.Space
			}
			serviceSummary(c, conf.Endpoint, detail)
			if ai {
				switch {
				case conf.UsePDFAPI:
					serviceMessage(c, locales.AiFromPDF(), false)
				case a.settings.PDFAI.UseAssistant:
					serviceMessage(c, locales.AiFromReader(), false)
				}
			} else {
				ids := a.selectedIDs()
				serviceMessage(c, locales.CloudGuide(), false)
				if len(ids) != 0 {
					serviceMessage(c, locales.CloudSelection(a.lib.Root, len(ids)), false)
				}
				ui.Row(c).Gap(theme.Space8).Wrap().Children(func() {
					widgets.Button(c, widgets.Primary, icons.Upload, locales.CloudBackup()).Disabled(!a.canOpenCloud(ids, false)).OnClick(func() { a.openCloud(ids, false) })
					widgets.Button(c, widgets.Secondary, icons.Download, locales.CloudRestore()).Disabled(!a.canOpenCloud(nil, true)).OnClick(func() { a.openCloud(nil, true) })
				})
				widgets.Hairline(c)
			}
			ui.Row(c).Gap(theme.Space8).Wrap().Children(func() {
				if ai {
					widgets.Button(c, widgets.Secondary, nil, locales.AiEditConnection()).Disabled(a.pdfAIEdit.busy).OnClick(a.editAssistant)
				}
				if e.session.Enabled {
					widgets.Button(c, widgets.Primary, nil, locales.RememberConnection()).Disabled(ai && a.pdfAIEdit.busy).OnClick(func() { a.rememberReading(kind) })
				}
				label := locales.ReadingDisconnect()
				if ai && conf.UsePDFAPI {
					label = locales.AiUnlink()
				}
				widgets.Button(c, widgets.Secondary, icons.X, label).Disabled(ai && a.pdfAIEdit.busy).OnClick(func() { a.disconnectReading(kind) })
			})
			serviceMessage(c, e.message, true)
			return
		}
		d := &e.draft
		before, pw := *d, e.password
		if ai {
			if root := pdfServiceRoot(a.settings.PDFAI); root != "" {
				if ui.Checkbox(c, &d.UsePDFAPI, locales.AiUsePDF()).Disabled(a.pdfAIEdit.busy).Changed() {
					e.password = ""
					if d.UsePDFAPI {
						e.independentURL, d.Endpoint = d.Endpoint, root
						if d.Model == "" {
							d.Model = a.settings.PDFAI.Model
						}
					} else {
						d.Endpoint = e.independentURL
					}
				}
			}
		}
		shared := ai && d.UsePDFAPI
		if ai {
			aiConnectionFields(c, &d.Endpoint, &d.Model, &e.password, shared, false, e.reuseKey(conf))
			if e.editing && a.settings.PDFAI.UseAssistant {
				serviceMessage(c, locales.AiLinkedAddress(), false)
			}
		} else {
			labeled(c, locales.ReadingEndpoint(), func() {
				ui.TextInput(c, &d.Endpoint).Label(locales.ReadingEndpoint()).Placeholder("https://example.org/dav/")
			})
			ui.Row(c).Gap(theme.Space12).Children(func() {
				widgets.Field(c, locales.CommonUsername(), "", func() { ui.TextInput(c, &d.Account).Label(locales.CommonUsername()) })
				widgets.Field(c, locales.ReadingAppPassword(), "", func() { ui.TextInput(c, &e.password).Label(locales.ReadingAppPassword()).Password() })
			})
			labeled(c, locales.ReadingSpace(), func() {
				ui.TextInput(c, &d.Space).Label(locales.ReadingSpace()).Placeholder("calibreno")
				serviceMessage(c, locales.ReadingSpaceHint(), false)
			})
		}
		ui.Column(c).Gap(theme.Space8).Children(func() {
			ui.Checkbox(c, &d.Local, locales.ReadingLocal())
			ui.Checkbox(c, &e.remember, locales.ReadingRemember()).Disabled(e.editing && !e.session.Enabled)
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
			busy := (e.editing || shared) && a.pdfAIEdit.busy
			label := locales.ReadingEnable()
			if e.editing {
				label = locales.CommonSave()
				widgets.Button(c, widgets.Secondary, nil, locales.CommonCancel()).OnClick(e.cancelEdit)
			}
			widgets.Button(c, widgets.Secondary, icons.Refresh, locales.ReadingTest()).Disabled(incomplete || busy).OnClick(func() { a.probeReading(kind) })
			widgets.Button(c, widgets.Primary, nil, label).Disabled(!e.verified || busy).OnClick(func() { a.enableReading(kind) })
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

// A shared connection has one editable owner. Its other consumer displays
// the bound URL and edits only its own model, never a second secret.
func aiConnectionFields(c *ui.Context, address, model, key *string, shared, busy, savedKey bool) {
	before := *address
	labeled(c, locales.PdfAIBaseURL(), func() {
		ui.TextInput(c, address).Label(locales.PdfAIBaseURL()).Placeholder("https://api.example.com/v1").Disabled(busy || shared)
	})
	if before != *address || shared {
		*key = ""
	}
	ui.Row(c).Gap(theme.Space12).Children(func() {
		widgets.Field(c, locales.PdfAIModel(), "", func() {
			ui.TextInput(c, model).Label(locales.PdfAIModel()).Disabled(busy)
		})
		if shared {
			return
		}
		widgets.Field(c, locales.PdfAIKey(), "", func() {
			input := ui.TextInput(c, key).Label(locales.PdfAIKey()).Password().Disabled(busy)
			if savedKey {
				input.Placeholder(locales.PdfAIKeySaved())
			} else {
				input.Placeholder(locales.PdfAIKeyOptional())
			}
		})
	})
}
