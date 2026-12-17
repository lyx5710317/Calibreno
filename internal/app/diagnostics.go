package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/bookconvert"
	"dalibre/internal/device"
	"dalibre/internal/device/mtp"
	"dalibre/internal/readingai"
	"dalibre/internal/readingservice"
	"dalibre/internal/settings"
	"dalibre/internal/webdav"
)

type checkID int

const (
	checkLibrary checkID = iota
	checkEngine
	checkOCR
	checkReader
	checkUSB
	checkWPD
	checkCredentials
	checkAI
	checkDAV
	checkCount
)

type outcome int

const (
	notChecked outcome = iota
	passed
	attention
	absent
	unavailable
	locked
	unauthorized
	noSpace
	timedOut
	modelUnavailable
	conditionalUnavailable
)

type result struct {
	state outcome
	at    time.Time
}
type diagnostics struct {
	results         [checkCount]result
	cancel          context.CancelFunc
	generation      uint64
	library         string
	ai, dav         settings.ReadingService
	preview, saving bool
	note            string
}

func titleForCheck(id checkID) string {
	return [...]func() string{locales.DiagLibrary, locales.DiagEngine, locales.DiagOcr, locales.DiagReader, locales.DiagUsb, locales.DiagWpd, locales.DiagCredentials, locales.ReadingAssistant, locales.ReadingDav}[id]()
}

func (r result) describe(id checkID) (string, string) {
	switch r.state {
	case notChecked:
		return locales.DiagPending(), ""
	case passed:
		return locales.DiagOk(), ""
	case absent:
		return locales.DiagAbsent(), locales.DiagNoDevice()
	case unavailable:
		return locales.DiagUnsupported(), ""
	case locked:
		return locales.DiagFail(), locales.MtpRetry()
	case unauthorized:
		return locales.DiagFail(), locales.ReadingErrorAuth()
	case noSpace:
		return locales.DiagFail(), locales.ReadingErrorSpace()
	case timedOut:
		return locales.DiagFail(), locales.ReadingErrorTimeout()
	case modelUnavailable:
		return locales.DiagFail(), locales.ReadingErrorModel()
	case conditionalUnavailable:
		return locales.DiagFail(), locales.ReadingErrorWrite()
	}
	fixes := [...]func() string{locales.DiagLibraryFix, locales.DiagEngineFix, locales.DiagOcrFix, locales.DiagReaderFix, locales.DiagUsbFix, locales.DiagWpdFix, locales.DiagCredentialsFix, locales.ReadingErrorNetwork, locales.ReadingErrorNetwork}
	return locales.DiagFail(), fixes[id]()
}

