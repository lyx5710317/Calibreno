//go:build !lite

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/bookconvert"
	"dalibre/internal/pdfai"
	"dalibre/internal/settings"
)

func TestPDFAISettingsKeepKeyScopedToEndpoint(t *testing.T) {
	const secret = "mock-pdf-service-key"
	path := filepath.Join(t.TempDir(), "settings.json")
	store := memorySecrets{}
	syncCall := func(fn func()) { fn() }
	a := &App{settings: settings.Load(path), secrets: store, run: syncCall, post: syncCall}
	a.pdfAIEdit = pdfAIEdit{baseURL: "https://first.example/v1", model: "scan-ocr", key: secret}
	a.savePDFAI(false)
	if a.pdfAIEdit.busy || a.pdfAIEdit.failed || a.pdfAIEdit.key != "" {
		t.Fatal("saving failed or left the API key in the edit field")
	}
	saved := a.settings.PDFAI
	credential := pdfAISecretPrefix + saved.KeyID
	if saved.KeyID == "" || len(store) != 1 || store[credential] != secret {
		t.Fatal("the settings did not save a reference to the credential-store key")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), secret) || settings.Load(path).PDFAI != saved {
		t.Fatal("the persisted settings must contain the service configuration and only a reference to the credential")
	}

	a.pdfAIEdit.baseURL = "https://first.example/v1/chat/completions/"
	a.pdfAIEdit.model = "updated-ocr"
	a.savePDFAI(false)
	if current := settings.Load(path).PDFAI; a.pdfAIEdit.failed || current.Model != "updated-ocr" || current.KeyID != saved.KeyID || store[credential] != secret {
		t.Fatal("editing a model on the same endpoint should preserve the saved key")
	}

	a.pdfAIEdit.baseURL = "https://second.example/v1"
	a.savePDFAI(false)
	current := settings.Load(path).PDFAI
	key, err := pdfAIKey(store, current.KeyID)
	if a.pdfAIEdit.failed || current.BaseURL != "https://second.example/v1" || current.KeyID != "" || len(store) != 0 || key != "" || err != nil {
		t.Fatal("switching to a different endpoint retained or reused the previous endpoint's credential")
	}
}

func TestPDFAIConversionCheckpointUsesRecognitionProfile(t *testing.T) {
	home := t.TempDir()
	source := filepath.Join(home, "sample.pdf")
	if err := os.WriteFile(source, []byte("%PDF-1.7"), 0o600); err != nil {
		t.Fatal(err)
	}
	profile, err := pdfai.Prepare("https://example.test/v1", "scan-ocr")
	if err != nil {
		t.Fatal(err)
	}
	workspace := func(req bookconvert.Request) string {
		t.Helper()
		path, err := conversionRequestWorkspace(home, source, req)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	local := bookconvert.Request{SourceLayout: "horizontal", PDFLanguage: "auto"}
	legacy, err := conversionWorkspace(home, source)
	if err != nil || workspace(local) != legacy || workspace(bookconvert.Request{}) != legacy {
		t.Fatalf("default settings no longer locate existing checkpoints: %q, %v", legacy, err)
	}
	ai := local
	ai.PDFAI = &profile
	recognition := workspace(ai)
	seen := map[string]string{workspace(local): "local"}
	cases := []struct {
		name   string
		change func(*bookconvert.Request)
	}{
		{"AI", func(*bookconvert.Request) {}},
		{"local layout", func(r *bookconvert.Request) { r.PDFAI = nil; r.SourceLayout = "vertical-rtl" }},
		{"local language", func(r *bookconvert.Request) { r.PDFAI = nil; r.PDFLanguage = "ja" }},
		{"local force OCR", func(r *bookconvert.Request) { r.PDFAI = nil; r.OCR = true }},
		{"model", func(r *bookconvert.Request) { r.PDFAI.Model = "different-ocr" }},
		{"endpoint", func(r *bookconvert.Request) { r.PDFAI.Endpoint = "https://another.test/v1/chat/completions" }},
		{"layout", func(r *bookconvert.Request) { r.SourceLayout = "vertical-rtl" }},
		{"language", func(r *bookconvert.Request) { r.PDFLanguage = "ja" }},
		{"force OCR", func(r *bookconvert.Request) { r.OCR = true }},
	}
	for _, tc := range cases {
		req, cfg := ai, profile
		req.PDFAI = &cfg
		tc.change(&req)
		path := workspace(req)
		if previous, ok := seen[path]; ok {
			t.Fatalf("%s and %s recognition share a checkpoint directory", tc.name, previous)
		}
		seen[path] = tc.name
	}

	ai.Pages = []int{2, 3}
	ai.PDFAIKey = "rotated-key"
	if workspace(ai) != recognition {
		t.Fatal("preview selections and credential rotations should reuse the same recognition checkpoints")
	}
	ai.Pages = nil
	ai.Output = filepath.Join(home, "export.md")
	if workspace(ai) != recognition {
		t.Fatal("a full export should reuse page-level recognition checkpoints")
	}
}

func TestPDFConversionDialogRequiresCustomAISetup(t *testing.T) {
	state := conversionDialogState{open: true, title: "Sample PDF", sources: []string{"PDF"}, pages: "1", pdfAI: true}
	var submissions, previews, configure int
	callbacks := conversionDialogCallbacks{
		targets: bookconvert.OutputFormats,
		submit:  func() { submissions++ }, preview: func() { previews++ }, configureAI: func() { configure++ },
	}
	tt := ui.NewTester(func(c *ui.Context) { conversionDialog(c, &state, callbacks) }, 1050, 700)
	tt.Frame()
	if err := tt.Click(locales.ConversionPdfAIConfigure()); err != nil || configure != 1 {
		t.Fatalf("the setup link was not available, clicks = %d, error = %v", configure, err)
	}
	_ = tt.Click(locales.ConversionPreviewPages())
	_ = tt.Click(locales.ConversionSubmit())
	if previews != 0 || submissions != 0 {
		t.Fatal("the dialog started a custom AI job before configuration")
	}

	callbacks.pdfAIModel = "scan-ocr"
	callbacks.pdfAISaving = true
	tt.Frame()
	if !tt.HasText(locales.ConversionPdfAIModel(callbacks.pdfAIModel)) || !tt.HasText(locales.ConversionPdfAIUpload()) {
		t.Fatal("the configured model and image transfer notice were not shown")
	}
	_ = tt.Click(locales.ConversionPreviewPages())
	_ = tt.Click(locales.ConversionSubmit())
	if previews != 0 || submissions != 0 {
		t.Fatal("the dialog started a custom AI job while configuration was being saved")
	}
	callbacks.pdfAISaving = false
	tt.Frame()
	if err := tt.Click(locales.ConversionPreviewPages()); err != nil || previews != 1 {
		t.Fatalf("preview was not available after configuration, clicks = %d, error = %v", previews, err)
	}
}
