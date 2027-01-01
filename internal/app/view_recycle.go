package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/calibre"
)

type recycleState struct {
	open, loading, writing, purge bool
	search                        string
	entries                       []calibre.TrashItem
	issue                         string
}

type duplicateDialog struct {
	page           int
	sources        map[string]int64
	combine        bool
	open, confirm  bool
	version, group int
	review         calibre.DuplicateReview
	selected       []bool
}

func (s *duplicateDialog) selection() calibre.DuplicateReview {
	r := s.review
	r.BookIDs = nil
	for i, id := range s.review.BookIDs {
		if id == r.Keep || s.selected[i] {
			r.BookIDs = append(r.BookIDs, id)
		}
	}
	return r
}

func binMessage(err error) string {
	switch {
	case errors.Is(err, calibre.ErrTrashConflict):
		return locales.BinConflict()
	case errors.Is(err, calibre.ErrTrashMissingBook):
		return locales.BinMissing()
	case errors.Is(err, calibre.ErrTrashInvalid):
		return locales.BinInvalid()
	case errors.Is(err, calibre.ErrTrashCustom):
		return locales.BinCustom()
	case errors.Is(err, calibre.ErrBookChanged):
		return locales.LibraryDuplicateStale()
	}
	return presentError(err)
}
func (a *App) binError(err error) { a.toastErrorSummary(binMessage(err), err) }

func (a *App) openRecycleBin() {
	if a.lib == nil || a.loading || a.bin.writing || a.bin.loading {
		return
	}
	a.bin = recycleState{open: true}
	a.loadBin()
}
func (a *App) loadBin() {
	lib := a.lib
	a.bin.loading = true
	a.run(func() {
		entries, err := lib.TrashItems()
		a.post(func() {
			if a.lib != lib {
				return
			}
			a.bin.entries, a.bin.loading = entries, false
			if err != nil {
				a.bin.issue = locales.BinInvalid()
				a.binError(err)
			}
		})
	})
}

func (a *App) changeBin(keys []string, purge bool) {
	if a.lib == nil || a.loading || a.bin.writing || len(keys) == 0 {
		return
	}
	lib := a.lib
	a.bin.writing = true
	a.bin.issue = ""
	a.run(func() {
		var err error
		if purge {
			err = lib.PurgeTrash(keys)
		} else {
			err = lib.RestoreTrash(keys)
		}
		a.post(func() {
			if a.lib != lib {
				return
			}
			a.bin.writing = false
			if err != nil {
				a.bin.issue = binMessage(err)
				a.binError(err)
			}
			if !purge {
				for _, it := range a.bin.entries {
					a.covers.forget(it.ID)
				}
				a.reload(func() {
					if err == nil {
						a.toast("%s", locales.BinRestored())
					}
				})
			}
			a.loadBin()
		})
	})
}

// Calibreno • 阅读与同步, frame 22:626.
func (a *App) recycleDialog(c *ui.Context) {
	s := &a.bin
	if !s.open || a.lib == nil {
		return
	}
	var total int64
	var keys []string
	batches := map[string][]string{}
	for _, v := range s.entries {
		total += v.Bytes
		keys = append(keys, v.Key)
		batches[v.Batch] = append(batches[v.Batch], v.Key)
	}
	summary := fmt.Sprintf("%d  ·  %s", len(keys), humanSize(total))
	if s.purge {
		if ui.AlertDialog(c, &s.purge, locales.BinClear(), summary+"\n"+locales.BinConfirm(), locales.CommonCancel(), locales.BinPurge()) == 1 {
			a.changeBin(keys, true)
		}
		return
	}
	busy := s.loading || s.writing
	widgets.TallDialogFrame(c, &s.open, 920, 416, func() {
		ui.Text(c, locales.BinTitle()).FontSize(16).FontWeight(600)
		ui.Text(c, summary).FontSize(12).TextColor(pal().TextSecondary)
		ui.Spacer(c)
		ui.SearchField(c, &s.search).Placeholder(locales.BinFilter()).Label(locales.BinFilter()).Width(236).Shrink(1)
	}, func() {
		if s.issue != "" {
			ui.Text(c, s.issue).TextColor(pal().Danger.FG).Padding(theme.Space12, theme.Space24)
		}
		if busy {
			ui.Text(c, locales.BinBusy()).Padding(theme.Space24)
			return
		}
		ui.Scroll(c).Grow(1).MinHeight(0).Padding(0, theme.Space24).AlignItems(ui.Stretch).Children(func() {
			q := strings.ToLower(strings.TrimSpace(s.search))
			shown := 0
			for _, item := range s.entries {
				format, action := item.Format, locales.BinFormat()
				if format == "" {
					format, action = locales.BinWhole(), locales.BinBook()
				}
				if !strings.Contains(strings.ToLower(item.Title+" "+format+" "+item.Batch), q) {
					continue
				}
				shown++
				source := locales.BinManual()
				if item.Duplicate {
					source = locales.LibraryDuplicateScan()
				}
				subtitle := strings.Join([]string{source, item.Removed.Local().Format("2006-01-02 15:04"), humanSize(item.Bytes), "#" + item.Batch[:min(8, len(item.Batch))]}, "   /   ")
				ui.Row(c.Key(item.Key)).AlignItems(ui.Center).Gap(theme.Space12).Padding(theme.Space16, 0).BorderWidth(0, 0, 1, 0).BorderColor(pal().BorderSubtle).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
						ui.Text(c, item.Title+"   ·   "+format).FontSize(14).FontWeight(500).SingleLine()
						ui.Text(c, subtitle).FontSize(12).TextColor(pal().TextSecondary).SingleLine()
					})
					if len(batches[item.Batch]) > 1 && widgets.Button(c, widgets.Ghost, nil, locales.BinUndo()).Clicked() {
						a.changeBin(batches[item.Batch], false)
					}
					if widgets.Button(c, widgets.Secondary, nil, action).Clicked() {
						a.changeBin([]string{item.Key}, false)
					}
				})
			}
			if shown == 0 {
				msg := locales.BinEmpty()
				if len(keys) > 0 {
					msg = locales.BinNoMatches()
				}
				ui.Text(c, msg).TextColor(pal().TextSecondary).Padding(theme.Space24)
			}
		})
	}, func() {
		if s.issue != "" && widgets.Button(c, widgets.Secondary, icons.Folder, locales.BinOpenFolder()).Clicked() {
			go mygo.Shell.OpenPath(filepath.Join(a.lib.Root, calibre.TrashDir))
		}
		ui.Spacer(c)
		if widgets.Button(c, widgets.Secondary, nil, locales.BinClear()).Disabled(len(keys) == 0 || busy || s.search != "").Clicked() {
			s.purge = true
		}
		if widgets.Button(c, widgets.Primary, nil, locales.CommonDone()).Clicked() {
			s.open = false
		}
	})
}

