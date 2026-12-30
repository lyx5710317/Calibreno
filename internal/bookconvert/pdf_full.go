//go:build !lite

package bookconvert

import (
	"dalibre/internal/pdfai"
	"errors"
)

type PDFAIConfig = pdfai.Config

func (r Request) validatePDFService() error {
	if r.PDFAI != nil {
		if conf, err := pdfai.Prepare(r.PDFAI.Endpoint, r.PDFAI.Model); err != nil || conf != *r.PDFAI {
			return errors.New("invalid custom API configuration")
		}
		if err := pdfai.ValidateKey(r.PDFAIKey); err != nil {
			return err
		}
	}
	return nil
}
