package app

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/calibre"
	"dalibre/internal/clippings"
	"dalibre/internal/device"
)

// A preview remains transient until the user chooses to archive it.
type clipDialog struct {
	open, busy, failed       bool
	archive, warning         bool
	stored, editing, discard bool
	draft                    string
	editorID                 int
	message, format          string
	edited                   map[string]bool
	library                  *calibre.Library
	preview                  clippings.Preview
	groups                   []string
	links                    []int64
	selected, search         string
	index, at                int
}

func deviceClips(st device.Storage) (fs.File, error) {
	files, err := fs.ReadDir(st, "documents")
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if !strings.EqualFold(f.Name(), "My Clippings.txt") || !f.Type().IsRegular() {
			continue
		}
		info, err := f.Info()
		if err != nil || info.Size() <= 0 || info.Size() > clippings.MaxBytes {
			return nil, clippings.ErrInvalid
		}
		return st.Open(path.Join("documents", f.Name()))
	}
	return nil, fs.ErrNotExist
}

func readClips(file fs.File) (clippings.Preview, error) {
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > clippings.MaxBytes {
		return clippings.Preview{}, clippings.ErrInvalid
	}
	r := io.LimitedReader{R: file, N: info.Size() + 1}
	p, err := clippings.Read(&r)
	if err != nil || r.N != 1 {
		return clippings.Preview{}, clippings.ErrInvalid
	}
	return p, nil
}

func (a *App) openClips(reader device.Device) {
	if a.clips != nil {
		return
	}
	d := &clipDialog{open: true, busy: true, library: a.lib}
	a.clips = d
	store, available := a.clipArchive(), a.canArchiveClips()
	options := mygo.OpenDialogOptions{Parent: a.win, Title: locales.ClipsTitle(), Filters: []mygo.FileFilter{{Name: "My Clippings.txt", Extensions: []string{"txt"}}}}
	a.run(func() {
		var file fs.File
		var err error
		if reader != nil {
			file, err = deviceClips(reader.Storage())
		} else {
			var paths []string
			paths, err = mygo.Dialog.Open(options)
			if err == nil && len(paths) == 0 {
				a.post(func() {
					if a.clips == d {
						a.clips = nil
					}
				})
				return
			}
			if err == nil {
				file, err = os.Open(paths[0])
			}
		}
		var p clippings.Preview
		if err == nil {
			p, err = readClips(file)
		}
		var links map[string]string
		var archiveErr error
		if err == nil && available {
			_, links, archiveErr = store.Load(false)
		}
		a.post(func() {
			if a.clips != d || a.lib != d.library {
				return
			}
			d.busy, d.failed = false, err != nil
			if err == nil {
				d.load(p, a.books)
				d.restoreLinks(links, a.books)
				if archiveErr != nil {
					d.message, d.warning = locales.ClipsArchiveError(), true
				}
			}
		})
	})
}

func (d *clipDialog) load(p clippings.Preview, books []*calibre.Book) {
	d.preview = p
	d.format = locales.ClipsTxt()
	if d.archive {
		d.format = locales.ClipsMarkdown()
	}
	d.edited = make(map[string]bool)
	matches := map[string]int64{}
	for _, b := range books {
		if len(b.Authors) == 0 {
			continue
		}
		k := matchKey(b.Title, b.Authors)
		if _, seen := matches[k]; seen {
			matches[k] = 0
		} else {
			matches[k] = b.ID
		}
	}
	for i, g := range p.Groups {
		name := g.Source
		if name == "" {
			name = locales.ClipsUnknown()
		}
		d.groups = append(d.groups, fmt.Sprintf("%d · %s (%d)", i+1, name, len(g.Clips)))
		var id int64
		if g.Author != "" {
			id = matches[matchKey(g.Title, []string{g.Author})]
		}
		d.links = append(d.links, id)
	}
	if len(d.groups) > 0 {
		d.selected = d.groups[0]
	}
}

