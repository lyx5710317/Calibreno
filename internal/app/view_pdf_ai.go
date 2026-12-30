//go:build !lite

package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
)

func (a *App) pdfAIPane(c *ui.Context) {
	ed, saved := &a.pdfAIEdit, a.settings.PDFAI
	busy := ed.busy || a.busy != ""
	pane(c, func() {
		serviceMessage(c, locales.PdfAIHelp(), false)
		widgets.Hairline(c)
		before := *ed
		if a.canShareAssistant() || ed.useAssistant {
			if ui.Checkbox(c, &ed.useAssistant, locales.AiUseReader()).Disabled(busy).Changed() {
				ed.key = ""
				if ed.useAssistant {
					ed.independentURL, ed.baseURL = ed.baseURL, a.settings.Assistant.Endpoint
					if ed.model == "" {
						ed.model = a.settings.Assistant.Model
					}
				} else {
					ed.baseURL = ed.independentURL
				}
			}
		}
		if a.connection(sectionAI).UsePDFAPI {
			serviceMessage(c, locales.AiShareWarning(), false)
		}
		if ed.useAssistant && saved.KeyID != "" {
			serviceMessage(c, locales.AiReplaceKey(), true)
		}
		aiConnectionFields(c, &ed.baseURL, &ed.model, &ed.key, ed.useAssistant, busy, saved.KeyID != "" && ed.baseURL == saved.BaseURL)
		if before != *ed {
			ed.status = ""
		}
		widgets.Hairline(c)
		ui.Text(c, locales.PdfAITestHint()).FontSize(12).TextColor(pal().TextSecondary)
		changed := ed.changed(saved)
		ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			if widgets.Button(c, widgets.Primary, nil, locales.PdfAISave()).
				Disabled(busy || !changed || strings.TrimSpace(ed.baseURL) == "" || strings.TrimSpace(ed.model) == "").Clicked() {
				a.savePDFAI(false)
			}
			if widgets.Button(c, widgets.Secondary, nil, locales.PdfAITest()).
				Disabled(busy || changed || saved.BaseURL == "" || saved.Model == "").Clicked() {
				a.testPDFAI()
			}
			if saved.KeyID != "" && widgets.Button(c, widgets.Secondary, nil, locales.PdfAIClearKey()).Disabled(busy || changed).Clicked() {
				a.savePDFAI(true)
			}
			if ed.busy {
				ui.Spinner(c).Size(14, 14)
			}
		})
		if ed.status != "" {
			color := pal().TextSecondary
			if ed.failed {
				color = pal().Danger.FG
			}
			ui.Text(c, ed.status).FontSize(12).TextColor(color)
		}
	})
}
