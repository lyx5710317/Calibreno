package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/calibre"
	"dalibre/internal/device"
	"dalibre/internal/device/kindle"
)

func TestClippingsPreview(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	a := newTestApp(t)
	a.clipDir = filepath.Join(t.TempDir(), "clippings")
	root := t.TempDir()
	dir := filepath.Join(root, "documents")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data := "Dune (Frank Herbert)\n- 您在位置 #42-44 的标注 | 添加于 2026年12月17日 星期四 10:00\n\n读到这里，先记下一个问题。\n==========\nDune (Frank Herbert)\n- Your Note on page 4 | Location 72 | Added on Monday\n\nA second thought.\n==========\n未识别的原始记录"
	filename := filepath.Join(dir, "My Clippings.txt")
	if err := os.WriteFile(filename, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	st := noDrive{device.NewVolume(root, "", "Kindle", device.USBInfo{Protocol: "mtp", Vendor: kindle.VendorID, Name: "Amazon Kindle"})}
	w := &device.Watcher{Sources: []device.Source{fixedSource{st}}, Drivers: a.deviceDrivers()}
	a.dev = &devicesState{watcher: w, failed: map[string]bool{}}
	w.Scan(t.Context())
	a.devicesChanged()
	a.openTransferSettings(transferKindle)
	tt := ui.NewTester(a.View, 1340, 850)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	clickBatch(t, tt, locales.ClipsDevice("Kindle (MTP)"))
	tt.Frame()
	d := a.clips
	if d == nil || d.failed || d.preview.Count != 3 || d.preview.Unknown != 1 || d.links[0] != bookID(t, a, "Dune") || d.links[1] != 0 {
		t.Fatal(tt.Texts())
	}
	var ambiguous clipDialog
	ambiguous.load(d.preview, []*calibre.Book{a.byID[d.links[0]], a.byID[d.links[0]]})
	if ambiguous.links[0] != 0 {
		t.Fatal("ambiguous title linked automatically")
	}
	shot(t, tt, "kindle-clips")
	clickBatch(t, tt, locales.ClipsNext())
	tt.Frame()
	if !tt.HasText("A second thought.") {
		t.Fatal(tt.Texts())
	}
	if _, err := os.Stat(a.clipDir); !os.IsNotExist(err) {
		t.Fatal("preview created an archive")
	}
	clickBatch(t, tt, locales.ClipsStore())
	tt.Frame()
	if !tt.HasText(locales.ClipsStored("3")) {
		t.Fatal(tt.Texts())
	}
	clickBatch(t, tt, locales.ClipsStore())
	tt.Frame()
	if !tt.HasText(locales.ClipsStored("0")) {
		t.Fatal(tt.Texts())
	}
	clickBatch(t, tt, locales.ClipsOpenSaved())
	tt.Frame()
	d = a.clips
	if !d.archive || d.at != 1 || d.current().Text != "A second thought." {
		t.Fatal("lost selection when opening archive")
	}
	clickBatch(t, tt, locales.ClipsEdit())
	tt.Frame()
	in, ok := tt.AccessByRole(ui.RoleTextField, locales.ClipsDraft())
	if !ok {
		t.Fatal("missing editor", tt.Texts())
	}
	tt.ClickAt(in.Bounds.X+in.Bounds.W/2, in.Bounds.Y+in.Bounds.H/2)
	tt.Type("我的想法")
	tt.Frame()
	if !strings.Contains(d.draft, "我的想法") {
		t.Fatal("edit not applied", d.draft)
	}
	shot(t, tt, "kindle-clip-edit")
	clickBatch(t, tt, locales.CommonCancel())
	tt.Frame()
	if !d.discard {
		t.Fatal("draft discarded without confirmation")
	}
	clickBatch(t, tt, locales.ClipsContinue())
	tt.Frame()
	clickBatch(t, tt, locales.CommonSave())
	tt.Frame()
	if d.editing || !tt.HasText(locales.ClipsEditedSaved()) || !tt.HasText("我的想法") {
		t.Fatal(tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	clickBatch(t, tt, locales.ClipsArchive())
	tt.Frame()
	d = a.clips
	if d == nil || !d.archive || d.failed || d.preview.Count != 3 || d.links[0] != bookID(t, a, "Dune") {
		t.Fatal(tt.Texts())
	}
	clickBatch(t, tt, locales.ClipsNext())
	tt.Frame()
	if !tt.HasText("我的想法") || !tt.HasText(locales.ClipsEdited()) {
		t.Fatal("saved edit not visible")
	}
	shot(t, tt, "kindle-archive")
	clickBatch(t, tt, locales.ClipsEdit())
	tt.Frame()
	clickBatch(t, tt, locales.ClipsRestore())
	tt.Frame()
	clickBatch(t, tt, locales.CommonSave())
	tt.Frame()
	if d.current().Local != "" || d.current().CurrentText() != "A second thought." {
		t.Fatal("restore failed")
	}
	clickBatch(t, tt, locales.ClipsPrev())
	tt.Frame()
	d.links[1] = bookID(t, a, "Dune")
	d.edited[d.preview.Groups[1].Source] = true
	tt.SetDark(true)
	tt.SetScale(1.25)
	tt.Frame()
	shot(t, tt, "kindle-archive-dark")
	clickBatch(t, tt, locales.ClipsSaveLinks())
	tt.Frame()
	if !tt.HasText(locales.ClipsLinksSaved()) {
		t.Fatal("book link save failed")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	clickBatch(t, tt, locales.ClipsDevice("Kindle (MTP)"))
	tt.Frame()
	if a.clips == nil || a.clips.links[1] != bookID(t, a, "Dune") {
		t.Fatal("manual association lost")
	}
	clickBatch(t, tt, locales.DeviceShowInLibrary())
	if a.clips != nil || a.settingsOpen || a.curID != bookID(t, a, "Dune") {
		t.Fatal("preview leaked after close")
	}
	if b, err := os.ReadFile(filename); err != nil || string(b) != data {
		t.Fatal("source was modified")
	}
}

func TestClippingsArchiveEmptyAndUnavailable(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	a := newTestApp(t)
	a.clipDir = filepath.Join(t.TempDir(), "archive")
	a.openTransferSettings(transferKindle)
	tt := ui.NewTester(a.View, 1120, 720)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	clickBatch(t, tt, locales.ClipsArchive())
	tt.Frame()
	if _, canSave := tt.AccessByRole(ui.RoleButton, locales.ClipsStore()); !tt.HasText(locales.ClipsEmpty()) || canSave {
		t.Fatal("empty archive", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if err := os.WriteFile(a.clipDir, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	clickBatch(t, tt, locales.ClipsArchive())
	tt.Frame()
	if !tt.HasText(locales.ClipsArchiveError()) {
		t.Fatal("unavailable archive", tt.Texts())
	}
}
