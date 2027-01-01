package app

import (
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/batch"
	"dalibre/internal/taskhistory"
)

func (a *App) taskImportHistory(c *ui.Context) {
	v := &a.taskHistoryView
	if a.lib == nil {
		taskHistoryNote(c, locales.TaskHistoryOpenLibraryScope())
		return
	}
	ui.Row(c).Padding(0, theme.Space6).Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
		a.taskActivityStatePicker(c, []taskhistory.State{taskhistory.Review, taskhistory.Failed, taskhistory.Confirmed}, importTaskStateLabel)
		a.taskHistoryRefreshButton(c)
	})
	switch {
	case v.importErr != nil:
		taskHistoryNote(c, presentError(v.importErr))
	case len(v.imports) == 0 && v.loading:
		taskHistoryNote(c, locales.CommonLoading())
	case len(v.imports) == 0:
		taskHistoryNote(c, locales.TaskHistoryEmptyImports())
	default:
		var rows []batch.Summary
		for _, entry := range v.imports {
			if matchesImportTask(entry, v.state) {
				rows = append(rows, entry)
			}
		}
		if len(rows) == 0 {
			taskHistoryNote(c, locales.TaskHistoryEmptyFilter())
			return
		}
		ui.Scroll(c).MaxHeight(420).Gap(theme.Space4).AlignItems(ui.Stretch).Children(func() {
			for _, entry := range rows {
				a.taskImportRow(c.Key(entry.ID), entry)
			}
		})
	}
}

func matchesImportTask(entry batch.Summary, state taskhistory.State) bool {
	switch state {
	case "":
		return true
	case taskhistory.Review:
		return !entry.RecordOnly && entry.Waiting+entry.Review+entry.Metadata > 0
	case taskhistory.Failed:
		return entry.Failed > 0
	case taskhistory.Confirmed:
		return entry.Pending() == 0 && entry.Failed == 0
	default:
		return false
	}
}

func importTaskStateLabel(state taskhistory.State) string {
	switch state {
	case taskhistory.Review:
		return locales.TaskHistoryImportPending()
	case taskhistory.Confirmed:
		return locales.TaskHistoryImportComplete()
	default:
		return taskStateLabel(state)
	}
}

func (a *App) taskImportRow(c *ui.Context, entry batch.Summary) {
	values := []struct {
		count int
		label func(string) string
	}{
		{entry.Added, locales.TaskHistoryBatchAdded},
		{entry.Formats, locales.TaskHistoryBatchFormats},
		{entry.Replaced, locales.TaskHistoryBatchReplaced},
		{entry.Duplicates + entry.Skipped, locales.TaskHistoryBatchSkipped},
		{entry.Failed, locales.TaskHistoryBatchErrors},
	}
	var counts []string
	for _, value := range values {
		if value.count != 0 {
			counts = append(counts, value.label(groupDigits(value.count)))
		}
	}
	label := locales.TaskHistoryImportComplete()
	if entry.Existing > 0 {
		label = locales.BatchComplete()
		counts = append(counts, locales.LibraryOrganizeCount()+" · "+groupDigits(entry.Existing), locales.BatchEnriched()+" · "+groupDigits(entry.Enriched))
	}
	show := locales.TaskHistoryViewBatch()
	mode := batchResult
	tone := pal().Success.FG
	if entry.RecordOnly && entry.Failed > 0 {
		label = locales.TaskHistoryBatchErrors(groupDigits(entry.Failed))
		tone = pal().Warning.FG
	} else if entry.Pending() > 0 {
		label = locales.BatchPendingCount(entry.Pending())
		show = locales.TaskHistoryContinueBatch()
		mode = batchOverview
		tone = pal().Warning.FG
	}
	ui.Row(c).Padding(theme.Space6, theme.Space8).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Text(c, batchSource(entry.Source)).FontSize(13).FontWeight(500).SingleLine()
			created := i18n.FormatDate(i18n.Locale(), entry.Created, i18n.DateOptions{Skeleton: "MMMdjm"})
			ui.Text(c, created+" · "+label).FontSize(11).TextColor(tone).SingleLine()
			if len(counts) > 0 {
				ui.Text(c, strings.Join(counts, " · ")).FontSize(11).TextColor(pal().TextSecondary).MaxLines(2)
			}
		})
		disabled := a.loading || a.batch.work || a.batch.loading
		if !entry.RecordOnly && (entry.Enriched > 0 || entry.Replaced > 0) {
			if widgets.IconButton(c, icons.Clock, locales.BatchRecoveryTitle(), false).Disabled(disabled).Clicked() {
				a.jobsOpen = false
				a.openBatchRecovery(entry.ID)
			}
		}
		if widgets.ButtonSized(c, widgets.Secondary, nil, show, theme.ControlS).Disabled(disabled).Clicked() {
			a.jobsOpen = false
			a.page = pageBatch
			a.closeResults()
			a.selectBatchView(entry.ID, mode)
		}
	})
}

func (a *App) taskActivityStatePicker(c *ui.Context, states []taskhistory.State, name func(taskhistory.State) string) {
	view := &a.taskHistoryView
	label := locales.TaskHistoryAllStates()
	if view.state != "" {
		label = name(view.state)
	}
	widgets.MenuButton(c, widgets.Secondary, nil, label).PopoverMenuButton(func(m *ui.Menu) {
		if m.Item(locales.TaskHistoryAllStates()).Radio(view.state == "").Chosen() {
			view.state, view.expanded = "", ""
		}
		for _, state := range states {
			if m.Item(name(state)).ID(string(state)).Radio(view.state == state).Chosen() {
				view.state, view.expanded = state, ""
			}
		}
	})
}

func (a *App) taskHistoryRefreshButton(c *ui.Context) {
	ui.Box(c).Grow(1)
	if widgets.IconButton(c, icons.Refresh, locales.TaskHistoryRefresh(), false).Disabled(a.taskHistoryView.loading).Clicked() {
		a.refreshTaskHistory()
	}
}
