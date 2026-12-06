package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/batch"
	"dalibre/internal/boox"
	"dalibre/internal/calibre"
	"dalibre/internal/device"
	"dalibre/internal/device/usbms"
	"dalibre/internal/settings"
	"dalibre/internal/smartdevice"
	"dalibre/internal/taskhistory"
	"dalibre/internal/weread"
)

// Transfer history aggregates the transfers without changing the result
// returned by a provider or persisting provider errors and credentials.
type transferHistory struct {
	app      *App
	id       string
	finished []bool
}

func transferHistoryItems(books []*calibre.Book) []taskhistory.Item {
	items := make([]taskhistory.Item, len(books))
	for i, b := range books {
		if b != nil {
			items[i] = taskhistory.Item{BookID: b.ID, BookUUID: b.UUID, Title: b.Title}
		}
	}
	return items
}

func (a *App) beginTransferHistory(lib *calibre.Library, kind, targetID, target, origin, previous string, items []taskhistory.Item) (*transferHistory, error) {
	t := &transferHistory{app: a, finished: make([]bool, len(items))}
	if a.taskHistory == nil {
		return t, nil
	}
	if targetID == "" {
		targetID = kind
	}
	id, err := a.taskHistory.Start(taskhistory.Job{
		Library: batch.LibraryKey(lib), Kind: kind, TargetID: targetID,
		Target: target, Origin: origin, PreviousID: previous, Items: items,
	})
	if err != nil {
		if errors.Is(err, taskhistory.ErrRetryUnavailable) {
			a.taskHistoryChanged()
			return nil, errors.New(locales.TaskHistoryRetryUnavailable())
		}
		return nil, err
	}
	t.id = id
	a.taskHistoryChanged()
	return t, nil
}

// The callers prepare the exact verified library path they will send. Keep
// the source fingerprint to make any explicit retry verifiable.
func (t *transferHistory) sending(index int, file, source, format string) bool {
	if t.id == "" {
		return true
	}
	read, size, err := calibre.FileFingerprint(file)
	if err != nil {
		t.finish(index, taskhistory.Failed, source, format, "unreadable")
		return false
	}
	return t.sendingFingerprint(index, source, format, read, size)
}

func (t *transferHistory) sendingFingerprint(index int, source, format, fingerprint string, size int64) bool {
	return t.update(index, taskhistory.Result{
		State: taskhistory.Sending, SourceFormat: source, Format: format, Fingerprint: fingerprint, Size: size,
	})
}

func (t *transferHistory) update(index int, result taskhistory.Result) bool {
	if t.id == "" {
		return true
	}
	if err := t.app.taskHistory.Update(t.id, index, result); err != nil {
		t.app.post(func() { t.app.toastErrorSummary(locales.ErrorUnexpected(), err) })
		return false
	}
	t.app.taskHistoryChanged()
	return true
}

func (t *transferHistory) finish(index int, state taskhistory.State, source, format, detail string) {
	t.complete(index, taskhistory.Result{State: state, SourceFormat: source, Format: format, Detail: detail})
}

func (t *transferHistory) complete(index int, result taskhistory.Result) {
	t.finished[index] = true
	t.update(index, result)
}

func (t *transferHistory) finishRemaining(canceled bool) {
	for i, done := range t.finished {
		if done {
			continue
		}
		state, detail := taskhistory.Skipped, "not_attempted"
		if canceled {
			state, detail = taskhistory.Canceled, "interrupted_before_send"
		}
		t.finish(i, state, "", "", detail)
	}
}

