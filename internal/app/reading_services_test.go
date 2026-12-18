package app

import (
	"context"
	"fmt"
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
	"dalibre/internal/calibre"
	"dalibre/internal/readerhost"
	"dalibre/internal/readingservice"
	"dalibre/internal/settings"
)

func serviceReader(t *testing.T, a *App) *bookReader {
	t.Helper()
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	store := a.readers.store
	s, err := readerhost.Open(t.Context(), readerhost.Source{Library: "library", BookID: 9, Format: "EPUB", Path: writeTemp(t, "reading.epub", "test-book")}, nil, store)
	if err != nil {
		t.Fatal(err)
	}
	r := &bookReader{a: a, book: &calibre.Book{Title: "阅读样书", UUID: "book-uuid"}, session: s, format: "EPUB", commands: make(chan string, 4),
		state: readerViewState{Status: readerReady, FontSize: 100, PageMode: "single", Progress: new(0.32)},
		evaluate: func(ctx context.Context, script string) (any, error) {
			switch script {
			case "globalThis.calibrenoReader?.passage(false,0)":
				return `{"chapter":"第一章","text":"银行行长在看书。","locator":"epubcfi(/6/2)","part":0,"parts":1}`, nil
			case "globalThis.calibrenoReader?.checkpoint()":
				return true, nil
			}
			return nil, fmt.Errorf("unexpected reader call")
		}}
	a.readers.windows[r.key] = r
	t.Cleanup(func() { r.onClosed(); a.ShutdownReader() })
	return r
}

func TestReadingAssistantFlow(t *testing.T) {
	var checks, sends atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer secret-token" {
			t.Error("missing or wrong key")
		}
		data, _ := io.ReadAll(req.Body)
		switch req.URL.Path {
		case "/v1/models":
			checks.Add(1)
			if req.Method != "GET" || len(data) > 0 {
				t.Error("text before confirmation")
			}
			io.WriteString(w, `{"data":[{"id":"reader"}]}`)
		case "/v1/chat/completions":
			sends.Add(1)
			if !strings.Contains(string(data), "银行行长") || !strings.Contains(string(data), "这里的两个行怎么读") || strings.Contains(string(data), "在看书") || strings.Contains(string(data), "epubcfi") || strings.Contains(string(data), "第一章") {
				t.Error("sent more than reviewed")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: "+`{"choices":[{"delta":{"content":"这里的行读 háng。[1]"}}]}`+"\n\ndata: [DONE]\n\n")
		default:
			t.Error("unexpected request")
		}
	}))
	defer srv.Close()
	a := newTestApp(t)
	r := serviceReader(t, a)
	a.secrets = memorySecrets{}
	file := filepath.Join(t.TempDir(), "settings.json")
	a.settings = settings.Load(file)
	e := &a.readers.ai
	e.draft = settings.ReadingService{Endpoint: srv.URL + "/v1", Local: true, Model: "reader"}
	e.password = "secret-token"
	e.remember = true
	a.openSettings(sectionAI)
	tt := ui.NewTester(a.View, 1440, 900)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText(locales.ReadingTest()) || checks.Load() != 0 {
		t.Fatal("settings must be offline")
	}
	clickBatch(t, tt, locales.ReadingTest())
	if !e.verified || a.connection(sectionAI).Enabled || checks.Load() != 1 {
		t.Fatal(e.message, tt.Texts())
	}
	shot(t, tt, "assistant-settings")
	clickBatch(t, tt, locales.ReadingEnable())
	data, err := os.ReadFile(file)
	if err != nil || strings.Contains(string(data), "secret-token") || !settings.Load(file).Assistant.Enabled {
		t.Fatal("credential storage", err)
	}
	view := ui.NewTester(r.view, 1050, 750)
	view.SetLocale("zh-Hans")
	view.Frame()
	clickBatch(t, view, locales.ReadingAssistant())
	clickBatch(t, view, locales.ReadingSelection())
	if r.tools.source.Text != "银行行长在看书。" {
		t.Fatal(r.tools.message)
	}
	r.tools.source.Text = "银行行长"
	r.tools.question = "这里的两个行怎么读？"
	view.Frame()
	shot(t, view, "assistant-edit")
	clickBatch(t, view, locales.ReadingPreview())
	if r.tools.preview == nil || sends.Load() != 0 {
		t.Fatal("sent before confirmation")
	}
	// Changes to the editable draft cannot change a reviewed request.
	r.tools.source.Text, r.tools.question = "在看书", "other draft"
	view.Frame()
	if !view.HasText("银行行长") || view.HasText("other draft") {
		t.Fatal("preview read the mutable draft")
	}
	shot(t, view, "assistant-preview")
	clickBatch(t, view, locales.ReadingSend())
	if sends.Load() != 1 || !view.HasText("这里的行读 háng。[1]") {
		t.Fatal(r.tools.message, view.Texts())
	}
	clickBatch(t, view, locales.ReadingLocate()+" [1]")
	select {
	case command := <-r.commands:
		if !strings.Contains(command, "epubcfi(/6/2)") {
			t.Fatal(command)
		}
	default:
		t.Fatal("no navigation")
	}
	clickBatch(t, view, locales.ReadingAgain())
	if sends.Load() != 1 || r.tools.preview != nil {
		t.Fatal("retry bypassed preview")
	}
	job := r.startTool()
	a.disconnectReading(sectionAI)
	job.post(true, func(*readerTools) { t.Error("late callback") })
	if len(a.secrets.(memorySecrets)) != 0 || a.connection(sectionAI).Enabled || r.tools.panel != 0 {
		t.Fatal("disconnect failed")
	}
}

