//go:build !lite

package app

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/settings"
)

const deepSeekRoot = "https://api.deepseek.com"

const modelTitleHeight = 48

type readerModelConfig struct {
	a       *App
	win     *mygo.Window
	editor  serviceEditor
	initial settings.ReadingService
	pdf     settings.PDFAI
	preset  bool
}

func (r *bookReader) openModelConfig() {
	a := r.a
	if r.win == nil || r.closed || r.tools.cancel != nil || r.tools.pending != nil {
		return
	}
	if w := a.readers.modelWindow; w != nil {
		w.Focus()
		return
	}
	if a.readers.ai.editing || a.readers.ai.cancel != nil || a.pdfAIEdit.busy {
		r.tools.message, r.tools.bad = locales.ReadingModelInUse(), true
		return
	}
	d := a.newReaderModelConfig()
	// Match the reader chrome, including the drag region and resize borders.
	// A single custom close action replaces the system caption buttons.
	height := 550
	if pdfServiceRoot(d.pdf) == "" && !d.pdf.UseAssistant && !d.editor.draft.Local {
		height = 488
	}
	d.win = mygo.NewWindow(mygo.WindowOptions{
		Title: locales.ReadingModelConfig(), Parent: r.win, Modal: true, SkipTaskbar: true,
		TitleBarStyle: mygo.TitleBarHiddenInset, TitleBarHeight: modelTitleHeight, HideWindowButtons: true,
		Width: 500, Height: height, MinWidth: 400, MinHeight: 380, DisableMinimize: true, DisableMaximize: true,
		BackgroundColor: "light-dark(#f9f9f8, #111110)", Content: ui.View(d.view),
	})
	a.readers.modelWindow = d.win
	d.win.OnClosed(d.dispose)
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *App) newReaderModelConfig() *readerModelConfig {
	conf, live := a.connection(sectionAI), &a.readers.ai
	d := &readerModelConfig{a: a, initial: conf, pdf: a.settings.PDFAI}
	d.editor = serviceEditor{draft: conf, editing: conf.Enabled, remember: conf.Enabled && !live.session.Enabled,
		independentURL: conf.Endpoint, session: live.session, sessionSecret: live.sessionSecret}
	if !conf.Enabled {
		d.editor.draft.Endpoint = deepSeekRoot
		d.editor.draft.Model = "deepseek-flash"
	}
	d.preset = strings.TrimRight(d.editor.draft.Endpoint, "/") == deepSeekRoot
	return d
}

func (d *readerModelConfig) dispose() {
	d.editor.resetTest()
	d.editor.password, d.editor.sessionSecret = "", ""
	if d.a.readers.modelWindow == d.win {
		d.a.readers.modelWindow = nil
		if d.a.win != nil {
			d.a.win.Invalidate()
		}
	}
	d.win = nil
}

func (d *readerModelConfig) close() {
	if d.win != nil {
		d.win.Close()
	} else {
		d.dispose()
	}
}

func (d *readerModelConfig) current() bool {
	a := d.a
	if a.connection(sectionAI) != d.initial || a.settings.PDFAI != d.pdf || a.readers.ai.session != d.editor.session {
		d.editor.resetTest()
		d.editor.message = locales.ReadingModelChanged()
		return false
	}
	if a.pdfAIEdit.busy || a.readers.ai.cancel != nil || a.readers.ai.editing {
		d.editor.message = locales.ReadingModelInUse()
		return false
	}
	return true
}

func (d *readerModelConfig) probe() {
	if d.current() {
		d.a.probeEditor(sectionAI, &d.editor, func() {
			if d.win != nil {
				d.win.Invalidate()
			}
		})
	}
}

func (d *readerModelConfig) save() {
	if d.current() && d.a.enableEditor(sectionAI, &d.editor) {
		d.close()
	}
}

func (d *readerModelConfig) provider(preset bool) {
	e := &d.editor
	e.resetTest()
	e.password, d.preset = "", preset
	if preset {
		e.draft.Endpoint, e.draft.Model, e.draft.Local = deepSeekRoot, "deepseek-flash", false
	} else {
		e.draft.Endpoint, e.draft.Model = "", ""
	}
}

