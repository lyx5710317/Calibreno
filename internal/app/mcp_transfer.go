//go:build !lite

package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/boox"
	"dalibre/internal/calibre"
	"dalibre/internal/mcp"
	"dalibre/internal/smartdevice"
	"dalibre/internal/taskhistory"
	"dalibre/internal/weread"
)

// The destination IDs belong to this app session. They change when a
// different reader connects or the configured BOOX address changes.
type mcpTransferState struct {
	active      *mcpTransferRun
	reader      *smartdevice.Device
	readerID    string
	booxAddress string
	booxID      string
}

type mcpTransferRun struct {
	cancel context.CancelFunc
	done   chan struct{}
}

type mcpTransferDestination struct {
	info    mcp.TransferTarget
	reader  *smartdevice.Device
	address string
}

func (h mcpHost) TransferTargets(ctx context.Context) ([]mcp.TransferTarget, error) {
	var targets []mcp.TransferTarget
	if !h.a.onMain(ctx, func() {
		if ctx.Err() != nil {
			return
		}
		for _, target := range h.a.mcpTransferDestinations() {
			targets = append(targets, target.info)
		}
	}) {
		return nil, ctx.Err()
	}
	return targets, ctx.Err()
}

func (a *App) mcpTransferDestinations() []mcpTransferDestination {
	state := &a.mcpTransfers
	targets := []mcpTransferDestination{
		{info: mcp.TransferTarget{ID: "koreader", Kind: "koreader", Name: "KOReader", State: "disconnected", Reason: "Connect KOReader to Calibreno first."}},
		{info: mcp.TransferTarget{ID: "boox", Kind: "boox", Name: "BOOXDrop", State: "needs_setup", Reason: "Set the BOOXDrop address in Calibreno.", Formats: slices.Clone(booxFormatOrder)}},
		{info: mcp.TransferTarget{ID: "weread", Kind: "weread", Name: locales.TransferWeRead(), State: "ready", Formats: []string{"EPUB"}}},
	}
	reader := a.connectedDevice()
	if reader != nil && !isKOReader(reader.Info().App) {
		reader = nil
	}
	if reader != state.reader {
		state.reader, state.readerID = reader, "koreader-"+newCatalogID()
	}
	if reader != nil {
		target := &targets[0]
		info := reader.Info()
		target.reader = reader
		target.info.ID, target.info.Name, target.info.State, target.info.Reason = state.readerID, info.Name, "ready", ""
		for _, ext := range info.Extensions {
			format := strings.ToUpper(ext)
			if !slices.Contains(target.info.Formats, format) {
				target.info.Formats = append(target.info.Formats, format)
			}
		}
	}
	address, _ := boox.NormalizeAddress(a.settings.BOOXAddress)
	if address != state.booxAddress {
		state.booxAddress, state.booxID = address, "boox-"+newCatalogID()
	}
	if address != "" {
		target := &targets[1]
		target.address = address
		target.info.ID, target.info.State = state.booxID, "ready"
		target.info.Reason = "Address configured; receipt is checked during transfer."
	}
	switch {
	case a.weRead.client == nil || a.weRead.history == nil, a.weRead.status == weread.StatusManual:
		targets[2].info.State = "needs_setup"
		targets[2].info.Reason = "Check the WeRead connection in Calibreno."
	case a.weRead.status == weread.StatusLoginRequired:
		targets[2].info.State = "login_required"
		targets[2].info.Reason = "Sign into WeRead in Calibreno's dedicated browser."
	case a.weRead.busy:
		targets[2].info.State, targets[2].info.Reason = "busy", "WeRead is busy."
	}
	if a.loading || a.busy != "" || state.active != nil {
		for i := range targets {
			if targets[i].info.State == "ready" {
				targets[i].info.State, targets[i].info.Reason = "busy", "Calibreno is busy."
			}
		}
	}
	return targets
}