func TestReadingServiceCancellation(t *testing.T) {
	a := newTestApp(t)
	r := serviceReader(t, a)
	r.showContents = true
	v := ui.NewTester(r.view, 660, 460)
	v.SetLocale("zh-Hans")
	v.Frame()
	clickBatch(t, v, locales.ReadingAssistant())
	if !v.HasText(locales.ReadingConnect()) || v.HasText(locales.ReaderNoContents()) {
		t.Fatal(v.Texts())
	}
	v.Key(0, ui.KeyEscape)
	v.Frame()
	if r.tools.panel != 0 || !r.showContents {
		t.Fatal("failed to restore table of contents")
	}
	e := &a.readers.ai
	e.draft = settings.ReadingService{Local: true, Endpoint: "http://127.0.0.1:2345", Model: "reader"}
	e.password = "not-saved"
	e.verified = true
	e.remember = true
	a.enableReading(sectionAI)
	if a.settings.Assistant.Enabled || e.message == "" {
		t.Fatal("no credential store")
	}
	e.remember = false
	a.enableReading(sectionAI)
	if !a.connection(sectionAI).Enabled || a.settings.Assistant.Enabled {
		t.Fatal("session-only setting persisted")
	}
	r.toggleTools(sectionAI)
	task := r.startTool()
	r.toggleTools(sectionDAV)
	task.post(false, func(*readerTools) { t.Error("late update") })
	if task.ctx.Err() == nil {
		t.Fatal("did not cancel when switching panels")
	}
}

func TestReadingDisconnectWriteFailureKeepsAuthentication(t *testing.T) {
	a := newTestApp(t)
	// A regular file in place of the settings parent forces Save to fail.
	parent := writeTemp(t, "occupied", "file")
	a.settings = settings.Load(filepath.Join(parent, "settings.json"))
	secrets := memorySecrets{}
	a.secrets = secrets
	conf := settings.ReadingService{Enabled: true, Endpoint: "https://example.org/api", Model: "reader", RequiresSecret: true}
	a.settings.Assistant = conf
	ep, err := readingservice.New(conf.Endpoint, false)
	if err != nil {
		t.Fatal(err)
	}
	key := secretIndex(sectionAI, ep, conf.Account)
	secrets[key] = "test-secret"
	a.disconnectReading(sectionAI)
	if a.settings.Assistant != conf || secrets[key] != "test-secret" || a.readers.ai.message == "" {
		t.Fatal("failed disconnect changed the saved credentials")
	}
}
