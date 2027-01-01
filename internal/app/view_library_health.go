package app

import (
	"fmt"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/calibre"
)

type healthFilter uint8

const (
	healthAll healthFilter = iota
	healthFiles
	healthMetadata
	healthExact
	healthPossible
)

func (a *App) libraryHealthDialog(c *ui.Context) {
	if !a.healthOpen || a.lib == nil {
		return
	}
	h := &a.health
	if h.repair != nil && h.repair.confirm {
		a.confirmHealthRepair(c, h.repair)
		return
	}
	widgets.TallDialogFrame(c, &a.healthOpen, 700, 570, func() {
		ui.Icon(c, icons.CheckCircle).FontSize(18).TextColor(pal().Icon)
		ui.Text(c, locales.LibraryHealthTitle()).Grow(1).FontSize(16).FontWeight(600)
	}, func() {
		switch {
		case h.repairing:
			a.libraryHealthMessage(c, a.busy, false)
		case h.scan != nil:
			a.libraryHealthProgress(c)
		case h.err != nil:
			a.libraryHealthMessage(c, presentError(h.err), true)
		case h.cancelled:
			a.libraryHealthMessage(c, locales.LibraryHealthCancelled(), false)
		case h.report == nil:
			a.libraryHealthMessage(c, locales.LibraryHealthIntro(), false)
		default:
			a.libraryHealthReport(c, h.report, h.version != a.version)
		}
	}, func() {
		if h.repairing {
			return
		}
		if ids := a.healthRepairIDs(); len(ids) > 0 && (a.healthFilter == healthAll || a.healthFilter == healthMetadata) {
			widgets.Button(c, widgets.Secondary, icons.Pencil, locales.LibraryRepair()).Disabled(!a.canOrganize()).OnClick(func() { a.organizeBooks(ids) })
		}
		if h.report != nil && len(h.report.Duplicates) > 0 {
			widgets.Button(c, widgets.Secondary, icons.Copy, locales.HealthReviewCopies()).Disabled(!a.canReviewHealthCopies()).OnClick(a.reviewHealthCopies)
		}
		ui.Box(c).Grow(1)
		if h.scan != nil {
			if widgets.Button(c, widgets.Secondary, nil, locales.CommonCancel()).Clicked() {
				a.cancelLibraryHealthScan()
			}
			return
		}
		if widgets.Button(c, widgets.Ghost, nil, locales.CommonDone()).Clicked() {
			a.healthOpen = false
		}
		label := locales.LibraryHealthStart()
		if h.report != nil || h.err != nil || h.cancelled {
			label = locales.LibraryHealthRescan()
		}
		if widgets.Button(c, widgets.Primary, icons.Refresh, label).Disabled(a.loading || a.duplicateScan != nil).Clicked() {
			a.runLibraryHealthScan()
		}
	})
}

func (a *App) libraryHealthMessage(c *ui.Context, message string, failed bool) {
	ui.Column(c).Grow(1).MinHeight(0).Center().Gap(theme.Space12).Padding(theme.Space24).Children(func() {
		icon, tone := icons.CheckCircle, pal().IconMuted
		if failed {
			icon, tone = icons.Alert, pal().Danger.FG
		}
		ui.Icon(c, icon).FontSize(24).TextColor(tone)
		ui.Text(c, message).TextColor(pal().TextSecondary).TextAlign(ui.Center).MaxWidth(440)
	})
}

func (a *App) libraryHealthProgress(c *ui.Context) {
	ui.Column(c).Grow(1).MinHeight(0).Center().Gap(theme.Space12).Padding(theme.Space24).Children(func() {
		label := locales.LibraryHealthScanning()
		ui.Spinner(c).Size(24, 24).Label(label)
		ui.Text(c, label).FontWeight(500)
		if a.health.total > 0 {
			ui.Progress(c, min(1, float64(a.health.done)/float64(a.health.total))).Width(220).Height(5)
			ui.Text(c, locales.TaskHistoryProgress(groupDigits(a.health.done), groupDigits(a.health.total))).
				FontSize(12).TextColor(pal().TextSecondary)
		}
	})
}