func (h mcpHost) SendBooks(ctx context.Context, req mcp.TransferRequest, report func(mcp.TransferBookResult)) error {
	a, expectedLib := h.a, h.Library()
	finished := make(chan error, 1)
	started := make(chan struct{})
	a.post(func() {
		close(started)
		if err := ctx.Err(); err != nil {
			finished <- err
			return
		}
		if !a.settings.MCP.On || !a.settings.MCP.AllowsChanges() {
			finished <- errors.New("Calibreno MCP cannot make changes")
			return
		}
		if a.lib == nil || a.lib != expectedLib || a.libID == "" || a.libID != req.LibraryID || a.loading {
			finished <- errors.New("the current library changed; check get_library_context again")
			return
		}
		targets := a.mcpTransferDestinations()
		i := slices.IndexFunc(targets, func(t mcpTransferDestination) bool { return t.info.ID == req.TargetID })
		if i < 0 {
			finished <- errors.New("the transfer destination changed; call list_transfer_targets again")
			return
		}
		target := targets[i]
		if target.info.State != "ready" {
			finished <- fmt.Errorf("%s: %s", target.info.Name, target.info.Reason)
			return
		}
		if req.Format != "" && !slices.Contains(target.info.Formats, req.Format) {
			finished <- fmt.Errorf("%s does not accept %s", target.info.Name, req.Format)
			return
		}
		books := make([]*calibre.Book, len(req.BookIDs))
		for i, id := range req.BookIDs {
			books[i] = a.byID[id]
		}
		items := transferHistoryItems(books)
		for i, id := range req.BookIDs {
			if items[i].BookID == 0 {
				items[i].BookID, items[i].Title = id, transferMissingBookLabel(id)
			}
		}
		targetID := target.info.Kind
		if target.reader != nil {
			info := target.reader.Info()
			targetID = usbHistoryTargetID(info.ID, info.Name)
		} else if target.address != "" {
			targetID = transferTargetID(target.address)
		}
		historyTask, err := a.beginTransferHistory(a.lib, target.info.Kind, targetID, target.info.Name, "mcp", "", items)
		if err != nil {
			finished <- err
			return
		}
		jobCtx, cancel := context.WithCancel(ctx)
		run := &mcpTransferRun{cancel: cancel, done: make(chan struct{})}
		a.mcpTransfers.active = run
		a.busy, a.busyDone, a.busyTotal, a.busyStop = locales.DeviceSending(target.info.Name), 0, len(books), cancel
		device := a.device
		if target.reader != nil {
			device.sending, device.sent = len(books), 0
		}
		client, history := a.weRead.client, a.weRead.history
		if target.info.Kind == "weread" {
			a.weRead.busy, a.weRead.cancel, a.weRead.done = true, cancel, run.done
			a.weRead.status = weread.StatusSending
		}
		work := mcpTransferWork{lib: a.lib, target: target, booxSend: a.readingTransfers.send, client: client, history: history, record: historyTask}
		a.run(func() {
			err := a.sendMCPTransfer(jobCtx, &work, run, device, req, books, report)
			cancel()
			close(run.done)
			finished <- err
		})
	})

	// Once the work starts, wait for its definitive result even when
	// canceled. A provider can report an uncertain upload as it stops.
	select {
	case <-started:
	case <-ctx.Done():
		select {
		case <-started:
		default:
			return ctx.Err()
		}
	}
	return <-finished
}

type mcpTransferWork struct {
	lib        *calibre.Library
	target     mcpTransferDestination
	booxSend   func(context.Context, string, string, string, string) (boox.Outcome, error)
	client     weReadClient
	history    *weread.History
	record     *transferHistory
	lastBook   *calibre.Book
	lastWeRead weReadResult
}

