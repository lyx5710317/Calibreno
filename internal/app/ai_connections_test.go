//go:build !lite

package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingservice"
	"dalibre/internal/settings"
)

func TestSharedAIKeepsLegacyCredentialsIndependent(t *testing.T) {
	a, view, _, path, calls := aiServiceFixture(t)
	// 0.8.7 allowed two different accounts at the very same URL.
	const legacy = `{"assistant":{"enabled":true,"endpoint":"https://example.org/v1","requiresSecret":true,"model":"text"},"pdfAI":{"baseUrl":"https://example.org/v1","model":"image","keyId":"old-pdf"}}`
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	a.settings = settings.Load(path)
	ep, err := readingservice.New(a.settings.Assistant.Endpoint, false)
	if err != nil {
		t.Fatal(err)
	}
	a.secrets = memorySecrets{secretIndex(sectionAI, ep, ""): "text-key", pdfAISecretPrefix + "old-pdf": "vision-key"}
	a.openSettings(sectionAI)
	view.Frame()
	clickBatch(t, view, locales.SettingsSectionPdfAI())
	if _, key, err := a.access(sectionAI).credentials(); err != nil || key != "text-key" {
		t.Fatal("reader key changed")
	}
	if key, err := a.pdfAccess().key(); err != nil || key != "vision-key" {
		t.Fatal("PDF key changed")
	}
	if calls.Load() != 0 || a.pdfAIEdit.useAssistant || a.settings.Assistant.UsePDFAPI {
		t.Fatal("automatic sharing on upgrade")
	}
	a.disconnectReading(sectionAI)
	if key, err := a.pdfAccess().key(); err != nil || key != "vision-key" {
		t.Fatal("lost independent PDF credential")
	}
}