func (a *App) libraryHealthReport(c *ui.Context, report *calibre.LibraryHealthReport, stale bool) {
	ui.Column(c).Padding(theme.Space12, theme.Space24).Gap(theme.Space6).AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, locales.LibraryHealthSummary(groupDigits(report.BooksScanned), groupDigits(report.FilesScanned))).
				Grow(1).Shrink(1).FontSize(13).TextColor(pal().TextSecondary).SingleLine()
			widgets.MenuButton(c, widgets.Secondary, nil, healthFilterLabel(a.healthFilter)).PopoverMenuButton(func(m *ui.Menu) {
				for _, filter := range [...]healthFilter{healthAll, healthFiles, healthMetadata, healthExact, healthPossible} {
					if m.Item(healthFilterLabel(filter)).Radio(a.healthFilter == filter).Chosen() {
						a.healthFilter = filter
					}
				}
			})
		})
		if stale {
			ui.Text(c, locales.LibraryHealthStale()).FontSize(12).TextColor(pal().Warning.FG).MaxLines(2)
		}
	})
	if len(report.Issues)+len(report.Duplicates)+len(report.PossibleDuplicates) == 0 {
		a.libraryHealthMessage(c, locales.LibraryHealthNoIssues(), false)
		return
	}

	rows := a.healthRowsFor(report)
	if len(rows) == 0 {
		a.libraryHealthMessage(c, locales.LibraryHealthNoMatches(), false)
		return
	}
	ui.List(c.Key(a.healthFilter), nil, len(rows), func(i int) {
		item := rows[i]
		if item.header {
			widgets.Overline(c, item.label).Padding(theme.Space12, theme.Space8, theme.Space4, theme.Space8)
			return
		}
		a.libraryHealthBookRow(c, item, stale)
	}).Grow(1).MinHeight(0).Padding(0, theme.Space24, theme.Space12, theme.Space24).
		Gap(theme.Space4).AlignItems(ui.Stretch)
}

func (a *App) libraryHealthBookRow(c *ui.Context, item healthRow, stale bool) {
	id, label, extra := item.id, item.label, item.extra
	name := fmt.Sprintf("#%d", id)
	book := a.byID[id]
	if book != nil {
		name = book.Title
	}
	ui.Row(c).Padding(theme.Space6, theme.Space8).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Text(c, name).FontSize(13).FontWeight(500).SingleLine().Tooltip(name)
			if label != "" {
				ui.Text(c, label).FontSize(12).TextColor(pal().TextSecondary).SingleLine()
			}
			if extra != "" {
				ui.Text(c, extra).FontSize(11).TextColor(pal().TextTertiary).SingleLine().Tooltip(extra)
			}
		})
		if item.issue != nil {
			issue := *item.issue
			if title := healthRepairTitle(issue); title != "" {
				widgets.ButtonSized(c, widgets.Secondary, nil, title, theme.ControlS).Disabled(stale || book == nil || !a.canOrganize()).OnClick(func() { a.chooseHealthRepair(issue) })
			}
		}
		if widgets.IconButton(c, icons.Library, locales.LibraryHealthLocate(), false).Disabled(book == nil || stale).Clicked() {
			a.healthOpen = false
			a.showInLibrary(id)
		}
	})
}

func healthFilterLabel(filter healthFilter) string {
	switch filter {
	case healthFiles:
		return locales.LibraryHealthFiles()
	case healthMetadata:
		return locales.LibraryHealthMetadata()
	case healthExact:
		return locales.LibraryHealthDuplicate()
	case healthPossible:
		return locales.LibraryHealthPossible()
	default:
		return locales.LibraryHealthAll()
	}
}

