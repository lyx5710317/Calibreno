package app

import (
	"context"
	"errors"
	"strings"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingservice"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingsync"
	"dalibre/internal/settings"
	"dalibre/internal/webdav"
)

type serviceEditor struct {
	draft         settings.ReadingService
	password      string
	remember      bool
	verified      bool
	cancel        context.CancelFunc
	generation    int
	message       string
	session       settings.ReadingService
	sessionSecret string
	checked       *webdav.Checked
}

func (a *App) service(kind settingsSection) (*serviceEditor, *settings.ReadingService) {
	if kind == sectionAI {
		return &a.readers.ai, &a.settings.Assistant
	}
	return &a.readers.dav, &a.settings.WebDAV
}

func (a *App) connection(kind settingsSection) settings.ReadingService {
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
	e, _ := a.service(kind)
	e.resetTest()
	d := e.draft
	d.Model = strings.TrimSpace(d.Model)
	d.Account = strings.TrimSpace(d.Account)
	d.Space = strings.TrimSpace(d.Space)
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
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	generation, secret := e.generation, e.password
	a.run(func() {
		defer cancel()
		var checked *webdav.Checked
		var err error
		if kind == sectionAI {
			var c *readingai.Client
			if c, err = readingai.New(ep, secret, d.Model); err == nil {
				err = c.Check(ctx)
			}
		} else {
			var c *webdav.Client
			if c, err = webdav.New(ep, d.Account, secret); err == nil {
				checked, err = c.Check(ctx)
				if err == nil && !checked.CanUpdate() {
					err = webdav.ErrConditional
				}
			}
		}
		a.post(func() {
			if e.generation != generation {
				return
			}
			e.cancel = nil
			if err != nil {
				e.message = readingError(err)
				return
			}
			e.verified = true
			e.checked = checked
		})
	})
}

func (a *App) enableReading(kind settingsSection) {
	e, saved := a.service(kind)
	if !e.verified || e.cancel != nil {
		return
	}
	conf := e.draft
	ep, err := readingservice.New(conf.Endpoint, conf.Local)
	if err != nil {
		e.message = locales.ReadingErrorURL()
		return
	}
	conf.Enabled = true
	conf.RequiresSecret = e.password != ""
	key := secretIndex(kind, ep, conf.Account)
	if kind == sectionDAV && a.settings.ReadingDevice == "" {
		a.settings.ReadingDevice = readingsync.NewID()
	}
	if e.remember {
		if conf.RequiresSecret && (a.secrets == nil || a.secrets.Set(key, e.password) != nil) {
			e.message = locales.ReadingErrorSave()
			return
		}
		old := *saved
		*saved = conf
		if a.settings.Save() != nil {
			*saved = old
			if conf.RequiresSecret {
				_ = a.secrets.Delete(key)
			}
			e.message = locales.ReadingErrorSave()
			return
		}
	} else {
		e.session = conf
		e.sessionSecret = e.password
	}
	e.password, e.message = "", ""
	e.verified = false
	a.refreshReaderTools(kind)
}

func (a *App) disconnectReading(kind settingsSection) {
	e, saved := a.service(kind)
	a.refreshReaderTools(kind)
	if saved.Enabled {
		var secretKey string
		if saved.RequiresSecret {
			ep, err := readingservice.New(saved.Endpoint, saved.Local)
			if err != nil || a.secrets == nil {
				e.message = locales.ReadingErrorForget()
				return
			}
			secretKey = secretIndex(kind, ep, saved.Account)
		}
		// Persist the disconnect before deleting the credential. A failed
		// settings write must never turn an authenticated account anonymous.
		old := *saved
		*saved = settings.ReadingService{}
		if a.settings.Save() != nil {
			*saved = old
			e.message = locales.ReadingErrorForget()
			return
		}
		if secretKey != "" && a.secrets.Delete(secretKey) != nil {
			*saved = old
			_ = a.settings.Save()
			e.checked = nil
			e.message = locales.ReadingErrorForget()
			return
		}
	}
	e.resetTest()
	generation := e.generation
	*e = serviceEditor{generation: generation}
}

func (a *App) refreshReaderTools(kind settingsSection) {
	for _, r := range a.readers.windows {
		if r.tools.panel == kind {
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
}

func (a *App) access(kind settingsSection) serviceAccess {
	e, _ := a.service(kind)
	return serviceAccess{a.connection(kind), kind, a.secrets, e.sessionSecret, e.checked}
}
func (s serviceAccess) credentials() (readingservice.Endpoint, string, error) {
	ep, err := readingservice.New(s.config.Endpoint, s.config.Local)
	if err != nil || !s.config.Enabled {
		return ep, "", readingservice.ErrEndpoint
	}
	secret := s.sessionSecret
	if secret == "" && s.config.RequiresSecret {
		if s.store == nil {
			return ep, "", readingservice.Status(401)
		}
		secret, err = s.store.Get(secretIndex(s.kind, ep, s.config.Account))
		if err != nil || secret == "" {
			return ep, "", readingservice.Status(401)
		}
	}
	return ep, secret, nil
}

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
	case errors.Is(err, readingai.ErrModel):
		return locales.ReadingErrorModel()
	case errors.Is(err, readingai.ErrInput):
		return locales.ReadingLimits()
	case errors.Is(err, webdav.ErrConditional):
		return locales.ReadingErrorWrite()
	case errors.Is(err, readingstate.ErrSyncChanged), errors.Is(err, readingsync.ErrChanged), errors.Is(err, readingservice.Status(412)):
		return locales.ReadingErrorChanged()
	case errors.Is(err, readingsync.ErrRecord), errors.Is(err, readingservice.ErrInvalid), errors.Is(err, readingservice.ErrSize):
		return locales.ReadingErrorData()
	}
	return locales.ReadingErrorNetwork()
}