func (d *readerModelConfig) view(c *ui.Context) {
	sys := c.Theme()
	c.SetTheme(theme.Use(sys.Dark).Theme(sys))
	c.OnWindowShortcut(0, ui.KeyEscape, d.close)
	e := &d.editor
	f := &e.draft
	busy := e.cancel != nil
	ui.Column(c).Fill().AlignItems(ui.Stretch).Background(pal().BgApp).TextColor(pal().Text).Children(func() {
		ui.Row(c.Key("title-bar")).Height(modelTitleHeight).Shrink(0).Padding(0, 16, 0, 24).AlignItems(ui.Center).
			Background(pal().BgApp).BorderWidth(0, 0, 1, 0).BorderColor(pal().BorderSubtle).Children(func() {
			ui.Row(c.Key("drag-title")).Grow(1).MinWidth(0).Height(modelTitleHeight - 1).AlignItems(ui.Center).DragWindow().Children(func() {
				ui.Text(c, locales.ReadingModelConfig()).FontSize(16).FontWeight(600).SingleLine().MinWidth(0)
			})
			widgets.IconButton(c.Key("close-model"), icons.X, locales.WidgetsClose(), false).OnClick(d.close)
		})
		ui.Scroll(c).Grow(1).MinHeight(0).Padding(16, 24).Gap(12).AlignItems(ui.Stretch).Children(func() {
			before, key := *f, e.password
			if root := pdfServiceRoot(d.pdf); root != "" {
				if ui.Checkbox(c, &f.UsePDFAPI, locales.AiUsePDF()).Disabled(busy).Changed() {
					e.password = ""
					if f.UsePDFAPI {
						e.independentURL, f.Endpoint = f.Endpoint, root
						if f.Model == "" {
							f.Model = d.pdf.Model
						}
					} else {
						f.Endpoint = e.independentURL
					}
				}
			}
			if !f.UsePDFAPI {
				labeled(c, locales.ReadingProvider(), func() {
					names := []string{"DeepSeek", locales.ReadingCustomService()}
					value := names[1]
					if d.preset {
						value = names[0]
					}
					if ui.Select(c, &value, names).Label(locales.ReadingProvider()).Disabled(busy || d.pdf.UseAssistant).Changed() {
						d.provider(value == names[0])
					}
				})
			}
			labeled(c, locales.PdfAIBaseURL(), func() {
				ui.TextInput(c, &f.Endpoint).Label(locales.PdfAIBaseURL()).Placeholder("https://api.example.com/v1").Disabled(busy || f.UsePDFAPI || d.pdf.UseAssistant)
			})
			if f.Endpoint != before.Endpoint {
				e.password = ""
				if !f.UsePDFAPI {
					d.preset = strings.TrimRight(f.Endpoint, "/") == deepSeekRoot
				}
			}
			if !f.UsePDFAPI {
				labeled(c, locales.PdfAIKey(), func() {
					hint := locales.PdfAIKeyOptional()
					if e.reuseKey(d.initial) {
						hint = locales.PdfAIKeySaved()
					}
					ui.TextInput(c.Key(f.Endpoint), &e.password).Label(locales.PdfAIKey()).Password().Placeholder(hint).Disabled(busy)
				})
			}
			labeled(c, locales.PdfAIModel(), func() { ui.TextInput(c, &f.Model).Label(locales.PdfAIModel()).Disabled(busy) })
			if *f != before || e.password != key {
				e.resetTest()
			}
			if d.pdf.UseAssistant {
				serviceMessage(c, locales.AiLinkedAddress(), false)
			}
			ui.Column(c).Gap(8).AlignItems(ui.Start).Children(func() {
				if !d.preset || f.Local || f.UsePDFAPI {
					ui.Checkbox(c, &f.Local, locales.ReadingLocal()).Disabled(busy)
				}
				ui.Checkbox(c, &e.remember, locales.ReadingRemember()).Disabled(busy || e.editing && !e.session.Enabled)
			})
			switch {
			case e.message != "":
				serviceMessage(c, e.message, true)
			case e.verified:
				serviceMessage(c, locales.ReadingTestOK(), false)
			default:
				serviceMessage(c, locales.ReadingTestAI(), false)
			}
		})
		widgets.Hairline(c)
		ui.Row(c).Height(60).Shrink(0).Padding(0, 24).Gap(10).AlignItems(ui.Center).Children(func() {
			if busy {
				ui.Progress(c, -1).Width(86).Height(3).Label(locales.ReadingTest())
			} else {
				widgets.Button(c, widgets.Secondary, nil, locales.ReadingTest()).Disabled(strings.TrimSpace(f.Model) == "" || strings.TrimSpace(f.Endpoint) == "").OnClick(d.probe)
			}
			ui.Box(c).Grow(1)
			widgets.Button(c, widgets.Secondary, nil, locales.CommonCancel()).OnClick(d.close)
			widgets.Button(c, widgets.Primary, nil, locales.CommonSave()).Disabled(!e.verified || busy).OnClick(d.save)
		})
	})
}
