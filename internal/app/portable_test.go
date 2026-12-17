package app

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/device"
	"dalibre/internal/device/kindle"
)

type noDrive struct{ *device.Volume }

func (noDrive) LocalPath(string) string { return "" }

type portableTarget struct{ noDrive }

func (portableTarget) SupportsTransfer() bool { return true }
func (portableTarget) CanRemove(string) bool  { return false }
func (portableTarget) PutBook(context.Context, string, string) (int64, error) {
	return 0, os.ErrPermission
}
func (portableTarget) RemoveVerified(context.Context, string, string) error { return os.ErrPermission }

type cachedReader struct {
	device.Device
	info device.Info
}

func (d cachedReader) Info() device.Info { return d.info }

func TestPortableKindleOptIn(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	a := newTestApp(t)
	root := t.TempDir()
	a.kindleBackupDir = filepath.Join(t.TempDir(), "kindle-backups")
	a.clipDir = t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "documents"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "documents", "已有.txt"), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	st := portableTarget{noDrive{device.NewVolume(root, "", "Kindle", device.USBInfo{Protocol: "mtp", Vendor: kindle.VendorID, Name: "Amazon Kindle"})}}
	w := &device.Watcher{Sources: []device.Source{fixedSource{st}}, Drivers: a.deviceDrivers()}
	a.dev = &devicesState{watcher: w, failed: map[string]bool{}}
	w.Scan(t.Context())
	a.devicesChanged()
	d := a.devices()[0]
	a.openDevice(d)
	a.openTransferSettings(transferKindle)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !d.Info().ReadOnly {
		t.Fatal("initial state")
	}
	clickBatch(t, tt, locales.MtpEnable())
	tt.Frame()
	if d.Info().ReadOnly || a.deviceView().info.ReadOnly || len(d.Formats()) == 0 {
		t.Fatal("send switch did not update", tt.Texts())
	}
	shot(t, tt, "kindle-mtp-transfer")
	tt.SetDark(true)
	tt.SetScale(1.5)
	tt.Frame()
	shot(t, tt, "kindle-mtp-transfer-dark")
	a.askRemoveFrom(d, []string{"documents/已有.txt"}, "已有")
	if a.dev.remove.open {
		t.Fatal("original was removable")
	}
	previous := cachedReader{d, d.Info()}
	clickBatch(t, tt, locales.MtpEnable())
	tt.Frame()
	if !d.Info().ReadOnly || !a.deviceView().info.ReadOnly {
		t.Fatal("send remained enabled")
	}
	// Menu and drop callbacks can still hold a reference from a writable
	// session after this reader has reconnected in read-only mode.
	a.run = func(func()) { t.Fatal("started transfer to a read-only device") }
	a.sendToReader(previous, []int64{a.books[0].ID})
	a.sendFilesToReader(previous, []string{filepath.Join(root, "documents", "已有.txt")})
}

func TestPortableKindleViewAndCopy(t *testing.T) {
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	a := newTestApp(t)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "documents"), 0700); err != nil {
		t.Fatal(err)
	}
	name := "documents/远行笔记.txt"
	src := filepath.Join(root, name)
	if err := os.WriteFile(src, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	st := noDrive{device.NewVolume(root, "", "Kindle", device.USBInfo{Protocol: "mtp", Vendor: kindle.VendorID, Name: "Amazon Kindle"})}
	w := &device.Watcher{Sources: []device.Source{fixedSource{st}}, Drivers: a.deviceDrivers()}
	a.dev = &devicesState{watcher: w, failed: map[string]bool{}}
	w.Scan(t.Context())
	a.devicesChanged()
	if len(a.devices()) != 1 {
		t.Fatal(w.Errors())
	}
	d := a.devices()[0]
	a.openDevice(d)
	v := a.deviceView()
	if len(v.books) != 1 || !d.Info().ReadOnly {
		t.Fatal(d.Info())
	}
	v.curID = v.books[0].ID
	tt := ui.NewTester(a.View, 1380, 840)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if tt.HasText(locales.DeviceEject()) || tt.HasText(locales.WirelessRemoveFrom(v.info.Name)) || !tt.HasText(locales.MtpCopy()) {
		t.Fatal(tt.Texts())
	}
	shot(t, tt, "mtp-kindle")
	a.askRemoveFromReader(v, []int64{v.curID})
	a.sendToReader(d, []int64{a.books[0].ID})
	if a.dev.remove.open || a.dev.sending != nil {
		t.Fatal("read-only control bypass")
	}
	if _, _, err := readerFile(t.Context(), st, name, 7); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("accepted truncated file", err)
	}
	if _, _, err := readerFile(t.Context(), st, name, 5); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("accepted changed file", err)
	}
	n := len(a.books)
	clickBatch(t, tt, locales.DeviceAddToLibrary())
	if len(a.books) != n+1 {
		t.Fatal("did not import", tt.Texts())
	}
	a.addReaderBooksToLibrary(v, []int64{v.curID})
	if len(a.books) != n+1 || len(v.inLib) != 1 {
		t.Fatal("duplicate after second copy")
	}
	if data, err := os.ReadFile(src); err != nil || string(data) != "sample" {
		t.Fatal("changed original", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatal("created device cache", entries)
	}
	clickBatch(t, tt, locales.CatalogRefresh())
	if a.dev.busy != "" || len(v.books) != 1 {
		t.Fatal("refresh failed")
	}
}
