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
		ui.Column(c).Gap(theme.Space6).Children(func() {
			ui.Text(c, locales.SettingsSectionPdfAI()).FontSize(16).FontWeight(600)
			ui.Text(c, locales.PdfAIHelp()).FontSize(12).TextColor(pal().TextSecondary)
		})
		labeled(c, locales.PdfAIBaseURL(), func() {
			ui.TextInput(c, &ed.baseURL).Label(locales.PdfAIBaseURL()).Placeholder("https://api.example.com/v1").Disabled(busy)
		})
		labeled(c, locales.PdfAIModel(), func() {
			ui.TextInput(c, &ed.model).Label(locales.PdfAIModel()).Disabled(busy)
		})
		labeled(c, locales.PdfAIKey(), func() {
			input := ui.TextInput(c, &ed.key).Label(locales.PdfAIKey()).Password().Disabled(busy)
			if saved.KeyID != "" {
				input.Placeholder(locales.PdfAIKeySaved())
			} else {
				input.Placeholder(locales.PdfAIKeyOptional())
			}
		})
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
