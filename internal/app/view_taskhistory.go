package app

import (
	"cmp"
	"errors"
	"slices"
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

type taskHistoryView struct {
	records          []taskhistory.Job
	imports          []batch.Summary
	err, importErr   error
	loading, refresh bool
	expanded, kind   string
	state            taskhistory.State
	tab              int
}

func (a *App) taskHistoryChanged() {
	a.post(func() {
		if a.jobsOpen {
			a.refreshTaskHistory()
		}
	})
}

func (a *App) ShutdownTaskHistory() {
	if a.taskHistory != nil {
		_ = a.taskHistory.Close()
	}
}

func (a *App) refreshTaskHistory() {
	if a.taskHistory == nil || a.loading {
		return
	}
	view := &a.taskHistoryView
	if view.loading {
		view.refresh = true
		return
	}
	view.loading, view.refresh = true, false
	key := a.batchKey
	if key == "" && a.lib != nil {
		key = batch.LibraryKey(a.lib)
	}
	lib, generation, store := a.lib, a.loadGen, a.batchStore
	a.run(func() {
		records, err := a.loadTaskHistory(nil, taskhistory.LocalScope)
		if lib != nil {
			libraryJobs, libraryErr := a.loadTaskHistory(lib, key)
			records = append(records, libraryJobs...)
			err = errors.Join(err, libraryErr)
			slices.SortStableFunc(records, func(left, right taskhistory.Job) int {
				return cmp.Compare(right.CreatedAt.UnixNano(), left.CreatedAt.UnixNano())
			})
		}
		var imports []batch.Summary
		var importErr error
		if key != "" && store != nil {
			imports, importErr = store.List(key)
		}
		a.post(func() {
			if a.lib != lib || a.loadGen != generation {
				return
			}
			view.records, view.err, view.loading = records, err, false
			view.imports, view.importErr = imports, importErr
			if view.refresh && a.jobsOpen {
				a.refreshTaskHistory()
			}
		})
	})
}

func (a *App) taskTransferHistory(c *ui.Context) {
	v := &a.taskHistoryView
	ui.Row(c).Gap(theme.Space6).AlignItems(ui.Center).Padding(0, theme.Space6).Children(func() {
		a.taskHistoryFilters(c, v)
		ui.Box(c).Grow(1)
		if widgets.IconButton(c, icons.Refresh, locales.TaskHistoryRefresh(), false).Disabled(v.loading).Clicked() {
			a.refreshTaskHistory()
		}
	})
	switch {
	case v.err != nil:
		taskHistoryNote(c, presentError(v.err))
	case len(v.records) == 0 && v.loading:
		taskHistoryNote(c, locales.CommonLoading())
	case len(v.records) == 0:
		taskHistoryNote(c, locales.TaskHistoryEmpty())
	default:
		a.taskTransferRecords(c, v)
	}
}

func taskHistoryNote(c *ui.Context, message string) {
	ui.Text(c, message).Padding(theme.Space12, theme.Space8).
		FontSize(12).TextColor(pal().TextSecondary).MaxLines(4)
}

var taskTransferKinds = [...]string{"kindle_usb", "kindle_email", "weread", "boox", "koreader"}

var taskTransferStates = [...]taskhistory.State{
	taskhistory.Queued, taskhistory.Sending, taskhistory.Written, taskhistory.Transferred,
	taskhistory.Submitted, taskhistory.Confirmed, taskhistory.Review, taskhistory.Failed,
	taskhistory.Skipped, taskhistory.Canceled,
}

func (a *App) taskHistoryFilters(c *ui.Context, v *taskHistoryView) {
	kindLabel := locales.TaskHistoryAllTargets()
	if v.kind != "" {
		kindLabel = taskKindLabel(v.kind)
	}
	widgets.MenuButton(c, widgets.Secondary, nil, kindLabel).PopoverMenuButton(func(m *ui.Menu) {
		if m.Item(locales.TaskHistoryAllTargets()).Radio(v.kind == "").Chosen() {
			v.kind, v.expanded = "", ""
		}
		for _, kind := range taskTransferKinds {
			if m.Item(taskKindLabel(kind)).Radio(v.kind == kind).Chosen() {
				v.kind, v.expanded = kind, ""
			}
		}
	})
	stateLabel := locales.TaskHistoryAllStates()
	if v.state != "" {
		stateLabel = taskStateLabel(v.state)
	}
	widgets.MenuButton(c, widgets.Secondary, nil, stateLabel).PopoverMenuButton(func(m *ui.Menu) {
		if m.Item(locales.TaskHistoryAllStates()).Radio(v.state == "").Chosen() {
			v.state, v.expanded = "", ""
		}
		for _, state := range taskTransferStates {
			if m.Item(taskStateLabel(state)).Radio(v.state == state).Chosen() {
				v.state, v.expanded = state, ""
			}
		}
	})
}

func (a *App) taskTransferRecords(c *ui.Context, v *taskHistoryView) {
	shown := false
	ui.Scroll(c).MaxHeight(420).Gap(theme.Space4).AlignItems(ui.Stretch).Children(func() {
		for _, job := range v.records {
			if !slices.Contains(taskTransferKinds[:], job.Kind) || v.kind != "" && job.Kind != v.kind {
				continue
			}
			items := job.Items
			if v.state != "" {
				items = nil
				for _, item := range job.Items {
					if item.State == v.state {
						items = append(items, item)
					}
				}
			}
			if len(items) == 0 {
				continue
			}
			a.taskTransferGroup(c.Key(job.ID), job, items, !shown)
			shown = true
		}
		if !shown {
			taskHistoryNote(c, locales.TaskHistoryEmptyFilter())
		}
	})
}

func (a *App) taskTransferGroup(c *ui.Context, job taskhistory.Job, items []taskhistory.Item, first bool) {
	v := &a.taskHistoryView
	expanded := v.expanded == job.ID || v.expanded == "" && first
	name := taskKindLabel(job.Kind)
	if job.Target != "" && job.Target != name {
		name += " · " + job.Target
	}
	detail := []string{i18n.FormatDate(i18n.Locale(), job.CreatedAt, i18n.DateOptions{Skeleton: "MMMdjm"})}
	if strings.EqualFold(job.Origin, "mcp") {
		detail = append(detail, "MCP")
	}
	if job.PreviousID != "" {
		detail = append(detail, locales.TaskHistoryRetryAttempt())
	}
	finished := 0
	for _, item := range job.Items {
		if item.State != taskhistory.Queued && item.State != taskhistory.Sending {
			finished++
		}
	}
	detail = append(detail, locales.TaskHistoryProgress(groupDigits(finished), groupDigits(len(job.Items))))
	ui.Column(c).Gap(theme.Space2).AlignItems(ui.Stretch).Children(func() {
		header := ui.ButtonBase(c).Padding(theme.Space6, theme.Space8).Gap(theme.Space8).
			Radius(theme.RadiusSM).AlignItems(ui.Center).Label(name)
		if header.Hovered() {
			header.Background(pal().Hover)
		}
		header.OnClick(func() {
			if expanded {
				v.expanded = "-"
			} else {
				v.expanded = job.ID
			}
		}).Children(func() {
			ui.Icon(c, icons.Send).FontSize(15).TextColor(pal().IconMuted)
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
				ui.Text(c, name).FontSize(13).FontWeight(600).SingleLine()
				ui.Text(c, strings.Join(detail, " · ")).FontSize(11).TextColor(pal().TextSecondary).SingleLine()
			})
			icon := icons.ChevronRight
			if expanded {
				icon = icons.ChevronDown
			}
			ui.Icon(c, icon).FontSize(14).TextColor(pal().IconMuted)
		})
		if expanded {
			for _, item := range items {
				key := any(item.BookUUID)
				if item.BookUUID == "" {
					key = item.BookID
				}
				a.taskTransferRow(c.Key(key), job, item)
			}
		}
	})
}