func (a *App) clipsDialog(c *ui.Context) {
	d := a.clips
	if d == nil {
		return
	}
	if d.library != a.lib {
		a.clips = nil
		return
	}
	widgets.DialogFrame(c, &d.open, 660, func() {
		title := locales.ClipsTitle()
		if d.editing {
			title = locales.ClipsEdit()
		} else if d.archive {
			title += " · " + locales.ClipsArchive()
		}
		ui.Text(c, title).FontSize(16).FontWeight(600).Grow(1)
	}, func() {
		ui.Column(c).Padding(theme.Space24).Gap(theme.Space12).AlignItems(ui.Stretch).Children(func() {
			if d.busy {
				ui.Spinner(c).Size(18, 18).Label(locales.CommonLoading())
				return
			}
			if d.editing {
				d.editBody(c)
				return
			}
			if d.failed {
				msg := locales.ClipsInvalid()
				if d.archive {
					msg = locales.ClipsArchiveError()
				}
				serviceMessage(c, msg, true)
				return
			}
			p := d.preview
			if p.Count == 0 {
				serviceMessage(c, locales.ClipsEmpty(), false)
				return
			}
			help := locales.ClipsHelp()
			if d.archive {
				help = locales.ClipsArchiveHelp()
			}
			if d.message != "" {
				help = d.message
			}
			serviceMessage(c, help, d.warning)
			ui.Text(c, locales.ClipsSummary(strconv.Itoa(p.Count), strconv.Itoa(p.Duplicates), strconv.Itoa(p.Unknown))).FontSize(13).FontWeight(500)
			labeled(c, locales.ClipsBook(), func() {
				if ui.Select(c, &d.selected, d.groups).Label(locales.ClipsBook()).Changed() {
					if idx := slices.Index(d.groups, d.selected); idx >= 0 {
						d.index, d.at, d.search = idx, 0, ""
					}
				}
			})
			if a.lib != nil {
				a.clipLink(c, d)
			}
			widgets.Hairline(c)
			group := p.Groups[d.index]
			note := group.Clips[d.at]
			kind := []string{locales.ClipsUnknown(), locales.ClipsHighlight(), locales.ClipsNote(), locales.ClipsBookmark()}[note.Kind]
			ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, kind).FontSize(13).FontWeight(600).TextColor(pal().TextAccent)
				if note.Local != "" {
					ui.Text(c, locales.ClipsEdited()).FontSize(12).TextColor(pal().TextSecondary)
				}
				ui.Text(c, fmt.Sprintf("%d / %d", d.at+1, len(group.Clips))).FontSize(12).TextColor(pal().TextTertiary)
				ui.Spacer(c)
				if d.archive {
					widgets.ButtonSized(c, widgets.Secondary, nil, locales.ClipsEdit(), theme.ControlS).OnClick(func() {
						d.editing, d.draft = true, note.CurrentText()
						d.message, d.warning = "", false
						d.editorID++
					})
				}
				widgets.ButtonSized(c, widgets.Secondary, nil, locales.ClipsPrev(), theme.ControlS).Disabled(d.at == 0).OnClick(func() { d.at-- })
				widgets.ButtonSized(c, widgets.Secondary, nil, locales.ClipsNext(), theme.ControlS).Disabled(d.at+1 >= len(group.Clips)).OnClick(func() { d.at++ })
			})
			if note.Kind != clippings.Unknown {
				serviceMessage(c, strings.TrimSpace(note.Position+"  "+note.Time), false)
			}
			if note.CurrentText() != "" {
				ui.Scroll(c.Key(fmt.Sprintf("%d/%d", d.index, d.at))).MaxHeight(152).Padding(theme.Space12).Background(pal().Subtle).Radius(theme.RadiusMD).AlignItems(ui.Stretch).Children(func() {
					ui.Text(c, note.CurrentText()).FontSize(14).LineHeight(1.5).Selectable()
				})
			}
			ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				ui.Select(c, &d.format, []string{locales.ClipsTxt(), locales.ClipsMarkdown()}).Label(locales.ClipsFormat()).Width(220)
				widgets.ButtonSized(c, widgets.Secondary, nil, locales.ClipsExport(), theme.ControlS).OnClick(func() { a.exportClips(d) })
				if !d.archive && d.stored && len(d.edited) == 0 {
					widgets.ButtonSized(c, widgets.Secondary, nil, locales.ClipsOpenSaved(), theme.ControlS).OnClick(func() {
						a.clips = nil
						a.openClipArchiveAt(note.Fingerprint)
					})
				}
			})
		})
	}, func() {
		if d.editing {
			if d.busy {
				return
			}
			widgets.Button(c, widgets.Secondary, nil, locales.ClipsRestore()).Disabled(d.draft == d.current().Text).OnClick(func() {
				d.draft = d.current().Text
				d.editorID++
				d.message, d.warning = "", false
			})
			ui.Spacer(c)
			widgets.Button(c, widgets.Secondary, nil, locales.CommonCancel()).OnClick(d.cancelEditing)
			widgets.Button(c, widgets.Primary, nil, locales.CommonSave()).Disabled(d.draft == d.current().CurrentText()).OnClick(func() { a.saveClipText(d) })
			return
		}
		if !d.busy && len(d.links) > 0 && a.byID[d.links[d.index]] != nil {
			widgets.Button(c, widgets.Secondary, icons.Library, locales.DeviceShowInLibrary()).OnClick(func() {
				a.settingsOpen, d.open = false, false
				a.showInLibrary(d.links[d.index])
			})
		}
		ui.Spacer(c)
		if !d.busy && len(d.links) > 0 && a.canArchiveClips() {
			label := locales.ClipsStore()
			if d.archive {
				label = locales.ClipsSaveLinks()
			}
			widgets.Button(c, widgets.Secondary, nil, label).Disabled(d.archive && len(d.edited) == 0).OnClick(func() { a.storeClips(d) })
		}
		widgets.Button(c, widgets.Primary, nil, locales.CommonDone()).OnClick(func() { d.open = false })
	})
	if !d.open && d.editing {
		d.open = true
		if !d.busy {
			d.cancelEditing()
		}
	}
	if d.discard && ui.AlertDialog(c, &d.discard, locales.ClipsDiscardTitle(), "", locales.ClipsContinue(), locales.ClipsDiscard()) == 1 {
		d.editing, d.draft, d.message, d.warning = false, "", "", false
	}
	if !d.open && a.clips == d {
		a.clips = nil
	}
}

