package app

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/pdfai"
	"dalibre/internal/settings"
)

const pdfAISecretPrefix = "pdf-ai:"

type pdfAIEdit struct {
	baseURL, model, key  string
	independentURL       string
	useAssistant         bool
	busy, saving, failed bool
	status               string
}

func (e *pdfAIEdit) changed(saved settings.PDFAI) bool {
	return e.useAssistant != saved.UseAssistant || strings.TrimSpace(e.baseURL) != saved.BaseURL || strings.TrimSpace(e.model) != saved.Model || e.key != ""
}

func (a *App) resetPDFAIEdit() {
	if !a.pdfAIEdit.busy {
		saved := a.settings.PDFAI
		a.pdfAIEdit = pdfAIEdit{baseURL: saved.BaseURL, model: saved.Model, useAssistant: saved.UseAssistant, independentURL: saved.BaseURL}
	}
}

func pdfAIKey(store secretStore, keyID string) (string, error) {
	if keyID == "" {
		return "", nil
	}
	if store != nil {
		if key, err := store.Get(pdfAISecretPrefix + keyID); err == nil && key != "" {
			return key, nil
		}
	}
	return "", errors.New(locales.PdfAIKeyStoreError())
}

func (e *pdfAIEdit) finish(message string, failed bool) {
	e.busy, e.saving, e.failed, e.status = false, false, failed, message
}

func (a *App) savePDFAI(clearKey bool) {
	ed := &a.pdfAIEdit
	if ed.busy || a.busy != "" {
		return
	}
	previous := a.settings.PDFAI
	next := previous
	key := ""
	if clearKey {
		if previous.UseAssistant {
			return
		}
		next.KeyID = ""
	} else {
		next.UseAssistant = ed.useAssistant
		if next.UseAssistant && (!a.canShareAssistant() || ed.baseURL != a.settings.Assistant.Endpoint || ed.key != "") {
			ed.finish(locales.PdfAIInvalidURL(), true)
			return
		}
		next.BaseURL = strings.TrimSpace(ed.baseURL)
		cfg, err := pdfai.Prepare(next.BaseURL, ed.model)
		if err != nil {
			ed.finish(pdfAIError(err), true)
			return
		}
		next.Model = cfg.Model
		oldConfig, _ := pdfai.Prepare(previous.BaseURL, previous.Model)
		if next.UseAssistant || cfg.Endpoint != oldConfig.Endpoint {
			next.KeyID = ""
		}
		key = strings.TrimSpace(ed.key)
		if key != "" {
			if err := pdfai.ValidateKey(key); err != nil {
				ed.finish(locales.PdfAIInvalidKey(), true)
				return
			}
			next.KeyID = rand.Text()
		}
	}
	store := a.secrets
	ed.busy, ed.saving, ed.status = true, true, ""
	a.run(func() {
		var err error
		if key != "" {
			if store == nil {
				err = errors.New(locales.PdfAIKeyStoreError())
			} else {
				err = store.Set(pdfAISecretPrefix+next.KeyID, key)
			}
		}
		a.post(func() {
			if err != nil {
				ed.finish(locales.PdfAIKeyStoreError(), true)
				return
			}
			if next.UseAssistant && (!a.canShareAssistant() || a.settings.Assistant.Endpoint != next.BaseURL) {
				ed.finish(locales.PdfAISaveError(), true)
				return
			}
			a.settings.PDFAI = next
			reader, previousAssistant := a.connection(sectionAI), a.settings.Assistant
			unlink := reader.UsePDFAPI && !matchesPDFService(reader, next)
			if unlink {
				a.settings.Assistant = settings.ReadingService{}
			}
			if a.settings.Save() != nil {
				a.settings.PDFAI = previous
				a.settings.Assistant = previousAssistant
				if key != "" {
					a.run(func() { _ = store.Delete(pdfAISecretPrefix + next.KeyID) })
				}
				ed.finish(locales.PdfAISaveError(), true)
				return
			}
			ed.baseURL, ed.model, ed.key = next.BaseURL, next.Model, ""
			if e := &a.readers.ai; unlink {
				e.resetTest()
				*e = serviceEditor{generation: e.generation}
				a.refreshReaderTools(sectionAI)
			} else if e.draft.UsePDFAPI || reader.UsePDFAPI {
				e.resetTest()
				if e.draft.UsePDFAPI {
					e.draft.Endpoint = pdfServiceRoot(next)
				}
				if reader.UsePDFAPI && previous.KeyID != next.KeyID {
					a.refreshReaderTools(sectionAI)
				}
			}
			if clearKey {
				ed.finish(locales.PdfAICleared(), false)
			} else {
				ed.finish(locales.PdfAISaved(), false)
			}
			if previous.KeyID != "" && previous.KeyID != next.KeyID && store != nil {
				a.run(func() {
					if err := store.Delete(pdfAISecretPrefix + previous.KeyID); err != nil {
						a.post(func() { a.toastError(errors.New(locales.PdfAICleanupError())) })
					}
				})
			}
			a.refreshPDFWorkspace()
		})
	})
}

func (a *App) testPDFAI() {
	ed := &a.pdfAIEdit
	saved := a.settings.PDFAI
	if ed.busy || ed.changed(saved) {
		return
	}
	access := a.pdfAccess()
	cfg, err := access.config()
	if err != nil {
		ed.finish(pdfAIError(err), true)
		return
	}
	ed.busy, ed.status = true, ""
	a.run(func() {
		key, err := access.key()
		message := locales.PdfAIKeyStoreError()
		if err == nil {
			err = cfg.Test(context.Background(), key)
			message = pdfAIError(err)
		}
		a.post(func() { ed.finish(message, err != nil) })
	})
}

func pdfAIError(err error) string {
	switch {
	case err == nil:
		return locales.PdfAITestSuccess()
	case errors.Is(err, pdfai.ErrEndpoint):
		return locales.PdfAIInvalidURL()
	case errors.Is(err, pdfai.ErrModel):
		return locales.PdfAIInvalidModel()
	case errors.Is(err, pdfai.ErrKey):
		return locales.PdfAIInvalidKey()
	case errors.Is(err, pdfai.ErrUnauthorized):
		return locales.PdfAIUnauthorized()
	case errors.Is(err, pdfai.ErrRateLimited):
		return locales.PdfAIRateLimited()
	case errors.Is(err, pdfai.ErrImageUnsupported):
		return locales.PdfAIImageUnsupported()
	case errors.Is(err, pdfai.ErrInvalidResponse):
		return locales.PdfAIInvalidResponse()
	case errors.Is(err, pdfai.ErrTimeout):
		return locales.PdfAITimeout()
	default:
		return locales.PdfAIConnectionFailed()
	}
}