func (a *App) sendMCPTransfer(ctx context.Context, work *mcpTransferWork, run *mcpTransferRun, device *deviceState, req mcp.TransferRequest, books []*calibre.Book, report func(mcp.TransferBookResult)) error {
	var confirmed, failed int
	var firstFailure mcp.TransferBookResult
	var uncertain []string
	var batchErr error
	for i, book := range books {
		if batchErr = ctx.Err(); batchErr != nil {
			break
		}
		result := mcp.TransferBookResult{BookID: req.BookIDs[i], State: "failed"}
		if book == nil {
			result.Error = "The book is no longer in the library."
		} else {
			result.Title = book.Title
			batchErr = work.sendBook(ctx, book, req.Format, i, &result)
		}
		if !work.record.finished[i] {
			state, detail := taskhistory.Failed, "book_changed"
			if result.State == "skipped" {
				state, detail = taskhistory.Skipped, "no_format"
			} else if result.Format != "" {
				detail = "unreadable"
			}
			work.record.finish(i, state, result.Format, result.Format, detail)
		}
		switch result.State {
		case "confirmed":
			confirmed++
		case "unconfirmed":
			uncertain = append(uncertain, result.Title)
		case "failed", "skipped":
			if failed == 0 {
				firstFailure = result
			}
			failed++
		}
		report(result)
		a.post(func() {
			if a.mcpTransfers.active == run {
				a.busyDone = i + 1
				if work.target.reader != nil {
					device.sent = i + 1
				}
			}
		})
		if batchErr != nil {
			break
		}
	}

	work.record.finishRemaining(ctx.Err() != nil)
	a.post(func() {
		a.mcpTransfers.active = nil
		a.busy, a.busyDone, a.busyTotal, a.busyStop = "", 0, 0, nil
		target := work.target.info
		switch target.Kind {
		case "koreader":
			device.sending, device.sent = 0, 0
			if confirmed > 0 {
				a.toast("%s", locales.WirelessSent(confirmed, target.Name))
			}
		case "boox":
			if confirmed > 0 {
				a.toast("%s", locales.BooxSent(confirmed))
			}
		case "weread":
			a.weRead.busy, a.weRead.cancel, a.weRead.done = false, nil, nil
			if book := work.lastBook; book != nil {
				a.applyWeReadSendResult(weReadRequest{Title: book.Title, lib: work.lib, id: book.ID, uuid: book.UUID}, work.history, work.lastWeRead)
			} else {
				a.weRead.status = weread.StatusReady
			}
		}
		if failed > 0 && target.Kind != "weread" && !errors.Is(batchErr, context.Canceled) {
			title := firstFailure.Title
			if title == "" {
				title = fmt.Sprintf("#%d", firstFailure.BookID)
			}
			message := locales.BooxFailed(title, firstFailure.Error)
			if failed > 1 {
				message += " " + locales.BooxMoreFailed(failed-1)
			}
			a.toasts = append(a.toasts, toastMsg{text: message, error: true})
		} else if batchErr != nil {
			a.toastError(batchErr)
		}
		if len(uncertain) > 0 && target.Kind == "boox" {
			a.toastError(errors.New(locales.BooxUnconfirmed(strings.Join(uncertain, ", "))))
		}
	})
	return batchErr
}

