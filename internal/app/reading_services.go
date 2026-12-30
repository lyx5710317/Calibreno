package app

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/edition"
	"dalibre/internal/readingservice"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingsync"
	"dalibre/internal/settings"
	"dalibre/internal/webdav"
)

type pdfAIEdit struct {
	baseURL, model, key  string
	independentURL       string
	useAssistant         bool
	busy, saving, failed bool
	status               string
}

func readingServiceAvailable(kind settingsSection) bool {
	return kind == sectionDAV || !edition.Lite && kind == sectionAI
}

type serviceEditor struct {
	draft          settings.ReadingService
	editing        bool
	independentURL string
	password       string
	remember       bool
	verified       bool
	cancel         context.CancelFunc
	generation     int
	message        string
	session        settings.ReadingService
	sessionSecret  string
	checked        *webdav.Checked
}

func (a *App) service(kind settingsSection) (*serviceEditor, *settings.ReadingService) {
	if kind == sectionAI {
		return &a.readers.ai, &a.settings.Assistant
	}
	return &a.readers.dav, &a.settings.WebDAV
}

func (a *App) connection(kind settingsSection) settings.ReadingService {
	if !readingServiceAvailable(kind) {
		return settings.ReadingService{}
	}
	e, saved := a.service(kind)
	if e.session.Enabled {
		return e.session
	}
	return *saved
}

func secretIndex(kind settingsSection, ep readingservice.Endpoint, account string) string {
	if kind == sectionAI {
		return ep.SecretKey("ai", account)
	}
	return ep.SecretKey("webdav", account)
}

// Existing connections use the endpoint-derived key. A replacement gets
// its own slot so that a failed settings write cannot destroy the old key.
func credentialIndex(kind settingsSection, ep readingservice.Endpoint, d settings.ReadingService) string {
	if kind == sectionAI && d.KeyID != "" {
		return ep.SecretKey("ai:"+d.KeyID, d.Account)
	}
	return secretIndex(kind, ep, d.Account)
}

func (a *App) editAssistant() {
	e, conf := &a.readers.ai, a.connection(sectionAI)
	if !conf.Enabled || a.pdfAIEdit.busy {
		return
	}
	e.resetTest()
	e.editing, e.draft, e.remember = true, conf, !e.session.Enabled
	e.independentURL, e.password = conf.Endpoint, ""
}

func (e *serviceEditor) cancelEdit() {
	if !e.editing {
		return
	}
	e.resetTest()
	e.editing, e.password, e.independentURL = false, "", ""
	e.draft = settings.ReadingService{}
}

func (e *serviceEditor) reuseKey(current settings.ReadingService) bool {
	return e.editing && current.Enabled && current.RequiresSecret && !current.UsePDFAPI &&
		!e.draft.UsePDFAPI && e.draft.Endpoint == current.Endpoint && e.draft.Account == current.Account && e.password == ""
}

func (e *serviceEditor) resetTest() {
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	e.generation++
	e.verified = false
	e.message = ""
	e.checked = nil
}

func (a *App) probeReading(kind settingsSection) {
	if !readingServiceAvailable(kind) {
		return
	}
	e, _ := a.service(kind)
	a.probeEditor(kind, e, nil)
}