func (d *clipDialog) current() *clippings.Clip {
	return &d.preview.Groups[d.index].Clips[d.at]
}

func (d *clipDialog) cancelEditing() {
	if d.draft != d.current().CurrentText() {
		d.discard = true
		return
	}
	d.editing, d.draft, d.message, d.warning = false, "", "", false
}

func (d *clipDialog) editBody(c *ui.Context) {
	note := d.current()
	ui.Text(c, d.groups[d.index]).FontSize(14).FontWeight(600).SingleLine()
	serviceMessage(c, strings.TrimSpace(note.Position+"  "+note.Time), false)
	if note.Text != "" {
		labeled(c, locales.ClipsOriginal(), func() {
			ui.Scroll(c.Key("original")).MaxHeight(110).Padding(theme.Space12).Background(pal().Subtle).Radius(theme.RadiusMD).AlignItems(ui.Stretch).Children(func() {
				ui.Text(c, note.Text).FontSize(14).LineHeight(1.5).Selectable()
			})
		})
	}
	labeled(c, locales.ClipsDraft(), func() {
		ui.TextArea(c.Key(d.editorID), &d.draft).Lines(5, 9).Label(locales.ClipsDraft())
	})
	if d.message != "" {
		serviceMessage(c, d.message, d.warning)
	} else {
		serviceMessage(c, locales.ClipsArchiveHelp(), false)
	}
}

func (a *App) clipLink(c *ui.Context, d *clipDialog) {
	labeled(c, locales.ClipsLink(), func() {
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.TextInput(c, &d.search).Label(locales.ClipsSearch()).Placeholder(locales.ClipsSearch()).Width(220)
			opts := []string{locales.ClipsUnlinked()}
			ids := []int64{0}
			selected := opts[0]
			add := func(b *calibre.Book) string {
				label := fmt.Sprintf("%s · %s (#%d)", b.Title, strings.Join(b.Authors, " / "), b.ID)
				opts = append(opts, label)
				ids = append(ids, b.ID)
				return label
			}
			current := a.byID[d.links[d.index]]
			if current != nil {
				selected = add(current)
			}
			query := strings.ToLower(strings.TrimSpace(d.search))
			for _, b := range a.books {
				if b == current {
					continue
				}
				if query != "" && !strings.Contains(strings.ToLower(b.Title+" "+strings.Join(b.Authors, " ")), query) {
					continue
				}
				add(b)
				if len(opts) >= 60 {
					break
				}
			}
			if ui.Select(c, &selected, opts).Label(locales.ClipsLink()).Grow(1).MinWidth(0).Changed() {
				if idx := slices.Index(opts, selected); idx >= 0 {
					d.links[d.index] = ids[idx]
					d.edited[d.preview.Groups[d.index].Source] = true
					d.message, d.warning = "", false
				}
			}
		})
	})
}
