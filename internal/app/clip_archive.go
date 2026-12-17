package app

import (
	"errors"
	"path/filepath"
	"strconv"

	"github.com/egoist/mygo"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/calibre"
	"dalibre/internal/clippings"
)

func (a *App) canArchiveClips() bool {
	return a.lib != nil && a.clipDir != "" && a.batchKey != ""
}
func (a *App) clipArchive() clippings.Archive {
	return clippings.Archive{Dir: a.clipDir, Library: a.batchKey}
}

func (d *clipDialog) restoreLinks(links map[string]string, books []*calibre.Book) {
	if len(links) == 0 {
		return
	}
	byUUID := make(map[string]int64)
	for _, book := range books {
		if book.UUID == "" {
			continue
		}
		if _, exists := byUUID[book.UUID]; exists {
			byUUID[book.UUID] = 0
		} else {
			byUUID[book.UUID] = book.ID
		}
	}
	for i, g := range d.preview.Groups {
		if uuid, ok := links[g.Source]; ok {
			d.links[i] = byUUID[uuid]
		}
	}
}

func (a *App) openClipArchive() {
	a.openClipArchiveAt([32]byte{})
}

func (a *App) openClipArchiveAt(focus [32]byte) {
	if a.clips != nil || !a.canArchiveClips() {
		return
	}
	store := a.clipArchive()
	d := &clipDialog{open: true, busy: true, archive: true, library: a.lib}
	a.clips = d
	a.run(func() {
		p, links, err := store.Load(true)
		a.post(func() {
			if a.clips != d || a.lib != d.library {
				return
			}
			d.busy, d.failed = false, err != nil
			if err == nil {
				d.load(p, a.books)
				d.restoreLinks(links, a.books)
				if focus != [32]byte{} {
					for i, g := range p.Groups {
						for j, c := range g.Clips {
							if c.Fingerprint == focus {
								d.index, d.at, d.selected = i, j, d.groups[i]
								return
							}
						}
					}
				}
			}
		})
	})
}

func (a *App) storeClips(d *clipDialog) {
	if d.busy || a.clips != d || a.lib != d.library || !a.canArchiveClips() {
		return
	}
	store, p, updatingLinks := a.clipArchive(), d.preview, d.archive
	links := make(map[string]clippings.Link)
	for i, g := range p.Groups {
		link := clippings.Link{Edited: d.edited[g.Source]}
		if updatingLinks && !link.Edited {
			continue
		}
		if id := d.links[i]; id != 0 {
			b := a.byID[id]
			if b == nil || b.UUID == "" {
				continue
			}
			link.UUID = b.UUID
		}
		links[g.Source] = link
	}
	d.busy = true
	a.run(func() {
		var added int
		var err error
		if updatingLinks {
			err = store.SaveLinks(links)
		} else {
			added, err = store.Merge(p, links)
		}
		a.post(func() {
			if a.clips != d || a.lib != d.library {
				return
			}
			d.busy, d.warning = false, err != nil
			if err != nil {
				d.message = locales.ClipsArchiveError()
				return
			}
			clear(d.edited)
			d.message = locales.ClipsStored(strconv.Itoa(added))
			d.stored = true
			if updatingLinks {
				d.message = locales.ClipsLinksSaved()
			}
		})
	})
}

func (a *App) saveClipText(d *clipDialog) {
	if d.busy || !d.editing || !d.archive || a.clips != d || d.library != a.lib || !a.canArchiveClips() {
		return
	}
	store, before, text := a.clipArchive(), *d.current(), d.draft
	d.busy = true
	a.run(func() {
		err := store.Edit(before, text)
		a.post(func() {
			if a.clips != d || a.lib != d.library {
				return
			}
			d.busy, d.warning = false, err != nil
			switch {
			case errors.Is(err, clippings.ErrConflict):
				d.message = locales.ClipsConflict()
			case errors.Is(err, clippings.ErrInvalid):
				d.message = locales.ClipsDraftInvalid()
			case err != nil:
				d.message = locales.ClipsArchiveError()
			default:
				local := text
				if local == before.Text {
					local = ""
				}
				d.current().Local = local
				d.editing, d.draft = false, ""
				d.message = locales.ClipsEditedSaved()
			}
		})
	})
}

func (a *App) exportClips(d *clipDialog) {
	if d.busy || a.clips != d || a.lib != d.library {
		return
	}
	g := d.preview.Groups[d.index]
	markdown := d.format == locales.ClipsMarkdown()
	ext, filename := "txt", "My Clippings.txt"
	if markdown {
		ext, filename = "md", "Kindle.md"
	}
	options := mygo.SaveDialogOptions{Parent: a.win, Title: locales.ClipsExport(), DefaultPath: filename, Filters: []mygo.FileFilter{{Name: d.format, Extensions: []string{ext}}}}
	d.busy = true
	a.run(func() {
		name, err := mygo.Dialog.Save(options)
		if err == nil && name != "" {
			if filepath.Ext(name) == "" {
				name += "." + ext
			}
			err = clippings.Export(name, g, markdown)
		}
		a.post(func() {
			if a.clips != d || a.lib != d.library {
				return
			}
			d.busy, d.warning = false, err != nil
			d.message = ""
			if err != nil {
				d.message = locales.ClipsExportError()
			} else if name != "" {
				d.message = locales.ClipsExported()
			}
		})
	})
}
