//go:build lite

package app

import (
	"context"
	"errors"

	"github.com/egoist/mygo/ui"

	"dalibre/internal/bookconvert"
	"dalibre/internal/readingservice"
	"dalibre/internal/settings"
)

// Shared WebDAV and conversion forms use these hooks. No hook resolves a
// provider, opens a keychain entry or constructs a remote client in Lite.
func (*App) canShareAssistant() bool                                 { return false }
func pdfServiceRoot(settings.PDFAI) string                           { return "" }
func matchesPDFService(settings.ReadingService, settings.PDFAI) bool { return false }
func isModelUnavailable(error) bool                                  { return false }
func assistantError(err error) string                                { return readingError(err) }
func (serviceAccess) checkModel(context.Context) error               { return readingservice.ErrEndpoint }
func pdfAIKey(secretStore, string) (string, error)                   { return "", errSharedPDFKey }
func (*App) refreshPDFWorkspace()                                    {}
func (*App) resetPDFAIEdit()                                         {}
func (*App) pdfAIPane(*ui.Context)                                   {}

type pdfAccess struct{}

var errNoPDFService = errors.New("PDF AI is unavailable in Calibreno Lite")

func (*App) pdfAccess() pdfAccess { return pdfAccess{} }
func (pdfAccess) config() (bookconvert.PDFAIConfig, error) {
	return bookconvert.PDFAIConfig{}, errNoPDFService
}
func (pdfAccess) key() (string, error) { return "", errNoPDFService }
