//go:build !lite

package app

import (
	"context"
	"errors"
	"strings"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/pdfai"
	"dalibre/internal/readingai"
	"dalibre/internal/readingservice"
	"dalibre/internal/settings"
)

// The two consumers may reference one saved connection, never each other.
// Bind a reference to its tested endpoint. A changed service must not receive
// requests that were approved for another host or path.
func pdfServiceRoot(p settings.PDFAI) string {
	if p.UseAssistant {
		return ""
	}
	cfg, err := pdfai.Prepare(p.BaseURL, p.Model)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(cfg.Endpoint, "/chat/completions")
}

func matchesPDFService(d settings.ReadingService, p settings.PDFAI) bool {
	ep, err := readingservice.New(pdfServiceRoot(p), d.Local)
	return err == nil && d.Endpoint == ep.Root() && d.RequiresSecret == (p.KeyID != "")
}

func (a *App) canShareAssistant() bool {
	d := a.settings.Assistant
	return d.Enabled && !d.UsePDFAPI && !a.readers.ai.session.Enabled
}

func isModelUnavailable(err error) bool {
	return errors.Is(err, readingai.ErrModel)
}

func assistantError(err error) string {
	switch {
	case errors.Is(err, errSharedPDFKey):
		return locales.AiPDFKeyMissing()
	case isModelUnavailable(err):
		return locales.ReadingErrorModel()
	case errors.Is(err, readingai.ErrInput):
		return locales.ReadingLimits()
	default:
		return readingError(err)
	}
}

func (s serviceAccess) checkModel(ctx context.Context) error {
	ep, key, err := s.credentials()
	if err != nil {
		return err
	}
	client, err := readingai.New(ep, key, s.config.Model)
	if err != nil {
		return err
	}
	return client.Check(ctx)
}

// Snapshot both the endpoint and credential source on the UI thread. Image
// tests and actual conversions must use the exact same credential resolution.
type pdfAccess struct {
	saved  settings.PDFAI
	store  secretStore
	reader serviceAccess
}

func (a *App) pdfAccess() pdfAccess {
	s := pdfAccess{saved: a.settings.PDFAI, store: a.secrets}
	if s.saved.UseAssistant && a.canShareAssistant() {
		s.reader = a.access(sectionAI)
	}
	return s
}

func (s pdfAccess) config() (pdfai.Config, error) {
	if s.saved.UseAssistant {
		d := s.reader.config
		if !d.Enabled || d.UsePDFAPI || d.Endpoint != s.saved.BaseURL || s.saved.KeyID != "" {
			return pdfai.Config{}, pdfai.ErrEndpoint
		}
	}
	return pdfai.Prepare(s.saved.BaseURL, s.saved.Model)
}

func (s pdfAccess) key() (string, error) {
	if !s.saved.UseAssistant {
		return pdfAIKey(s.store, s.saved.KeyID)
	}
	if _, err := s.config(); err != nil {
		return "", err
	}
	_, key, err := s.reader.credentials()
	if err != nil || pdfai.ValidateKey(key) != nil {
		return "", errors.New(locales.PdfAIKeyStoreError())
	}
	return key, nil
}

func (a *App) refreshPDFWorkspace() {
	if s := a.conversion; s != nil && s.form.open && !s.running && s.form.selectedSource() == "PDF" && s.form.pdfAI {
		a.refreshConversionWorkspace(s)
	}
}