func (a *App) reviewGroup(r *actionResults, group int) {
	if r == nil || r.duplicates == nil || r.duplicates.version != a.version || group < 1 || group > len(r.duplicates.report.Groups) {
		return
	}
	g := r.duplicates.report.Groups[group-1]
	review := calibre.DuplicateReview{LibraryDuplicateGroup: g, Books: map[int64]*calibre.Book{}}
	for _, id := range g.BookIDs {
		b := a.byID[id]
		if b == nil {
			return
		}
		review.Books[id] = b
		if a.curID == id {
			review.Keep = id
		}
	}
	if review.Keep == 0 {
		review.Keep = g.BookIDs[0]
	}
	selected := make([]bool, len(g.BookIDs))
	for i := range selected {
		selected[i] = true
	}
	a.reviewCopies = duplicateDialog{open: true, version: a.version, group: group, review: review, selected: selected}
}

func (a *App) applyDuplicateReview() {
	s := a.reviewCopies
	if !s.open || !s.confirm || a.bin.writing || a.loading || a.lib == nil || a.busy != "" {
		return
	}
	a.reviewCopies = duplicateDialog{}
	if s.version != a.version {
		a.toast("%s", locales.LibraryDuplicateStale())
		return
	}
	lib := a.lib
	review := s.selection()
	a.bin.writing = true
	busy := locales.BinCombineBusy()
	if s.combine {
		a.busy = busy
	}
	a.run(func() {
		var err error
		if s.combine {
			err = lib.MergeDuplicateFormatsFrom(review, s.sources)
		} else {
			err = lib.TrashDuplicates(review)
		}
		a.post(func() {
			if s.combine && a.busy == busy {
				a.busy = ""
			}
			if lib != a.lib {
				return
			}
			a.bin.writing = false
			if err != nil {
				a.binError(err)
				return
			}
			a.reload(func() {
				if s.combine {
					a.toast("%s", locales.BinCombineDone())
				} else {
					a.toasts = append(a.toasts, toastMsg{text: locales.BinReviewDone(), action: locales.BinTitle(), onAction: a.openRecycleBin})
				}
				if a.act.results != nil && a.act.results.duplicates != nil {
					a.runLibraryDuplicateScan()
				}
			})
		})
	})
}