func aiServiceFixture(t *testing.T) (*App, *ui.Tester, string, string, *atomic.Int32) {
	t.Helper()
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer shared-test-key" {
			t.Error("lost shared credentials")
		}
		switch r.URL.Path {
		case "/v1/models":
			if r.Method != http.MethodGet {
				t.Error("unexpected model request")
			}
			io.WriteString(w, `{"data":[{"id":"reader"}]}`)
		case "/v1/chat/completions":
			data, _ := io.ReadAll(r.Body)
			if r.Method != http.MethodPost || !strings.Contains(string(data), `"model":"vision"`) || !strings.Contains(string(data), "data:image/png;base64,") {
				t.Error("incorrect image test")
			}
			io.WriteString(w, `{"choices":[{"message":{"content":"8374"}}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	a := newTestApp(t)
	path := filepath.Join(t.TempDir(), "settings.json")
	a.settings, a.secrets = settings.Load(path), memorySecrets{}
	view := ui.NewTester(a.View, 1440, 900)
	view.SetLocale("zh-Hans")
	return a, view, server.URL + "/v1", path, &calls
}

func TestSharedPDFToReader(t *testing.T) {
	a, view, root, path, calls := aiServiceFixture(t)
	a.pdfAIEdit = pdfAIEdit{baseURL: root + "/chat/completions/", model: "vision", key: "shared-test-key"}
	a.savePDFAI(false)
	a.openSettings(sectionGeneral)
	view.Frame()
	clickBatch(t, view, locales.SettingsAIService())
	clickBatch(t, view, locales.AiUsePDF())
	if !a.readers.ai.draft.UsePDFAPI || a.readers.ai.draft.Endpoint != root || calls.Load() != 0 || view.HasText(locales.PdfAIKey()) {
		t.Fatal("sharing must be offline and not show a second key field")
	}
	e := &a.readers.ai
	e.draft.Model = "reader"
	e.remember = true
	a.probeReading(sectionAI)
	if e.verified || calls.Load() != 0 {
		t.Fatal("loopback permission was bypassed")
	}
	e.draft.Local = true
	view.Frame()
	clickBatch(t, view, locales.ReadingTest())
	if !e.verified || calls.Load() != 1 {
		t.Fatal("model check", e.message)
	}
	shot(t, view, "shared-reader")
	clickBatch(t, view, locales.ReadingEnable())
	a.settings = settings.Load(path)
	if !a.settings.Assistant.UsePDFAPI || a.settings.Assistant.Model != "reader" || a.settings.PDFAI.Model != "vision" || len(a.secrets.(memorySecrets)) != 1 {
		t.Fatal("not a single credential with independent models")
	}
	if data, err := os.ReadFile(path); err != nil || strings.Contains(string(data), "shared-test-key") {
		t.Fatal("credential persisted in settings")
	}
	if connectionCheck(t.Context(), a.access(sectionAI)) != passed || calls.Load() != 2 {
		t.Fatal("diagnostics used a different API")
	}
	clickBatch(t, view, locales.SettingsSectionPdfAI())
	a.pdfAIEdit.key = "replacement-key"
	a.savePDFAI(false)
	if _, key, err := a.access(sectionAI).credentials(); err != nil || key != "replacement-key" || len(a.secrets.(memorySecrets)) != 1 {
		t.Fatal("rotation did not propagate")
	}
	clickBatch(t, view, locales.ReadingAssistant())
	clickBatch(t, view, locales.AiUnlink())
	if a.settings.Assistant.Enabled || a.settings.PDFAI.KeyID == "" || len(a.secrets.(memorySecrets)) != 1 {
		t.Fatal("disconnecting borrower removed the source key")
	}
}

func TestReadingSessionRememberWithoutReentry(t *testing.T) {
	for _, kind := range []settingsSection{sectionAI, sectionDAV} {
		t.Run(serviceTitle(kind), func(t *testing.T) {
			a, view, root, path, calls := aiServiceFixture(t)
			e, saved := a.service(kind)
			e.session = settings.ReadingService{Enabled: true, Local: true, Endpoint: root, RequiresSecret: true, Model: "reader", Space: "space"}
			e.sessionSecret = "shared-test-key"
			a.openSettings(kind)
			view.SetDark(true)
			view.SetScale(1.25)
			view.Frame()
			a.secrets = nil
			clickBatch(t, view, locales.RememberConnection())
			if saved.Enabled || !e.session.Enabled || e.sessionSecret == "" || e.message == "" {
				t.Fatal("lost connection on key store error")
			}
			a.secrets = memorySecrets{}
			clickBatch(t, view, locales.RememberConnection())
			if !saved.Enabled || e.session.Enabled || e.sessionSecret != "" || calls.Load() != 0 {
				t.Fatal("session not promoted offline")
			}
			a.settings = settings.Load(path)
			if _, key, err := a.access(kind).credentials(); err != nil || key != "shared-test-key" {
				t.Fatal("saved credential unusable")
			}
			if a.canShareAssistant() != (kind == sectionAI) {
				t.Fatal("wrong service available for PDF")
			}
			if kind == sectionAI {
				shot(t, view, "remembered-ai")
			}
		})
	}
}

func TestSharedReaderToPDF(t *testing.T) {
	a, view, root, path, calls := aiServiceFixture(t)
	e := &a.readers.ai
	e.draft = settings.ReadingService{Endpoint: root + "/chat/completions", Model: "reader", Local: true}
	e.remember, e.password = true, "shared-test-key"
	a.probeReading(sectionAI)
	a.enableReading(sectionAI)
	a.openSettings(sectionPDFAI)
	view.Frame()
	if a.section != sectionPDFAI || !view.HasText(locales.AiUseReader()) {
		t.Fatal("conversion did not reach PDF settings", e.message)
	}
	clickBatch(t, view, locales.AiUseReader())
	a.pdfAIEdit.model = "vision"
	view.Frame()
	clickBatch(t, view, locales.PdfAISave())
	if !a.settings.PDFAI.UseAssistant || a.settings.PDFAI.KeyID != "" || calls.Load() != 1 {
		t.Fatal("unexpected credential copy or upload")
	}
	a.settings = settings.Load(path)
	clickBatch(t, view, locales.PdfAITest())
	if a.pdfAIEdit.failed || calls.Load() != 2 || len(a.secrets.(memorySecrets)) != 1 {
		t.Fatal("image test failed", a.pdfAIEdit.status)
	}
	shot(t, view, "shared-pdf")
	s := &conversionSession{form: conversionDialogState{sources: []string{"PDF"}, pdfAI: true}}
	req, err := a.conversionPDFRequest(s, "EPUB")
	if err != nil || req.PDFAI == nil || req.PDFAI.Model != "vision" || req.PDFAI.Endpoint != root+"/chat/completions" {
		t.Fatal("conversion ignored shared service", err)
	}
	if key, err := a.pdfAccess().key(); err != nil || key != "shared-test-key" {
		t.Fatal("wrong conversion credential")
	}
	s.form.pdfAI = false
	if req, err := a.conversionPDFRequest(s, "EPUB"); err != nil || req.PDFAI != nil {
		t.Fatal("local OCR opted in to AI")
	}
	clickBatch(t, view, locales.ReadingAssistant())
	clickBatch(t, view, locales.ReadingDisconnect())
	if a.settings.PDFAI != (settings.PDFAI{}) || settings.Load(path).Assistant.Enabled || len(a.secrets.(memorySecrets)) != 0 {
		t.Fatal("dependent PDF profile left behind")
	}
}

func TestSharedAIBoundary(t *testing.T) {
	a, _, root, path, _ := aiServiceFixture(t)
	a.pdfAIEdit = pdfAIEdit{baseURL: root, model: "vision", key: "shared-test-key"}
	a.savePDFAI(false)
	e := &a.readers.ai
	e.draft = settings.ReadingService{UsePDFAPI: true, Local: true, Model: "reader"}
	e.remember = true
	a.probeReading(sectionAI)
	a.enableReading(sectionAI)
	if !a.settings.Assistant.Enabled {
		t.Fatal(e.message)
	}
	prev := a.settings.PDFAI
	a.settings.PDFAI.BaseURL = "https://changed.invalid/v1"
	if _, _, err := a.access(sectionAI).credentials(); err == nil {
		t.Fatal("changed URL accepted")
	}
	a.settings.PDFAI = prev
	store := a.secrets
	a.secrets = nil
	if _, _, err := a.access(sectionAI).credentials(); err == nil {
		t.Fatal("missing key downgraded to anonymous")
	}
	a.secrets = store
	a.pdfAIEdit.baseURL = "https://different.invalid/v1"
	a.settings = settings.Load(filepath.Join(path, "bad"))
	a.settings.PDFAI = prev
	a.settings.Assistant = settings.Load(path).Assistant
	a.savePDFAI(false)
	if !a.pdfAIEdit.failed || a.settings.PDFAI != prev || !a.settings.Assistant.Enabled || len(store.(memorySecrets)) != 1 {
		t.Fatal("failed save broke existing link")
	}
	a.settings = settings.Load(path)
	a.savePDFAI(false)
	if a.settings.Assistant.Enabled || settings.Load(path).Assistant.Enabled || len(store.(memorySecrets)) != 0 {
		t.Fatal("changed endpoint retained authorization")
	}
	e.session = settings.ReadingService{Enabled: true, Local: true, Endpoint: root, Model: "reader"}
	e.sessionSecret = "session-only"
	if a.canShareAssistant() {
		t.Fatal("session credential available to persistent PDF profile")
	}
}

func TestSharedAIInvalidatesPendingProbe(t *testing.T) {
	a, _, root, _, _ := aiServiceFixture(t)
	a.pdfAIEdit = pdfAIEdit{baseURL: root, model: "vision", key: "shared-test-key"}
	a.savePDFAI(false)
	e := &a.readers.ai
	e.draft = settings.ReadingService{UsePDFAPI: true, Local: true, Model: "reader"}
	var late func()
	post := a.post
	a.post = func(f func()) { late = f }
	a.probeReading(sectionAI)
	a.post = post
	if late == nil {
		t.Fatal("model probe did not complete")
	}
	a.pdfAIEdit.baseURL = "https://changed.invalid/v1"
	a.savePDFAI(false)
	late()
	a.enableReading(sectionAI)
	if e.verified || a.connection(sectionAI).Enabled {
		t.Fatal("old probe enabled changed connection")
	}
}

func TestAIConnectionDraftSwitches(t *testing.T) {
	a, view, root, _, calls := aiServiceFixture(t)
	a.settings.PDFAI = settings.PDFAI{BaseURL: root, Model: "vision", KeyID: "missing"}
	e := &a.readers.ai
	const draftURL = "https://private.example/v1"
	e.draft = settings.ReadingService{Endpoint: draftURL, Model: "reader", Local: true}
	e.password = "unsaved"
	a.openSettings(sectionAI)
	view.Frame()
	clickBatch(t, view, locales.AiUsePDF())
	a.probeReading(sectionAI)
	if e.message != locales.AiPDFKeyMissing() || e.verified || calls.Load() != 0 {
		t.Fatal("missing PDF key did not fail locally", e.message)
	}
	clickBatch(t, view, locales.AiUsePDF())
	if e.draft.Endpoint != draftURL || e.draft.Model != "reader" || e.password != "" {
		t.Fatal("lost independent URL or retained secret")
	}
	a.settings.Assistant = settings.ReadingService{Enabled: true, Endpoint: root, Model: "reader", Local: true}
	a.openSettings(sectionPDFAI)
	ed := &a.pdfAIEdit
	ed.baseURL, ed.model, ed.key = draftURL, "image", "never-copy"
	view.Frame()
	clickBatch(t, view, locales.AiUseReader())
	clickBatch(t, view, locales.AiUseReader())
	ed.key = "draft"
	a.openSettings(sectionGeneral)
	a.openSettings(sectionPDFAI)
	view.Frame()
	if ed.baseURL != draftURL || ed.model != "image" || ed.key != "" || ed.useAssistant || calls.Load() != 0 {
		t.Fatal("PDF draft did not survive navigation safely")
	}
}

func TestAIEditSavedConnection(t *testing.T) {
	a, view, root, path, calls := aiServiceFixture(t)
	ep, err := readingservice.New(root, true)
	if err != nil {
		t.Fatal(err)
	}
	original := settings.ReadingService{Enabled: true, Endpoint: root, Model: "old", Local: true, RequiresSecret: true}
	a.settings.Assistant = original
	store := a.secrets.(memorySecrets)
	oldKey := secretIndex(sectionAI, ep, "")
	store[oldKey] = "shared-test-key"
	a.openSettings(sectionAI)
	view.Frame()
	clickBatch(t, view, locales.AiEditConnection())
	e := &a.readers.ai
	if !e.editing || e.draft.Model != "old" || e.password != "" {
		t.Fatal("edit copied credentials")
	}
	e.draft.Model = "reader"
	view.Frame()
	shot(t, view, "edit-connection")
	clickBatch(t, view, locales.ReadingTest())
	if !e.verified || a.settings.Assistant != original {
		t.Fatal("test replaced connection", e.message)
	}
	clickBatch(t, view, locales.CommonSave())
	if e.editing || settings.Load(path).Assistant.Model != "reader" || len(store) != 1 || calls.Load() != 1 {
		t.Fatal("model-only edit did not reuse original key", e.message)
	}
	clickBatch(t, view, locales.AiEditConnection())
	e.draft.Endpoint = "https://other.invalid"
	if e.reuseKey(a.settings.Assistant) {
		t.Fatal("would send old key to another address")
	}
	clickBatch(t, view, locales.CommonCancel())
	if e.editing || !a.settings.Assistant.Enabled {
		t.Fatal("cancel disabled old connection")
	}
	old := a.settings.Assistant
	store[oldKey] = "prior-secret"
	a.editAssistant()
	e.password = "shared-test-key"
	a.probeReading(sectionAI)
	if !e.verified {
		t.Fatal(e.message)
	}
	a.settings = settings.Load(filepath.Join(path, "fail"))
	a.settings.Assistant = old
	a.enableReading(sectionAI)
	if e.message == "" || !e.editing || a.settings.Assistant != old || store[oldKey] != "prior-secret" || len(store) != 1 {
		t.Fatal("failed rotation damaged saved credentials")
	}
	a.settings = settings.Load(path)
	a.enableReading(sectionAI)
	a.settings = settings.Load(path)
	if _, key, err := a.access(sectionAI).credentials(); err != nil || key != "shared-test-key" || store[oldKey] != "" || len(store) != 1 {
		t.Fatal("rotated key not usable after restart")
	}
	a.settings.PDFAI = settings.PDFAI{UseAssistant: true, BaseURL: root, Model: "vision"}
	a.editAssistant()
	e.draft.Endpoint = "https://other.invalid"
	a.probeReading(sectionAI)
	if e.message != locales.AiLinkedAddress() || e.verified || calls.Load() != 2 {
		t.Fatal("dependent PDF target silently moved")
	}
	e.cancelEdit()
	a.disconnectReading(sectionAI)
	if len(store) != 0 || a.settings.Assistant.Enabled {
		t.Fatal("rotated key left behind")
	}
}
