//go:build lite

package bookconvert

import "errors"

// Retain the wire shape so an unsupported request fails instead of silently
// falling back to another recognition method.
type PDFAIConfig struct {
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
}

func (r Request) validatePDFService() error {
	if r.PDFAI != nil || r.PDFAIKey != "" {
		return errors.New("PDF AI is unavailable in Calibreno Lite")
	}
	return nil
}