func (w *mcpTransferWork) sendBook(ctx context.Context, book *calibre.Book, preferred string, index int, result *mcp.TransferBookResult) error {
	current, err := w.lib.Book(book.ID)
	if err != nil || current.UUID != book.UUID || !current.LastModified.Equal(book.LastModified) {
		result.Error = "The book changed; find it again before sending."
		return nil
	}
	target := w.target.info
	format := preferred
	if format == "" {
		i := slices.IndexFunc(target.Formats, func(f string) bool { return slices.Contains(current.Formats, f) })
		if i >= 0 {
			format = target.Formats[i]
		}
	}
	result.Format = format
	if !slices.Contains(current.Formats, format) {
		result.State, result.Error = "skipped", "The book has no suitable existing format."
		return nil
	}
	if target.Kind == "weread" {
		return w.sendWeReadBook(ctx, current, index, result)
	}

	original, file, err := libraryFormatPaths(w.lib, current, format)
	if err != nil {
		result.Error = err.Error()
		return nil
	}
	if err := ctx.Err(); err != nil {
		result.State, result.Error = "skipped", err.Error()
		return err
	}
	if target.Kind == "boox" {
		if !w.record.sending(index, file, format, format) {
			result.Error = "Calibreno could not prepare the transfer."
			return nil
		}
		outcome, err := w.booxSend(ctx, w.target.address, format, booxFileName(current, format, original), file)
		w.record.complete(index, booxHistoryResult(outcome, err, format))
		switch {
		case err != nil:
			result.Error = booxMessage(err)
			if errors.Is(err, boox.ErrDisconnected) || errors.Is(err, boox.ErrIncompatible) || ctx.Err() != nil {
				return errors.Join(ctx.Err(), err)
			}
		case outcome == boox.Sent:
			result.State = "confirmed"
		default:
			result.State = "unconfirmed"
		}
		return nil
	}

	reader := w.target.reader
	select {
	case <-reader.Done():
		result.Error = smartdevice.ErrGone.Error()
		return smartdevice.ErrGone
	default:
	}
	if !w.record.sending(index, file, format, format) {
		result.Error = "Calibreno could not prepare the transfer."
		return nil
	}
	send := deviceBook(current, file, format)
	send.Cover = coverFile(w.lib, current)
	stop := context.AfterFunc(ctx, reader.Disconnect)
	defer stop()
	processed := false
	n, err := reader.SendTracked([]smartdevice.Book{send}, func(int) { processed = true }, nil, func(_ int, err error) {
		w.record.complete(index, wirelessHistoryResult(err))
	})
	if n == 1 {
		result.State = "confirmed"
		return nil
	}
	var refused *smartdevice.RefusedError
	if err != nil {
		result.Error = err.Error()
	}
	if !errors.As(err, &refused) && (processed || errors.Is(err, smartdevice.ErrGone) || errors.Is(err, smartdevice.ErrTimeout)) {
		result.State = "unconfirmed"
	}
	if ctx.Err() != nil || errors.Is(err, smartdevice.ErrGone) || errors.Is(err, smartdevice.ErrTimeout) {
		return errors.Join(ctx.Err(), err)
	}
	return nil
}

func (w *mcpTransferWork) sendWeReadBook(ctx context.Context, book *calibre.Book, index int, result *mcp.TransferBookResult) error {
	limit, cancel := context.WithTimeout(ctx, 85*time.Second)
	defer cancel()
	r := sendWeRead(limit, w.client, w.history, w.lib, book, "", w.record, index)
	w.record.complete(index, weReadHistoryResult(r))
	w.lastBook, w.lastWeRead = book, r
	switch {
	case r.duplicate != nil:
		result.State = "duplicate"
		if r.duplicate.Status == weread.StatusPending {
			result.PreviousState = "pending"
		} else {
			result.PreviousState = "confirmed"
		}
	case r.status == weread.StatusImported:
		result.State = "confirmed"
	case r.status == weread.StatusPending:
		result.State = "pending"
	case r.status == weread.StatusLoginRequired:
		result.State = "login_required"
		return errors.New("sign in to WeRead before continuing")
	case r.status == weread.StatusManual:
		if err := ctx.Err(); err != nil {
			result.State, result.Error = "skipped", err.Error()
			return err
		}
		if r.historyErr != nil {
			result.Error = "Calibreno could not save the WeRead transfer history."
		} else {
			result.Error = "Use manual import in Calibreno."
		}
		return errors.New(result.Error)
	}
	if r.err != nil {
		result.Error = r.err.Error()
	}
	if r.historyErr != nil {
		result.Error = "Calibreno could not save the WeRead transfer history."
	}
	return ctx.Err()
}

// ShutdownMCPTransfer lets active providers finish their cancellation and
// persist an uncertain WeRead attempt before the browser closes.
func (a *App) ShutdownMCPTransfer() {
	if run := a.mcpTransfers.active; run != nil {
		run.cancel()
		select {
		case <-run.done:
		case <-time.After(4 * time.Second):
		}
	}
}
