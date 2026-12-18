package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/bookbackup"
)

func (a *App) cloudDialog(c *ui.Context) {
	d := a.cloud
	if d == nil {
		return
	}
	if d.lib != a.lib || a.connection(sectionDAV) != d.config {
		d.open = false
	}
	if d.open {
		widgets.DialogFrame(c, &d.open, 620, func() {
			ui.Text(c, d.title()).FontSize(16).FontWeight(600).Grow(1).SingleLine()
		}, func() {
			ui.Column(c).Padding(theme.Space24).Gap(theme.Space12).AlignItems(ui.Stretch).Children(func() {
				dest := strings.TrimRight(d.config.Endpoint, "/") + "/calibreno/v1/"
				serviceSummary(c, dest, strings.TrimPrefix(d.config.Account+" · "+d.config.Space, " · "))
				switch {
				case d.cancel != nil:
					v := -1.0
					if d.total > 0 {
						v = float64(d.transferred) / float64(d.total)
						serviceMessage(c, humanSize(d.transferred)+" / "+humanSize(d.total), false)
					}
					ui.Progress(c, v).Height(4).Label(d.title())
				case d.success != "":
					ui.Text(c, d.success).FontSize(14).FontWeight(500).TextColor(pal().TextAccent)
				case d.preview != nil:
					d.restoreRows(c)
				case d.restore && len(d.labels) > 0:
					labeled(c, locales.CloudSnapshots(), func() {
						if ui.Select(c, &d.snapshot, d.labels).Label(locales.CloudSnapshots()).Changed() {
							d.key, d.message = "", ""
						}
					})
					if d.current().Encrypted {
						labeled(c, locales.CloudKey(), func() { ui.TextInput(c, &d.key).Label(locales.CloudKey()).Password() })
					} else {
						serviceMessage(c, locales.CloudPlain(), true)
					}
				case len(d.plan) > 0:
					d.uploadFields(c)
				}
				serviceMessage(c, d.message, d.message != locales.CloudNoSnapshots())
			})
		}, func() {
			if d.success != "" {
				ui.Spacer(c)
				widgets.Button(c, widgets.Primary, nil, locales.CommonDone()).OnClick(func() { d.open = false })
				return
			}
			selected := d.picked()
			if len(selected) > 0 {
				files, size := selected.Totals()
				label := locales.CloudSummary(strconv.Itoa(len(selected)), strconv.Itoa(files), humanSize(size))
				ui.Text(c, label).FontSize(12).TextColor(pal().TextSecondary).SingleLine().Shrink(1).MinWidth(0)
			}
			ui.Spacer(c)
			if d.preview != nil && d.cancel == nil {
				widgets.Button(c, widgets.Secondary, nil, locales.CloudOther()).OnClick(func() { d.preview = nil; d.message = "" })
			}
			widgets.Button(c, widgets.Secondary, nil, locales.CommonCancel()).OnClick(func() { d.open = false })
			switch {
			case d.cancel != nil:
				return
			case d.preview != nil:
				widgets.Button(c, widgets.Primary, icons.Download, locales.CloudImport()).Disabled(len(selected) == 0).OnClick(func() { a.runCloud(cloudRestore) })
			case d.restore && len(d.labels) > 0:
				widgets.Button(c, widgets.Primary, nil, locales.CloudPreview()).Disabled(d.current().Encrypted && strings.TrimSpace(d.key) == "").OnClick(func() { a.runCloud(cloudPreview) })
			case len(d.plan) > 0:
				blocked := len(selected) == 0 || d.encrypted && (!d.saved || strings.TrimSpace(d.key) == "")
				widgets.Button(c, widgets.Primary, icons.Upload, locales.CloudUpload()).Disabled(blocked).OnClick(func() { a.runCloud(cloudUpload) })
			}
		})
	}
	if !d.open {
		if d.cancel != nil {
			d.cancel()
		}
		d.key = ""
		a.cloud = nil
	}
}

func cloudRows(c *ui.Context, body func()) {
	ui.Scroll(c).MaxHeight(200).Radius(theme.RadiusMD).Border(1, pal().BorderSubtle).Background(pal().Subtle).AlignItems(ui.Stretch).Children(body)
}

var copyRecoveryKey = func(key string) error {
	return mygo.Clipboard.Write(transfer.TextData(key))
}