func transferTargetID(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

func kindleEmailTarget(conf settings.Email, address string) string {
	return transferTargetID(strings.ToLower(strings.TrimSpace(conf.Host)), strconv.Itoa(conf.ServerPort()),
		string(emailSecurity(conf)), strings.TrimSpace(conf.From), strings.TrimSpace(address))
}

func kindleEmailLabel(k settings.Kindle) string {
	if name := strings.TrimSpace(k.Name); name != "" {
		return name
	}
	return locales.TransferKindleEmail()
}

func booxHistoryResult(outcome boox.Outcome, err error, format string) taskhistory.Result {
	r := taskhistory.Result{SourceFormat: format, Format: format}
	switch {
	case outcome == boox.Sent && err == nil:
		r.State = taskhistory.Confirmed
	case outcome == boox.Unconfirmed:
		r.State, r.Detail = taskhistory.Review, "transfer"
	case err == nil:
		r.State, r.Detail = taskhistory.Review, "transfer"
	default:
		r.State, r.Detail = taskhistory.Failed, booxHistoryError(err)
		if r.Detail == "transfer" {
			r.State = taskhistory.Review
		}
	}
	return r
}

func weReadHistoryResult(result weReadResult) taskhistory.Result {
	r := taskhistory.Result{SourceFormat: "EPUB", Format: "EPUB", ProviderID: result.recordID}
	switch {
	case result.duplicate != nil:
		r.State, r.Detail = taskhistory.Skipped, "duplicate"
	case result.status == weread.StatusImported:
		r.State = taskhistory.Confirmed
	case result.status == weread.StatusPending:
		r.State, r.Detail = taskhistory.Review, "transfer"
	case result.status == weread.StatusLoginRequired:
		r.State, r.Detail = taskhistory.Failed, "login"
	case result.status == weread.StatusManual:
		r.State, r.Detail = taskhistory.Failed, "manual"
	default:
		r.State, r.Detail = taskhistory.Failed, "transfer"
	}
	return r
}

func (a *App) updateConfirmedWeReadTask(recordID string) {
	if a.taskHistory == nil {
		return
	}
	confirmed, err := a.taskHistory.ConfirmProvider("weread", recordID)
	if err != nil {
		a.toastErrorSummary(locales.ErrorUnexpected(), err)
		return
	}
	if confirmed {
		a.taskHistoryChanged()
	}
}

// Only offers a retry for a known unsuccessful operation with a verifiable
// source and a provider for which the same target can be identified.
func (a *App) canRetryTransferTask(job taskhistory.Job, item taskhistory.Item) bool {
	if a.lib == nil || a.busy != "" || a.loading || item.State != taskhistory.Failed || item.HasRetry ||
		item.Fingerprint == "" || item.SourceFormat == "" || item.BookUUID == "" {
		return false
	}
	key := a.batchKey
	if key == "" {
		key = batch.LibraryKey(a.lib)
	}
	if job.Library != key {
		return false
	}
	switch job.Kind {
	case "boox":
		target, err := boox.NormalizeAddress(a.settings.BOOXAddress)
		return err == nil && transferTargetID(target) == job.TargetID
	case "kindle_email":
		for _, k := range a.emailKindles() {
			if kindleEmailTarget(a.settings.Email, k.Address) == job.TargetID {
				return true
			}
		}
	case "kindle_usb":
		for _, d := range a.devices() {
			if d.Info().ID != "" && transferTargetID(d.Info().ID) == job.TargetID {
				return true
			}
		}
	case "koreader":
		d := a.connectedDevice()
		return d != nil && isKOReader(d.Info().App) && d.Info().ID != "" && transferTargetID(d.Info().ID) == job.TargetID
	}
	return false
}

func (a *App) retryTransferTask(job taskhistory.Job, item taskhistory.Item) {
	if !a.canRetryTransferTask(job, item) {
		return
	}
	lib := a.lib
	b, err := lib.BookByUUID(item.BookUUID)
	if err != nil || b == nil {
		a.toastError(calibre.ErrBookChanged)
		return
	}
	_, file, err := libraryFormatPaths(lib, b, item.SourceFormat)
	if err != nil {
		a.toastError(err)
		return
	}
	// Fingerprinting can take time for large books. Reconfirm the current
	// library, connection and source snapshot when returning to the UI.
	a.run(func() {
		targetDigest, size, err := calibre.FileFingerprint(file)
		a.post(func() {
			if err != nil || targetDigest != item.Fingerprint || size != item.Size {
				a.toastError(calibre.ErrBookChanged)
				return
			}
			if a.lib != lib || !a.canRetryTransferTask(job, item) {
				return
			}
			current, err := lib.BookByUUID(item.BookUUID)
			if err != nil || current == nil || current.ID != b.ID || !current.LastModified.Equal(b.LastModified) {
				a.toastError(calibre.ErrBookChanged)
				return
			}
			ids := []int64{current.ID}
			switch job.Kind {
			case "boox":
				a.sendBooksToBOOXAttempt(ids, item.SourceFormat, job.ID)
			case "kindle_email":
				for _, k := range a.emailKindles() {
					if kindleEmailTarget(a.settings.Email, k.Address) == job.TargetID {
						m, noFormat, tooBig := kindleMessage(lib, current, k.Address)
						if noFormat || tooBig || m.Attachment == nil || m.Attachment.Path != file {
							a.toastError(calibre.ErrBookChanged)
							return
						}
						a.emailBooksAttempt(*k, ids, job.ID)
						return
					}
				}
			case "kindle_usb":
				for _, d := range a.devices() {
					if d.Info().ID != "" && transferTargetID(d.Info().ID) == job.TargetID {
						format := deviceFormat(d, current.Formats)
						if (format != "" && format != item.SourceFormat) || (format == "" && (item.SourceFormat != "EPUB" || item.Format != "AZW3")) {
							a.toastError(calibre.ErrBookChanged)
							return
						}
						a.sendToReaderAttempt(d, ids, job.ID)
						return
					}
				}
			case "koreader":
				d := a.connectedDevice()
				if d.Format(current.Formats) != item.SourceFormat {
					a.toastError(calibre.ErrBookChanged)
					return
				}
				a.sendToDeviceAttempt(d, ids, job.ID)
			}
		})
	})
}

// stable fallback for the only current USB reader kind; a name is not used
// as a persistent identity for retry.
func usbHistoryTargetID(id, name string) string {
	if id != "" {
		return transferTargetID(id)
	}
	return transferTargetID("unknown", name)
}

func transferMissingBookLabel(id int64) string { return fmt.Sprintf("#%d", id) }

func wirelessHistoryResult(err error) taskhistory.Result {
	if err == nil {
		return taskhistory.Result{State: taskhistory.Transferred}
	}
	var refused *smartdevice.RefusedError
	var pathErr *os.PathError
	switch {
	case errors.As(err, &refused):
		return taskhistory.Result{State: taskhistory.Failed, Detail: "rejected"}
	case errors.As(err, &pathErr):
		return taskhistory.Result{State: taskhistory.Failed, Detail: "unreadable"}
	default:
		return taskhistory.Result{State: taskhistory.Review, Detail: "transfer"}
	}
}

type trackedUSBUpload interface {
	SendTracked(context.Context, []device.Upload, func(int), func(int) bool, func(int, error)) ([]device.Book, error)
}

func usbHistoryResult(err error) taskhistory.Result {
	if err == nil {
		return taskhistory.Result{State: taskhistory.Written}
	}
	if errors.Is(err, usbms.ErrFormat) || errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
		return taskhistory.Result{State: taskhistory.Failed, Detail: "storage"}
	}
	return taskhistory.Result{State: taskhistory.Review, Detail: "transfer"}
}