func (a *App) probeEditor(kind settingsSection, e *serviceEditor, notify func()) {
	e.resetTest()
	d := e.draft
	d.Model = strings.TrimSpace(d.Model)
	d.Account = strings.TrimSpace(d.Account)
	d.Space = strings.TrimSpace(d.Space)
	if kind == sectionAI {
		d.KeyID = ""
		if d.UsePDFAPI {
			d.Endpoint = pdfServiceRoot(a.settings.PDFAI)
			d.RequiresSecret = a.settings.PDFAI.KeyID != ""
			e.password = ""
		} else {
			d.Endpoint = strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(d.Endpoint), "/"), "/chat/completions")
			d.RequiresSecret = e.password != ""
		}
	}
	ep, err := readingservice.New(d.Endpoint, d.Local)
	if err != nil {
		e.message = locales.ReadingErrorURL()
		return
	}
	d.Endpoint = ep.Root()
	if kind == sectionDAV && d.Space == "" {
		e.message = locales.ReadingSpaceHint()
		return
	}
	if kind == sectionAI && d.Model == "" {
		e.message = locales.ReadingErrorModel()
		return
	}
	e.draft = d
	secret := e.password
	if kind == sectionAI && e.editing {
		current := a.connection(kind)
		if a.settings.PDFAI.UseAssistant && (d.UsePDFAPI || current.Endpoint != d.Endpoint) {
			e.message = locales.AiLinkedAddress()
			return
		}
		if e.reuseKey(current) {
			d.RequiresSecret, d.KeyID, secret = true, current.KeyID, e.sessionSecret
			e.draft = d
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	generation := e.generation
	probe := serviceAccess{config: d, kind: kind, store: a.secrets, sessionSecret: secret, pdf: a.settings.PDFAI}
	probe.config.Enabled = true
	a.run(func() {
		defer cancel()
		var checked *webdav.Checked
		var err error
		if kind == sectionAI {
			err = probe.checkModel(ctx)
		} else {
			checked, err = probe.davClient(ctx)
		}
		a.post(func() {
			if e.generation != generation {
				return
			}
			e.cancel = nil
			if notify != nil {
				defer notify()
			}
			if err != nil {
				if kind == sectionAI {
					e.message = assistantError(err)
				} else {
					e.message = readingError(err)
				}
				return
			}
			e.verified = true
			e.checked = checked
		})
	})
}

func (a *App) enableReading(kind settingsSection) {
	if !readingServiceAvailable(kind) {
		return
	}
	e, _ := a.service(kind)
	a.enableEditor(kind, e)
}

// The settings page and reader own independent drafts. Publish only a
// successfully tested connection, leaving either draft intact on failure.
func (a *App) enableEditor(kind settingsSection, e *serviceEditor) bool {
	editing := kind == sectionAI && e.editing
	if !e.verified || e.cancel != nil || a.connection(kind).Enabled != editing {
		return false
	}
	if editing && (a.pdfAIEdit.busy || a.settings.PDFAI.UseAssistant && e.draft.Endpoint != a.settings.Assistant.Endpoint) {
		return false
	}
	conf := e.draft
	ep, err := readingservice.New(conf.Endpoint, conf.Local)
	if err != nil {
		e.message = locales.ReadingErrorURL()
		return false
	}
	conf.Enabled = true
	shared := kind == sectionAI && conf.UsePDFAPI
	if shared {
		if a.pdfAIEdit.busy || !matchesPDFService(conf, a.settings.PDFAI) {
			e.resetTest()
			e.message = locales.AiChanged()
			return false
		}
	} else if !editing || !e.reuseKey(a.connection(kind)) {
		conf.RequiresSecret = e.password != ""
	}
	if kind == sectionDAV && a.settings.ReadingDevice == "" {
		a.settings.ReadingDevice = readingsync.NewID()
	}
	if editing && a.settings.Assistant.Enabled {
		if !a.replaceAssistant(e, conf, ep) {
			return false
		}
	} else if e.remember {
		secret := e.password
		if editing && e.reuseKey(e.session) {
			secret = e.sessionSecret
		}
		if !a.persistConnection(kind, e, conf, ep, secret) {
			return false
		}
	} else {
		if !editing || !e.reuseKey(e.session) {
			e.sessionSecret = e.password
		}
		e.session = conf
	}
	e.password, e.message = "", ""
	e.verified = false
	if editing {
		e.cancelEdit()
		if a.settings.PDFAI.UseAssistant {
			a.pdfAIEdit.status = ""
			a.refreshPDFWorkspace()
		}
		if a.pdfAIEdit.useAssistant && !a.settings.PDFAI.UseAssistant {
			if a.canShareAssistant() {
				a.pdfAIEdit.baseURL = conf.Endpoint
			} else {
				a.pdfAIEdit.useAssistant, a.pdfAIEdit.baseURL = false, a.pdfAIEdit.independentURL
			}
		}
	}
	if live, _ := a.service(kind); live != e {
		live.resetTest()
		*live = serviceEditor{generation: live.generation, session: e.session, sessionSecret: e.sessionSecret}
	}
	a.refreshReaderTools(kind)
	return true
}

// Only replace the saved connection after checking the draft. Never move a
// credential between endpoints, or delete one owned by PDF recognition.
func (a *App) replaceAssistant(e *serviceEditor, next settings.ReadingService, ep readingservice.Endpoint) bool {
	if edition.Lite {
		return false
	}
	old := a.settings.Assistant
	reuse := e.reuseKey(old)
	var previousKey, newKey string
	if old.RequiresSecret && !old.UsePDFAPI && !reuse {
		prev, err := readingservice.New(old.Endpoint, old.Local)
		if err != nil || a.secrets == nil {
			e.message = locales.AiEditSaveFailed()
			return false
		}
		previousKey = credentialIndex(sectionAI, prev, old)
	}
	if next.RequiresSecret && !next.UsePDFAPI && !reuse {
		next.KeyID = rand.Text()
		newKey = credentialIndex(sectionAI, ep, next)
		if e.password == "" || a.secrets == nil || a.secrets.Set(newKey, e.password) != nil {
			e.message = locales.AiEditSaveFailed()
			return false
		}
	}
	a.settings.Assistant = next
	if a.settings.Save() != nil {
		a.settings.Assistant = old
		if newKey != "" {
			_ = a.secrets.Delete(newKey)
		}
		e.message = locales.AiEditSaveFailed()
		return false
	}
	if previousKey != "" && a.secrets.Delete(previousKey) != nil {
		a.toast("%s", locales.AiCleanupWarning())
	}
	return true
}

// Persist an already checked connection. A session is not a credential source
// for another feature until the user explicitly chooses to remember it.
func (a *App) persistConnection(kind settingsSection, e *serviceEditor, conf settings.ReadingService, ep readingservice.Endpoint, secret string) bool {
	if !readingServiceAvailable(kind) {
		return false
	}
	_, saved := a.service(kind)
	if saved.Enabled {
		return false
	}
	own := conf.RequiresSecret && !(kind == sectionAI && conf.UsePDFAPI)
	key := secretIndex(kind, ep, conf.Account)
	if own && (secret == "" || a.secrets == nil || a.secrets.Set(key, secret) != nil) {
		e.message = locales.ReadingErrorSave()
		return false
	}
	old := *saved
	*saved = conf
	if a.settings.Save() != nil {
		*saved = old
		if own {
			_ = a.secrets.Delete(key)
		}
		e.message = locales.ReadingErrorSave()
		return false
	}
	e.session, e.sessionSecret, e.message = settings.ReadingService{}, "", ""
	return true
}

func (a *App) rememberReading(kind settingsSection) {
	if !readingServiceAvailable(kind) {
		return
	}
	e, _ := a.service(kind)
	conf := e.session
	if !conf.Enabled {
		return
	}
	ep, err := readingservice.New(conf.Endpoint, conf.Local)
	if err != nil || (kind == sectionAI && conf.UsePDFAPI && !matchesPDFService(conf, a.settings.PDFAI)) {
		e.message = locales.ReadingErrorURL()
		return
	}
	a.persistConnection(kind, e, conf, ep, e.sessionSecret)
}

func (a *App) disconnectReading(kind settingsSection) {
	if !readingServiceAvailable(kind) {
		return
	}
	e, saved := a.service(kind)
	if saved.Enabled {
		var secretKey string
		if saved.RequiresSecret && !(kind == sectionAI && saved.UsePDFAPI) {
			ep, err := readingservice.New(saved.Endpoint, saved.Local)
			if err != nil || a.secrets == nil {
				e.message = locales.ReadingErrorForget()
				return
			}
			secretKey = credentialIndex(kind, ep, *saved)
		}
		// Persist the disconnect before deleting the credential. A failed
		// settings write must never turn an authenticated account anonymous.
		old, previousPDF := *saved, a.settings.PDFAI
		unlinkPDF := kind == sectionAI && previousPDF.UseAssistant
		if unlinkPDF {
			if a.pdfAIEdit.busy {
				e.message = locales.ErrorBusy()
				return
			}
			a.settings.PDFAI = settings.PDFAI{}
		}
		*saved = settings.ReadingService{}
		if a.settings.Save() != nil {
			*saved, a.settings.PDFAI = old, previousPDF
			e.message = locales.ReadingErrorForget()
			return
		}
		if secretKey != "" && a.secrets.Delete(secretKey) != nil {
			*saved, a.settings.PDFAI = old, previousPDF
			_ = a.settings.Save()
			e.checked = nil
			e.message = locales.ReadingErrorForget()
			return
		}
		if kind == sectionAI && (unlinkPDF || a.pdfAIEdit.useAssistant) {
			a.resetPDFAIEdit()
			a.refreshPDFWorkspace()
		}
	}
	e.resetTest()
	generation := e.generation
	*e = serviceEditor{generation: generation}
	a.refreshReaderTools(kind)
}

func (a *App) refreshReaderTools(kind settingsSection) {
	// The same address and model can have a different key after reconnect.
	// Never show an earlier network check as proof of the new credentials.
	a.diagnostics.stop()
	if kind == sectionAI {
		a.diagnostics.results[checkAI] = result{}
	} else {
		a.diagnostics.results[checkDAV] = result{}
	}
	for _, r := range a.readers.windows {
		if kind == sectionAI {
			r.releaseBook()
			if !a.connection(kind).Enabled {
				if r.parked != nil {
					r.parked.stop()
					r.parked = nil
				}
				r.drafts = nil
				r.unreadReply = false
			} else if r.parked != nil && !r.parked.saving {
				r.parked.stopAssistant()
				r.parked.message, r.parked.bad = "", false
			}
			if r.tools.panel == kind || r.tools.collapsed {
				if !a.connection(kind).Enabled {
					r.closeTools()
				} else if !r.tools.saving {
					// Retain unsent work across setup, invalidate prior authorization.
					r.stopAssistant()
					r.tools.message, r.tools.bad = "", false
				}
			}
			r.recheckBookIfReady()
		} else if r.tools.panel == kind {
			r.closeTools()
		}
		if r.win != nil && !r.closed {
			r.win.Invalidate()
		}
	}
}

// Snapshot configuration on the UI thread. Access the credential store only
// when a reader explicitly sends a request or starts a sync.
type serviceAccess struct {
	config        settings.ReadingService
	kind          settingsSection
	store         secretStore
	sessionSecret string
	checked       *webdav.Checked
	pdf           settings.PDFAI
}

func (a *App) access(kind settingsSection) serviceAccess {
	if !readingServiceAvailable(kind) {
		return serviceAccess{kind: kind}
	}
	e, _ := a.service(kind)
	return serviceAccess{config: a.connection(kind), kind: kind, store: a.secrets,
		sessionSecret: e.sessionSecret, checked: e.checked, pdf: a.settings.PDFAI}
}
func (s serviceAccess) credentials() (readingservice.Endpoint, string, error) {
	ep, err := readingservice.New(s.config.Endpoint, s.config.Local)
	if !readingServiceAvailable(s.kind) || err != nil || !s.config.Enabled {
		return ep, "", readingservice.ErrEndpoint
	}
	if s.kind == sectionAI && s.config.UsePDFAPI {
		if !matchesPDFService(s.config, s.pdf) {
			return ep, "", readingservice.ErrEndpoint
		}
		key, err := pdfAIKey(s.store, s.pdf.KeyID)
		if err != nil {
			return ep, "", errSharedPDFKey
		}
		return ep, key, nil
	}
	secret := s.sessionSecret
	if secret == "" && s.config.RequiresSecret {
		if s.store == nil {
			return ep, "", readingservice.Status(401)
		}
		secret, err = s.store.Get(credentialIndex(s.kind, ep, s.config))
		if err != nil || secret == "" {
			return ep, "", readingservice.Status(401)
		}
	}
	return ep, secret, nil
}

var errSharedPDFKey = errors.New("PDF credential unavailable")

func readingError(err error) string {
	switch {
	case errors.Is(err, readingservice.ErrEndpoint):
		return locales.ReadingErrorURL()
	case errors.Is(err, readingservice.Status(401)), errors.Is(err, readingservice.Status(403)):
		return locales.ReadingErrorAuth()
	case errors.Is(err, readingservice.Status(429)):
		return locales.ReadingErrorBusy()
	case errors.Is(err, readingservice.Status(507)):
		return locales.ReadingErrorSpace()
	case errors.Is(err, context.DeadlineExceeded):
		return locales.ReadingErrorTimeout()
	case errors.Is(err, webdav.ErrConditional):
		return locales.ReadingErrorWrite()
	case errors.Is(err, readingstate.ErrSyncChanged), errors.Is(err, readingsync.ErrChanged), errors.Is(err, readingservice.Status(412)):
		return locales.ReadingErrorChanged()
	case errors.Is(err, readingsync.ErrRecord), errors.Is(err, readingservice.ErrInvalid), errors.Is(err, readingservice.ErrSize):
		return locales.ReadingErrorData()
	}
	return locales.ReadingErrorNetwork()
}