func (a *App) taskTransferRow(c *ui.Context, job taskhistory.Job, item taskhistory.Item) {
	ui.Row(c).Padding(theme.Space4, theme.Space8, theme.Space4, theme.Space24).
		Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Text(c, item.Title).FontSize(12).FontWeight(500).SingleLine().Tooltip(item.Title)
			format := item.Format
			if item.SourceFormat != "" && item.SourceFormat != item.Format {
				format = item.SourceFormat
				if item.Format != "" {
					format += " → " + item.Format
				}
			}
			label := taskStateLabel(item.State)
			if format != "" {
				label = format + " · " + label
			}
			tone := pal().TextSecondary
			switch item.State {
			case taskhistory.Failed:
				tone = pal().Danger.FG
			case taskhistory.Review:
				tone = pal().Warning.FG
			case taskhistory.Confirmed, taskhistory.Written:
				tone = pal().Success.FG
			}
			if item.HasRetry {
				label += " · " + locales.TaskHistoryRetried()
			}
			ui.Text(c, label).FontSize(11).TextColor(tone).SingleLine()
			reason := taskDetailLabel(item.Detail)
			if item.State == taskhistory.Review && (item.Detail == "" || item.Detail == "transfer") {
				reason = locales.TaskHistoryManual()
			}
			if reason != "" {
				ui.Text(c, reason).FontSize(11).TextColor(pal().TextSecondary).MaxLines(2)
			}
		})
		if book := a.byID[item.BookID]; book != nil && book.UUID == item.BookUUID {
			if widgets.IconButton(c, icons.Library, locales.JobsShowInLibrary(), false).Clicked() {
				a.jobsOpen = false
				a.showInLibrary(book.ID)
			}
		}
		if a.canRetryTransferTask(job, item) {
			if widgets.IconButton(c, icons.Refresh, locales.TaskHistoryRetry(), false).Clicked() {
				a.retryTransferTask(job, item)
			}
		} else if item.State == taskhistory.Failed && !item.HasRetry {
			ui.Icon(c, icons.Alert).FontSize(14).TextColor(pal().IconMuted).Tooltip(locales.TaskHistoryRetryUnavailable())
		}
		if job.Kind == "weread" && item.State == taskhistory.Review {
			if item.ProviderID != "" {
				if widgets.IconButton(c, icons.CheckCircle, locales.WeReadConfirm(), false).Disabled(a.weRead.busy).Clicked() {
					a.confirmWeRead(item.ProviderID)
				}
			}
			if widgets.IconButton(c, icons.Settings, locales.WeReadSettings(), false).Clicked() {
				a.jobsOpen = false
				a.openTransferSettings(transferWeRead)
			}
		}
	})
}