// Keep one format, not one book. A multi-format title can be in several groups.
func (a *App) duplicateReviewDialog(c *ui.Context) {
	s := &a.reviewCopies
	if !s.open {
		return
	}
	r := &s.review
	keep := r.Books[r.Keep]
	selection := s.selection()
	sources := selection.FormatSources()
	copies, conflicts := calibre.ResolveDuplicateFormats(sources, s.sources)
	if s.confirm && s.combine {
		labels := []string{locales.BinCombineBody()}
		for _, f := range copies {
			labels = append(labels, fmt.Sprintf("%s ← #%d · %s", f.Format, f.Source, r.Books[f.Source].Title))
		}
		if ui.AlertDialog(c, &s.confirm, locales.BinKeepLabel()+" · "+keep.Title, strings.Join(labels, "\n"), locales.CommonCancel(), locales.BinCombine()) == 1 {
			s.confirm = true
			a.applyDuplicateReview()
		}
		if !s.confirm {
			s.combine = false
		}
		return
	}
	if s.confirm {
		r := &selection
		names := []string{locales.BinKeepLabel() + " · " + keep.Title + " (" + r.Format + ")", locales.BinMove() + " · " + groupDigits(len(r.BookIDs)-1)}
		for _, id := range r.BookIDs {
			if id != r.Keep {
				title := r.Books[id].Title
				if len(r.Books[id].Formats) == 1 {
					title += " · " + locales.BinLast()
				}
				names = append(names, title)
				if len(names) == 7 && len(r.BookIDs) > 6 {
					names = append(names, "…")
					break
				}
			}
		}
		if ui.AlertDialog(c, &s.confirm, locales.BinCheck(), strings.Join(names, "\n"), locales.CommonCancel(), locales.BinMove()) == 1 {
			s.confirm = true
			a.applyDuplicateReview()
		}
		return
	}
	widgets.DialogFrame(c, &s.open, 760, func() {
		ui.Text(c, locales.LibraryDuplicateGroup(r.Format, groupDigits(s.group))).FontSize(16).FontWeight(600).Grow(1)
	}, func() {
		ui.Column(c).Padding(theme.Space24).Gap(theme.Space12).AlignItems(ui.Stretch).Children(func() {
			ui.Text(c, locales.BinReviewHelp()).TextColor(pal().TextSecondary)
			if len(conflicts) > 0 {
				ui.Text(c, locales.BinCombineConflict()+" · "+strings.Join(conflicts, ", ")).FontSize(12).TextColor(pal().Warning.FG)
			}

			var ambiguous []string
			for f, ids := range sources {
				if len(ids) > 1 {
					ambiguous = append(ambiguous, f)
				}
			}
			slices.Sort(ambiguous)
			for _, f := range ambiguous {
				labels := make([]string, 1, len(sources[f])+1)
				labels[0] = locales.BinChooseSource()
				current := labels[0]
				for _, id := range sources[f] {
					label := fmt.Sprintf("#%d · %s", id, r.Books[id].Title)
					labels = append(labels, label)
					if s.sources[f] == id {
						current = label
					}
				}
				ui.Row(c.Key(f)).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, f).Width(74).FontSize(13).FontWeight(500)
					if ui.Select(c, &current, labels).Grow(1).MinWidth(0).Label(locales.BinChooseSource() + " · " + f).Changed() {
						i := slices.Index(labels, current)
						if i <= 0 {
							delete(s.sources, f)
						} else {
							if s.sources == nil {
								s.sources = map[string]int64{}
							}
							s.sources[f] = sources[f][i-1]
						}
					}
				})
			}
			lo, hi := batchPageRange(c, &s.page, len(r.BookIDs), false)
			for i := lo; i < hi; i++ {
				id := r.BookIDs[i]
				b := r.Books[id]
				ui.Row(c.Key(id)).Gap(theme.Space12).Padding(theme.Space12).AlignItems(ui.Center).Border(1, pal().BorderSubtle).Radius(theme.RadiusMD).Children(func() {
					if id == r.Keep {
						ui.Box(c).Width(18)
					} else {
						if ui.Checkbox(c, &s.selected[i], "").Label(b.Title).Changed() {
							s.sources = nil
						}
					}
					a.coverView(c, b, 28, 40, true)
					ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
						ui.Text(c, b.Title).FontWeight(500).SingleLine()
						ui.Text(c, b.Path).FontSize(12).TextColor(pal().TextSecondary).SingleLine().Tooltip(b.Path)
						if len(b.Formats) == 1 && r.Keep != id && s.selected[i] {
							ui.Text(c, locales.BinLast()).FontSize(12).TextColor(pal().Warning.FG)
						}
					})
					if len(b.Formats) > 1 {
						ui.Text(c, strings.Join(b.Formats, " · ")).FontSize(12).MaxWidth(166).SingleLine().Tooltip(strings.Join(b.Formats, " · "))
					} else {
						widgets.FormatBadge(c, r.Format, false)
					}
					if id == r.Keep {
						ui.Text(c, locales.BinKept()).TextColor(pal().Success.FG).FontWeight(600)
					} else if widgets.Button(c, widgets.Secondary, nil, locales.BinKeep()).Clicked() {
						r.Keep = id
						s.sources = nil
					}
				})
			}
		})
	}, func() {
		ui.Spacer(c)
		if widgets.Button(c, widgets.Secondary, nil, locales.CommonCancel()).Clicked() {
			s.open = false
		}
		if len(copies)+len(conflicts) > 0 {
			labels := make([]string, len(copies))
			for i, f := range copies {
				labels[i] = f.Format
			}
			if widgets.Button(c, widgets.Secondary, icons.Copy, locales.BinCombine()).Tooltip(strings.Join(labels, " · ")).Disabled(a.busy != "" || len(copies) == 0 || len(conflicts) > 0).Clicked() {
				s.combine, s.confirm = true, true
			}
		}
		if widgets.Button(c, widgets.Primary, nil, locales.BinCheck()).Disabled(a.busy != "" || len(selection.BookIDs) < 2).Clicked() {
			s.combine, s.confirm = false, true
		}
	})
}