// Build an allowlist report directly from result codes and timestamps. Never
// include the captured configuration or format raw filesystem/service errors.
func (d *diagnostics) report() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Calibreno · %s\n\n", locales.DiagTitle())
	for id, r := range d.results {
		status, hint := r.describe(checkID(id))
		fmt.Fprintf(&b, "%s · %s", titleForCheck(checkID(id)), status)
		if !r.at.IsZero() {
			fmt.Fprintf(&b, " · %s", r.at.Local().Format("2006-01-02 15:04:05"))
		}
		if hint != "" {
			fmt.Fprintf(&b, "\n  %s", hint)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func writableLibrary(root string) bool {
	if root == "" {
		return false
	}
	// Opening without CREATE or TRUNCATE checks access and leaves the database intact.
	f, err := os.OpenFile(filepath.Join(root, "metadata.db"), os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	if f.Close() != nil {
		return false
	}
	tmp, err := os.CreateTemp(root, ".calibreno-check-*")
	if err != nil {
		return false
	}
	_, writeErr := tmp.Write([]byte{0})
	closeErr := tmp.Close()
	removeErr := os.Remove(tmp.Name())
	return writeErr == nil && closeErr == nil && removeErr == nil
}
func runtimeFiles(root string, files ...string) bool {
	if root == "" {
		return false
	}
	for _, name := range files {
		s, err := os.Stat(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil || !s.Mode().IsRegular() || s.Size() == 0 {
			return false
		}
	}
	return true
}
func checkKeyStore(store secretStore) bool {
	if store == nil {
		return false
	}
	id, token := "calibreno-check-"+rand.Text(), rand.Text()
	if err := store.Set(id, token); err != nil {
		return false
	}
	value, err := store.Get(id)
	removed := store.Delete(id)
	return err == nil && removed == nil && value == token
}
func condition(ok bool) outcome {
	if ok {
		return passed
	}
	return attention
}
func portableResult(s mtp.Status) outcome {
	switch {
	case !s.Checked:
		return notChecked
	case s.Failed:
		return attention
	case s.Connected > s.Readable:
		return locked
	case s.Readable > 0:
		return passed
	default:
		return absent
	}
}

func (d *diagnostics) stop() {
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
	d.generation++
	d.preview = false
	d.note = ""
}
func (a *App) currentChecks() *diagnostics {
	d := &a.diagnostics
	ai, dav := a.connection(sectionAI), a.connection(sectionDAV)
	if d.library != a.batchKey || ai != d.ai || dav != d.dav {
		d.stop()
		if d.library != a.batchKey {
			d.results[checkLibrary] = result{}
		}
		if ai != d.ai {
			d.results[checkAI] = result{}
		}
		if dav != d.dav {
			d.results[checkDAV] = result{}
		}
		d.library, d.ai, d.dav = a.batchKey, ai, dav
	}
	return d
}

func (a *App) localChecks() {
	d := a.currentChecks()
	if d.cancel != nil {
		return
	}
	d.note = ""
	root := ""
	if a.lib != nil {
		root = a.lib.Root
	}
	dir, store := a.conversionEngine.Directory, a.secrets
	if dir == "" {
		dir = bookconvert.DefaultDirectory()
	}
	var src *mtp.Source
	usb := absent
	if a.dev != nil {
		src = a.dev.portable
		for _, dev := range a.dev.list {
			if dev.Info().Kind == "kindle" && !dev.Info().ReadOnly {
				usb = passed
			}
		}
	}
	webview := mygo.WebViewAvailable()
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	generation := d.generation
	a.run(func() {
		defer cancel()
		var states [checkAI]outcome
		states[checkLibrary] = condition(writableLibrary(root))
		states[checkEngine], states[checkOCR] = unavailable, unavailable
		if bookconvert.Supported() {
			states[checkEngine] = condition(runtimeFiles(dir, "electron/electron.exe", "engine/main.js", "kindle-runtime/mobitool.exe"))
			files, err := os.ReadDir(filepath.Join(dir, "pdf-ocr", "_internal"))
			states[checkOCR] = condition(err == nil && len(files) > 0 && runtimeFiles(dir, "pdf-ocr/pdf-ocr.exe"))
		}
		states[checkReader] = condition(webview)
		states[checkUSB] = usb
		if _, err := (device.Volumes{}).Storages(); err != nil {
			states[checkUSB] = attention
		}
		states[checkWPD] = unavailable
		if src != nil {
			states[checkWPD] = portableResult(src.Status())
		}
		if ctx.Err() != nil {
			return
		}
		states[checkCredentials] = condition(checkKeyStore(store))
		a.post(func() {
			if generation != a.currentChecks().generation {
				return
			}
			d.cancel = nil
			now := time.Now()
			for id, state := range states {
				d.results[id] = result{state, now}
			}
		})
	})
}

func connectionCheck(ctx context.Context, s serviceAccess) outcome {
	var err error
	if s.kind == sectionDAV {
		s.checked = nil // force a fresh probe instead of reusing a cached client
		_, err = s.davClient(ctx)
	} else {
		ep, key, e := s.credentials()
		err = e
		if err == nil {
			var client *readingai.Client
			client, err = readingai.New(ep, key, s.config.Model)
			if err == nil {
				err = client.Check(ctx)
			}
		}
	}
	switch {
	case err == nil:
		return passed
	case errors.Is(err, readingservice.Status(401)), errors.Is(err, readingservice.Status(403)):
		return unauthorized
	case errors.Is(err, readingservice.Status(507)):
		return noSpace
	case errors.Is(err, context.DeadlineExceeded):
		return timedOut
	case errors.Is(err, readingai.ErrModel):
		return modelUnavailable
	case errors.Is(err, webdav.ErrConditional):
		return conditionalUnavailable
	default:
		return attention
	}
}

func (a *App) networkCheck(kind settingsSection) {
	d := a.currentChecks()
	if d.cancel != nil || (kind != sectionAI && kind != sectionDAV) || !a.connection(kind).Enabled {
		return
	}
	s := a.access(kind)
	id := checkAI
	if kind == sectionDAV {
		id = checkDAV
	}
	d.note = ""
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	d.cancel = cancel
	generation := d.generation
	a.run(func() {
		defer cancel()
		state := connectionCheck(ctx, s)
		a.post(func() {
			if generation != a.currentChecks().generation {
				return
			}
			d.cancel = nil
			d.results[id] = result{state, time.Now()}
		})
	})
}

// Write a new file only. A report must never replace a database, book or
// existing report even if an unexpected path comes back from the dialog.
func saveDiagnosticReport(name, text string) error {
	if !strings.EqualFold(filepath.Ext(name), ".txt") {
		name += ".txt"
	}
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	err = errors.Join(err, f.Close())
	if err != nil {
		_ = os.Remove(name)
	}
	return err
}

func (a *App) saveDiagnostics() {
	d := a.currentChecks()
	if !d.preview || d.saving {
		return
	}
	text, generation := d.report(), d.generation
	options := mygo.SaveDialogOptions{Parent: a.win, Title: locales.DiagSave(), DefaultPath: "Calibreno-" + time.Now().Format("20060102-150405") + ".txt", Filters: []mygo.FileFilter{{Name: "Text", Extensions: []string{"txt"}}}}
	d.saving = true
	d.note = ""
	a.run(func() {
		path, err := mygo.Dialog.Save(options)
		if err == nil && path != "" {
			err = saveDiagnosticReport(path, text)
		}
		a.post(func() {
			d.saving = false
			if generation != d.generation {
				return
			}
			if err != nil {
				d.note = locales.DiagSaveError()
			} else if path != "" {
				d.note = locales.DiagSaved()
			}
		})
	})
}