func taskKindLabel(kind string) string {
	switch kind {
	case "kindle_usb":
		return locales.TaskHistoryKindleUSB()
	case "kindle_email":
		return locales.TaskHistoryKindleEmail()
	case "boox":
		return locales.TransferBOOX()
	case "koreader":
		return locales.TransferKOReader()
	case "weread":
		return locales.TransferWeRead()
	default:
		return locales.TaskHistoryTransfers()
	}
}

func taskStateLabel(state taskhistory.State) string {
	switch state {
	case taskhistory.Queued:
		return locales.TaskHistoryQueued()
	case taskhistory.Sending:
		return locales.TaskHistorySending()
	case taskhistory.Written:
		return locales.TaskHistoryWritten()
	case taskhistory.Transferred:
		return locales.TaskHistoryTransferred()
	case taskhistory.Submitted:
		return locales.TaskHistorySubmitted()
	case taskhistory.Confirmed:
		return locales.TaskHistoryConfirmed()
	case taskhistory.Review:
		return locales.TaskHistoryReview()
	case taskhistory.Failed:
		return locales.TaskHistoryFailed()
	case taskhistory.Skipped:
		return locales.TaskHistorySkipped()
	default:
		return locales.TaskHistoryCanceled()
	}
}

// Adapters persist these reason codes so accounts, local paths and server
// responses do not become part of task history.
func taskDetailLabel(detail string) string {
	switch detail {
	case "":
		return ""
	case "no_format":
		return locales.TaskHistoryNoFormat()
	case "unreadable":
		return locales.TaskHistoryUnreadable()
	case "too_large":
		return locales.TaskHistoryTooLarge()
	case "conversion":
		return locales.TaskHistoryConversion()
	case "connection":
		return locales.TaskHistoryConnection()
	case "rejected":
		return locales.TaskHistoryRejected()
	case "login":
		return locales.TaskHistoryLogin()
	case "manual":
		return locales.TaskHistoryManual()
	case "duplicate":
		return locales.TaskHistoryDuplicate()
	case "interrupted":
		return locales.TaskHistoryInterrupted()
	case "index":
		return locales.TaskHistoryIndex()
	case "not_attempted", "interrupted_before_send":
		return locales.TaskHistoryNotAttempted()
	case "book_changed":
		return locales.TaskHistoryBookChanged()
	case "storage":
		return locales.TaskHistoryStorage()
	default:
		return locales.TaskHistoryTransferError()
	}
}
