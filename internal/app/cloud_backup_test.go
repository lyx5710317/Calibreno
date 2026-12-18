package app

import (
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/bookbackup"
	"dalibre/internal/settings"
)

func TestCloudBackupFlow(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	var mu sync.Mutex
	files := map[string]string{}
	server := readingDavServer(t, &mu, files)
	defer server.Close()
	a := newTestApp(t)
	a.chosen.Add(bookID(t, a, "Dune"))
	e := &a.readers.dav
	e.session = settings.ReadingService{Enabled: true, Local: true, Account: "user", Endpoint: server.URL + "/books/", Space: "个人书库"}
	e.sessionSecret = "secret"
	var recovery string
	previous := copyRecoveryKey
	copyRecoveryKey = func(s string) error { recovery = s; return nil }
	defer func() { copyRecoveryKey = previous }()
	tt := ui.NewTester(a.View, 1280, 820)
	tt.SetLocale("zh-Hans")
	a.openSettings(sectionDAV)
	tt.Frame()
	if !tt.HasText(locales.CloudSelection(a.lib.Root, 1)) {
		t.Fatal("backup selection is not identified")
	}
	shot(t, tt, "cloud-settings")
	clickBatch(t, tt, locales.CloudBackup())
	tt.Frame()
	if a.cloud == nil || len(a.cloud.plan) == 0 {
		t.Fatal(tt.Texts())
	}
	tt.Key(0, ui.KeyDelete)
	tt.Frame()
	if !a.anyDialog() || a.deleteOpen || a.cloud == nil {
		t.Fatal("library shortcut escaped backup dialog")
	}
	id := a.cloud.plan[0].UUID
	mu.Lock()
	if len(files) > 0 {
		t.Error("network upload before confirmation")
	}
	mu.Unlock()
	clickBatch(t, tt, locales.CloudGenerate())
	clickBatch(t, tt, locales.CloudCopy())
	if recovery == "" || recovery != a.cloud.key || a.cloud.saved {
		t.Fatal("key not copied or already confirmed")
	}
	clickBatch(t, tt, locales.CloudSaved())
	shot(t, tt, "cloud-upload")
	clickBatch(t, tt, locales.CloudUpload())
	tt.Frame()
	if !tt.HasText(locales.CloudUploaded()) || a.cloud.key != "" {
		t.Fatal(tt.Texts())
	}
	clickBatch(t, tt, locales.CommonDone())
	if a.cloud != nil {
		t.Fatal("left dialog open")
	}
	mu.Lock()
	for name, content := range files {
		if strings.Contains(name, "pending-") || strings.Contains(content, recovery) || strings.Contains(content, id) {
			t.Error("unexpected remote data")
		}
	}
	mu.Unlock()
	a.createLibrary(t.TempDir())
	if len(a.books) != 0 {
		t.Fatal("need empty target library")
	}
	a.openSettings(sectionDAV)
	tt.SetDark(true)
	tt.Frame()
	clickBatch(t, tt, locales.CloudRestore())
	tt.Frame()
	if a.cloud == nil || !a.cloud.current().Encrypted {
		t.Fatal(tt.Texts())
	}
	a.cloud.key = bookbackup.NewKey()
	tt.Frame()
	clickBatch(t, tt, locales.CloudPreview())
	tt.Frame()
	if !tt.HasText(locales.CloudBadKey()) || a.cloud.preview != nil {
		t.Fatal(tt.Texts())
	}
	a.cloud.key = recovery
	tt.Frame()
	clickBatch(t, tt, locales.CloudPreview())
	tt.Frame()
	if a.cloud.preview == nil || len(a.cloud.preview.Selected()) != 1 || a.cloud.key != "" {
		t.Fatal(tt.Texts())
	}
	shot(t, tt, "cloud-restore")
	clickBatch(t, tt, locales.CloudImport())
	tt.Frame()
	if !tt.HasText(locales.CloudRestored()) || len(a.books) != 1 || a.books[0].UUID != id || a.batch.active == nil {
		t.Fatal(tt.Texts())
	}
	clickBatch(t, tt, locales.CommonDone())
	a.openCloud(nil, true)
	a.cloud.key = recovery
	a.runCloud(cloudPreview)
	tt.Frame()
	if a.cloud.preview == nil || len(a.cloud.preview.Selected()) != 0 {
		t.Fatal("restoring twice would duplicate the book")
	}
	shot(t, tt, "cloud-match")
}