func usbHistoryErrors(err error) (map[int]error, bool) {
	perFile := make(map[int]error)
	indexFailed := false
	errs := []error{err}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		errs = joined.Unwrap()
	}
	for _, failure := range errs {
		if failure == nil {
			continue
		}
		var fileErr *usbms.SendError
		if errors.As(failure, &fileErr) {
			perFile[fileErr.Index] = fileErr.Err
		} else if !errors.Is(failure, context.Canceled) {
			indexFailed = true
		}
	}
	return perFile, indexFailed
}

func usbHistoryWasWritten(up device.Upload, sent []device.Book) bool {
	return slices.ContainsFunc(sent, func(written device.Book) bool {
		return (up.Book.UUID != "" && up.Book.UUID == written.UUID) ||
			(up.Book.ApplicationID != 0 && up.Book.ApplicationID == written.ApplicationID)
	})
}

func (t *transferHistory) noteUSBIndexFailure(uploads []device.Upload, indices []int, sent []device.Book, err error) {
	_, indexFailed := usbHistoryErrors(err)
	if !indexFailed {
		return
	}
	for i, up := range uploads {
		if usbHistoryWasWritten(up, sent) {
			t.finish(indices[i], taskhistory.Written, "", "", "index")
		}
	}
}

func (t *transferHistory) finishUSB(uploads []device.Upload, indices []int, sent []device.Book, err error) {
	perFile, indexFailed := usbHistoryErrors(err)
	for i, up := range uploads {
		if usbHistoryWasWritten(up, sent) {
			detail := ""
			if indexFailed {
				detail = "index"
			}
			t.finish(indices[i], taskhistory.Written, "", "", detail)
		} else if errors.Is(perFile[i], usbms.ErrFormat) || errors.Is(perFile[i], os.ErrNotExist) || errors.Is(perFile[i], os.ErrPermission) {
			t.finish(indices[i], taskhistory.Failed, "", "", "storage")
		} else {
			t.finish(indices[i], taskhistory.Review, "", "", "transfer")
		}
	}
}
