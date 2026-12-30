//go:build !lite

package app

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingservice"
	"dalibre/internal/settings"
)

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
	clickBatch(t, view, locales.ReadingSidebar())
	chooseReaderScope(t, view, locales.ReadingSelection())
	clickReaderPrompt(t, view, locales.ReadingExplain())
	if r.tools.source.Text != "银行行长在看书。" || !r.tools.isQuickPrompt("explain") {
		t.Fatal(r.tools.message)
	}
	r.tools.source.Text = "银行行长"
	r.tools.question = "这里的两个行怎么读？"
	view.Frame()
	shot(t, view, "assistant-edit")
	if sends.Load() != 0 {
		t.Fatal("unexpected automatic request")
	}
	clickBatch(t, view, locales.ReadingComposeSend())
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
	clickBatch(t, view, locales.ReadingAgain()+" · 1")
	if sends.Load() != 1 || r.tools.pending != nil || r.tools.question != "这里的两个行怎么读？" {
		t.Fatal("question was not restored as an editable draft")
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
	clickBatch(t, v, locales.ReadingSidebar())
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