func (d *cloudState) uploadFields(c *ui.Context) {
	serviceMessage(c, locales.CloudSelection(d.lib.Root, len(d.ids)), false)
	serviceMessage(c, locales.CloudFormats(), false)
	cloudRows(c, func() {
		for i, b := range d.plan {
			if i > 0 {
				widgets.Hairline(c)
			}
			row := c.Key(i)
			ui.Row(row).Padding(theme.Space8, theme.Space12).AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
				ui.Text(row, b.Metadata.Title).FontSize(13).Grow(1).MinWidth(0).SingleLine()
				ui.Row(row).MaxWidth(340).Gap(theme.Space8).Wrap().Children(func() {
					for _, f := range b.Files {
						if !f.IsBook() {
							continue
						}
						on := d.selected[i][f.Format]
						ui.Checkbox(row.Key(f.Format), &on, f.Format)
						d.selected[i][f.Format] = on
					}
				})
			})
		}
	})
	if n := len(d.ids) - len(d.plan); n > 0 {
		serviceMessage(c, locales.CloudSkipped(strconv.Itoa(n)), true)
	}
	if ui.Checkbox(c, &d.encrypted, locales.CloudEncrypt()).Changed() {
		d.message = ""
		d.saved = false
	}
	if !d.encrypted {
		serviceMessage(c, locales.CloudPlain(), true)
		return
	}
	labeled(c, locales.CloudKey(), func() {
		ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			if ui.TextInput(c, &d.key).Label(locales.CloudKey()).Password().Grow(1).MinWidth(0).Changed() {
				d.saved, d.copied = false, false
				d.message = ""
			}
			widgets.Button(c, widgets.Secondary, nil, locales.CloudGenerate()).OnClick(func() {
				d.key, d.saved, d.copied, d.message = bookbackup.NewKey(), false, false, ""
			})
			label := locales.CloudCopy()
			if d.copied {
				label = locales.CloudCopied()
			}
			widgets.Button(c, widgets.Secondary, icons.Copy, label).Disabled(d.key == "").OnClick(func() {
				d.copied = copyRecoveryKey(strings.TrimSpace(d.key)) == nil
				d.message = ""
				if !d.copied {
					d.message = locales.CloudCopyError()
				}
			})
		})
		serviceMessage(c, locales.CloudKeyHint(), false)
	})
	ui.Checkbox(c, &d.saved, locales.CloudSaved()).Disabled(strings.TrimSpace(d.key) == "")
}

func (d *cloudState) restoreRows(c *ui.Context) {
	serviceMessage(c, d.snapshot, false)
	serviceMessage(c, locales.CloudConflict(), false)
	cloudRows(c, func() {
		for i := range d.preview.Entries {
			row := &d.preview.Entries[i]
			if i > 0 {
				widgets.Hairline(c)
			}
			rc := c.Key(i)
			ui.Row(rc).Padding(theme.Space8, theme.Space12).AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
				ui.Column(rc).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
					var formats []string
					for _, f := range row.Book.Files {
						if f.IsBook() {
							formats = append(formats, f.Format)
						}
					}
					ui.Text(rc, row.Book.Metadata.Title+" · "+strings.Join(row.Book.Metadata.Authors, ", ")).FontSize(13).FontWeight(500).SingleLine()
					note := strings.Join(formats, " / ")
					if row.Target != nil {
						note += " → " + row.Target.Title
						if len(row.Missing) > 0 {
							note += " · " + locales.CloudMissing(strings.Join(row.Missing, " / "))
						}
						if len(row.Different) > 0 {
							note += " · " + locales.CloudDifferent(strings.Join(row.Different, " / "))
						}
					} else if row.Conflict {
						note += " · " + locales.CloudMultiple()
					}
					ui.Text(rc, note).FontSize(12).TextColor(pal().TextSecondary)
				})
				choices := []bookbackup.Choice{bookbackup.Skip}
				if row.Conflict {
					if len(row.Missing) > 0 {
						choices = append(choices, bookbackup.Supplement)
					}
					choices = append(choices, bookbackup.Copy)
				} else {
					choices = append(choices, bookbackup.Add)
				}
				labels := []string{locales.ExportSkip(), locales.CloudAdd(), locales.CloudSupplement(), locales.CloudSeparate()}
				var options []string
				for _, v := range choices {
					options = append(options, labels[v])
				}
				choice := labels[row.Choice]
				if ui.Select(rc, &choice, options).Width(168).Label(row.Book.Metadata.Title).Changed() {
					if idx := slices.Index(options, choice); idx >= 0 {
						row.Choice = choices[idx]
					}
				}
			})
		}
	})
}
