package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/device/mtp"
	"dalibre/internal/edition"
	"dalibre/internal/settings"
)

func TestDiagnosticsFlow(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	a := newTestApp(t)
	creds := memorySecrets{"existing": "original-value"}
	a.secrets = creds
	dir := t.TempDir()
	for _, name := range []string{"engine/main.js", "electron/electron.exe", "kindle-runtime/mobitool.exe", "pdf-ocr/pdf-ocr.exe", "pdf-ocr/_internal/test"} {
		filename := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a.conversionEngine.Directory = dir
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.Path != "/v1/models" {
			t.Error("unexpected network request")
		}
		fmt.Fprint(w, `{"data":[{"id":"private-model"}]}`)
	}))
	defer server.Close()
	var mu sync.Mutex
	files := map[string]string{}
	dav := readingDavServer(t, &mu, files)
	defer dav.Close()
	a.readers.ai.session = settings.ReadingService{Enabled: true, Endpoint: server.URL + "/v1", Local: true, Model: "private-model"}
	a.readers.ai.sessionSecret = "private-key"
	a.readers.dav.session = settings.ReadingService{Enabled: true, Endpoint: dav.URL + "/books/", Account: "user", Local: true, Space: "private-space"}
	a.readers.dav.sessionSecret = "secret"
	a.openSettings(sectionDiagnostics)
	tt := ui.NewTester(a.View, 1320, 840)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	clickBatch(t, tt, locales.DiagRun())
	tt.Frame()
	d := &a.diagnostics
	if calls.Load() != 0 || d.results[checkDAV].state != notChecked || d.results[checkCredentials].state != passed || len(creds) != 1 || creds["existing"] != "original-value" || d.results[checkLibrary].state != passed {
		t.Fatal(d.results)
	}
	if leftovers, _ := filepath.Glob(filepath.Join(a.lib.Root, ".calibreno-check-*")); len(leftovers) > 0 {
		t.Fatal(leftovers)
	}
	if !edition.Lite {
		clickBatch(t, tt, locales.DiagTestAi())
	}
	clickBatch(t, tt, locales.DiagTestDav())
	tt.Frame()
	if edition.Lite {
		if calls.Load() != 0 || d.results[checkAI].state != notChecked || d.results[checkDAV].state != passed {
			t.Fatal("unexpected lite checks", d.results)
		}
	} else if calls.Load() != 1 || d.results[checkAI].state != passed || d.results[checkDAV].state != passed {
		t.Fatal(d.results)
	}
	mu.Lock()
	if len(files) != 0 {
		t.Error("temporary DAV probe left behind")
	}
	mu.Unlock()
	shot(t, tt, "diagnostics")
	clickBatch(t, tt, locales.DiagReport())
	tt.SetDark(true)
	tt.Frame()
	if !d.preview || !tt.HasText(locales.DiagPrivacy()) {
		t.Fatal(tt.Texts())
	}
	shot(t, tt, "diagnostics-report")
	report := d.report()
	for _, str := range []string{server.URL, dav.URL, a.lib.Root, dir, "private-model", "private-key", "original-value", "private-space", "secret", "Dune", "Frank Herbert"} {
		if strings.Contains(report, str) {
			t.Fatal("sensitive content exported")
		}
	}
	name := filepath.Join(t.TempDir(), "report")
	if err := saveDiagnosticReport(name, report); err != nil {
		t.Fatal(err)
	}
	if err := saveDiagnosticReport(name, "other"); err == nil {
		t.Fatal("replaced an existing report")
	}
	got, err := os.ReadFile(name + ".txt")
	if err != nil || string(got) != report {
		t.Fatal(err)
	}
	if edition.Lite {
		a.readers.dav.session.Space = "other"
	} else {
		a.readers.ai.session.Model = "other"
	}
	if a.currentChecks().results[checkAI].state != notChecked || d.preview {
		t.Fatal("stale result")
	}
}

func TestDiagnosticsStateAndCancellation(t *testing.T) {
	for s, want := range map[mtp.Status]outcome{
		{}: notChecked, {Checked: true, Failed: true}: attention, {Checked: true}: absent, {Checked: true, Connected: 1}: locked, {Checked: true, Connected: 1, Readable: 1}: passed,
	} {
		if got := portableResult(s); got != want {
			t.Fatal(got)
		}
	}
	if writableLibrary(t.TempDir()) || checkKeyStore(nil) {
		t.Fatal("false positive")
	}
	a := newTestApp(t)
	var worker func()
	a.run = func(job func()) { worker = job }
	a.openSettings(sectionDiagnostics)
	a.localChecks()
	a.openSettings(sectionLibrary)
	worker()
	if a.diagnostics.cancel != nil || a.diagnostics.results[checkLibrary].state != notChecked {
		t.Fatal("late check applied")
	}
}
