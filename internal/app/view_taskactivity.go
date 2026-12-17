package app

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/icons"
	"dalibre/internal/app/theme"
	"dalibre/internal/app/widgets"
	"dalibre/internal/taskhistory"
)

func (a *App) taskActivityHistory(c *ui.Context, kind string) {
	if kind == taskhistory.KindOPDS && a.lib == nil {
		taskHistoryNote(c, locales.TaskHistoryOpenLibraryScope())
		return
	}
	ui.Row(c).Padding(0, theme.Space6).Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
		a.taskActivityStatePicker(c, []taskhistory.State{
			taskhistory.Queued, taskhistory.Sending, taskhistory.Confirmed, taskhistory.Review,
			taskhistory.Failed, taskhistory.Skipped, taskhistory.Canceled,
		}, activityFilterStateLabel)
		a.taskHistoryRefreshButton(c)
	})
	v := &a.taskHistoryView
	if v.err != nil {
		taskHistoryNote(c, presentError(v.err))
	}
	if v.loading && len(v.records) == 0 {
		taskHistoryNote(c, locales.CommonLoading())
		return
	}
	foundKind, shown := false, false
	ui.Scroll(c).MaxHeight(420).Gap(theme.Space4).AlignItems(ui.Stretch).Children(func() {
		for _, job := range v.records {
			if job.Kind != kind {
				continue
			}
			foundKind = true
			for i, item := range job.Items {
				if v.state != "" && item.State != v.state {
					continue
				}
				shown = true
				a.taskActivityRow(c.Key(fmt.Sprintf("%s:%d", job.ID, i)), job, item)
			}
		}
		if !shown {
			switch {
			case foundKind:
				taskHistoryNote(c, locales.TaskHistoryEmptyFilter())
			case kind == taskhistory.KindOPDS:
				taskHistoryNote(c, locales.TaskHistoryEmptyOPDS())
			default:
				taskHistoryNote(c, locales.TaskHistoryEmptyConversions())
			}
		}
	})
}

func activityFilterStateLabel(state taskhistory.State) string {
	if state == taskhistory.Confirmed {
		return locales.TaskHistoryImportComplete()
	}
	return taskStateLabel(state)
}

func activityPhaseLabel(job taskhistory.Job, item taskhistory.Item) string {
	if item.Activity == nil {
		return activityFilterStateLabel(item.State)
	}
	if item.State != taskhistory.Sending && item.State != taskhistory.Confirmed {
		return activityFilterStateLabel(item.State)
	}
	switch item.Activity.Phase {
	case "downloading":
		return locales.SettingsDownloadingLabel()
	case "processing":
		return locales.TaskHistoryPreparingImport()
	case "importing":
		return locales.TaskHistoryImporting()
	case "imported":
		return locales.TaskHistoryImported()
	case "converting":
		return locales.TaskHistoryConverting()
	case "publishing":
		return locales.TaskHistoryPublishing()
	case "preview":
		return locales.TaskHistoryTrialSaved()
	case "exported":
		return locales.TaskHistoryExported()
	case "added_format":
		return locales.TaskHistoryFormatAdded()
	}
	if job.Kind == taskhistory.KindConversion && item.State == taskhistory.Sending {
		return locales.TaskHistoryConverting()
	}
	return activityFilterStateLabel(item.State)
}

func (a *App) taskActivityRow(c *ui.Context, job taskhistory.Job, item taskhistory.Item) {
	label := activityPhaseLabel(job, item)
	tone := pal().TextSecondary
	switch item.State {
	case taskhistory.Failed:
		tone = pal().Danger.FG
	case taskhistory.Review:
		tone = pal().Warning.FG
	case taskhistory.Confirmed:
		tone = pal().Success.FG
	}
	parts := []string{i18n.FormatDate(i18n.Locale(), job.CreatedAt, i18n.DateOptions{Skeleton: "MMMdjm"})}
	switch {
	case job.Library == taskhistory.LocalScope:
		parts = append(parts, locales.TaskHistoryLocalFile())
	case job.Target != "":
		parts = append(parts, job.Target)
	}
	if strings.EqualFold(job.Origin, "mcp") {
		parts = append(parts, "MCP")
	}
	format := item.Format
	if item.SourceFormat != "" && item.SourceFormat != item.Format {
		format = item.SourceFormat
		if item.Format != "" {
			format += " → " + item.Format
		}
	}
	if format != "" {
		label = format + " · " + label
	}
	if item.HasRetry {
		parts = append(parts, locales.TaskHistoryRetried())
	}

	ui.Row(c).Padding(theme.Space6, theme.Space8).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Text(c, item.Title).FontSize(13).FontWeight(500).SingleLine().Tooltip(item.Title)
			ui.Text(c, label).FontSize(12).TextColor(tone).SingleLine()
			ui.Text(c, strings.Join(parts, " · ")).FontSize(11).TextColor(pal().TextSecondary).SingleLine()
			if activity := item.Activity; activity != nil {
				if item.State == taskhistory.Sending && activity.ProgressTotal > 0 {
					fraction := min(1, float64(activity.ProgressDone)/float64(activity.ProgressTotal))
					ui.Progress(c, fraction).Height(3)
				}
				if item.State == taskhistory.Confirmed && activity.OutputPath != "" {
					ui.Text(c, filepath.Base(activity.OutputPath)).FontSize(11).TextColor(pal().TextSecondary).SingleLine()
				}
			}
			if reason := activityDetailLabel(item.Detail); reason != "" {
				ui.Text(c, reason).FontSize(11).TextColor(pal().TextSecondary).MaxLines(2)
			}
		})
		if a.canCancelActivity(job) {
			if widgets.IconButton(c, icons.X, locales.CommonCancel(), false).Clicked() {
				a.cancelActivity(job)
			}
		}
		if a.lib != nil && job.Library != taskhistory.LocalScope && item.State == taskhistory.Confirmed {
			if book := a.byID[item.BookID]; book != nil && book.UUID == item.BookUUID {
				if widgets.IconButton(c, icons.Library, locales.JobsShowInLibrary(), false).Clicked() {
					a.jobsOpen = false
					a.showInLibrary(book.ID)
				}
			}
		}
		if item.State == taskhistory.Confirmed && item.Activity != nil && item.Activity.OutputPath != "" {
			if widgets.IconButton(c, icons.Folder, locales.TaskHistoryShowOutput(), false).Clicked() {
				a.openActivityOutput(job, item)
			}
		}
		if !item.HasRetry && a.canRetryActivity(job, item) {
			retry := locales.CommonTryAgain()
			if item.Activity != nil && job.Kind == taskhistory.KindConversion && item.Activity.Workspace != "" {
				retry = locales.TaskHistoryContinueOCR()
			}
			if widgets.IconButton(c, icons.Refresh, retry, false).Clicked() {
				a.jobsOpen = false
				a.retryActivity(job, item)
			}
		}
	})
}

func activityDetailLabel(reason string) string {
	switch reason {
	case "activity_failed":
		return locales.TaskHistoryActivityFailed()
	case "interrupted":
		return locales.TaskHistoryActivityInterrupted()
	default:
		return taskDetailLabel(reason)
	}
}