func healthMetadataIssue(kind calibre.LibraryHealthKind) bool {
	return kind == calibre.LibraryHealthMissingCover || kind == calibre.LibraryHealthMissingAuthor || kind == calibre.LibraryHealthNoFormats
}

func healthIssueLabel(kind calibre.LibraryHealthKind) string {
	switch kind {
	case calibre.LibraryHealthMissing:
		return locales.LibraryHealthMissing()
	case calibre.LibraryHealthNonRegular:
		return locales.LibraryHealthNonRegular()
	case calibre.LibraryHealthEmpty:
		return locales.LibraryHealthEmpty()
	case calibre.LibraryHealthSizeMismatch:
		return locales.LibraryHealthSizeMismatch()
	case calibre.LibraryHealthUnsafePath:
		return locales.LibraryHealthUnsafePath()
	case calibre.LibraryHealthChanged:
		return locales.LibraryHealthChanged()
	case calibre.LibraryHealthInvalidCover:
		return locales.HealthInvalidCover()
	case calibre.LibraryHealthUnregisteredCover:
		return locales.HealthUnregisteredCover()
	case calibre.LibraryHealthMissingCover:
		return locales.LibraryHealthMissingCover()
	case calibre.LibraryHealthMissingAuthor:
		return locales.LibraryHealthMissingAuthor()
	case calibre.LibraryHealthNoFormats:
		return locales.LibraryHealthNoFormats()
	default:
		return locales.LibraryHealthUnreadable()
	}
}

type healthRow struct {
	issue        *calibre.LibraryHealthIssue
	id           int64
	label, extra string
	header       bool
}
type healthRows struct {
	report *calibre.LibraryHealthReport
	filter healthFilter
	locale string
	rows   []healthRow
}

func (a *App) healthRowsFor(report *calibre.LibraryHealthReport) []healthRow {
	key := i18n.Locale()
	cache := &a.health.cached
	if cache.report == report && cache.filter == a.healthFilter && cache.locale == key {
		return cache.rows
	}
	var rows []healthRow
	switch a.healthFilter {
	case healthAll, healthFiles, healthMetadata:
		for i := range report.Issues {
			issue := &report.Issues[i]
			metadata := healthMetadataIssue(issue.Kind)
			if a.healthFilter == healthFiles && metadata || a.healthFilter == healthMetadata && !metadata {
				continue
			}
			var info string
			if issue.Kind == calibre.LibraryHealthSizeMismatch {
				info = locales.LibraryHealthSizes(humanSize(issue.ExpectedSize), humanSize(issue.ActualSize))
			}
			if issue.Path != "" {
				if info != "" {
					info += " · "
				}
				info += issue.Path
			}
			label := healthIssueLabel(issue.Kind)
			if issue.Format != "" {
				label += " · " + issue.Format
			}
			rows = append(rows, healthRow{id: issue.BookID, label: label, extra: info, issue: issue})
		}
	}
	if a.healthFilter == healthAll || a.healthFilter == healthExact {
		for i, group := range report.Duplicates {
			rows = append(rows, healthRow{label: locales.LibraryDuplicateGroup(group.Format, groupDigits(i+1)), header: true})
			for _, id := range group.BookIDs {
				rows = append(rows, healthRow{id: id, label: locales.LibraryHealthDuplicate()})
			}
		}
	}
	if a.healthFilter == healthAll || a.healthFilter == healthPossible {
		for _, group := range report.PossibleDuplicates {
			label := locales.LibraryHealthMatchingTitleAuthor()
			if group.Match == calibre.LibraryHealthMatchISBN {
				label = locales.LibraryHealthMatchingISBN()
			}
			rows = append(rows, healthRow{label: locales.LibraryHealthPossible() + " · " + label, header: true})
			for _, id := range group.BookIDs {
				rows = append(rows, healthRow{id: id})
			}
		}
	}
	*cache = healthRows{report, a.healthFilter, key, rows}
	return rows
}
