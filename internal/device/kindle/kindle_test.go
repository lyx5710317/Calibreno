package kindle

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"dalibre/internal/device"
)

func mkdirs(t *testing.T, root string, dirs ...string) {
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMatch(t *testing.T) {
	kindle := t.TempDir()
	mkdirs(t, kindle, "documents", "system")
	other := t.TempDir()
	mkdirs(t, other, "documents")
	cases := []struct {
		name  string
		root  string
		label string
		usb   device.USBInfo
		want  bool
	}{
		{"Lab126 device", kindle, "WHATEVER", device.USBInfo{Vendor: VendorID, Product: 4}, true},
		{"other vendor", kindle, "Kindle", device.USBInfo{Vendor: 0x2237}, false},
		{"unknown USB, Kindle label", kindle, "Kindle", device.USBInfo{}, true},
		{"unknown USB, other label", kindle, "USB STICK", device.USBInfo{}, false},
		{"no system folder", other, "Kindle", device.USBInfo{Vendor: VendorID}, false},
	}
	for _, c := range cases {
		if got := (Driver{}).Match(device.NewVolume(c.root, "", c.label, c.usb)); got != c.want {
			t.Errorf("%s: Match = %v, want %v", c.name, got, c.want)
		}
	}
	// Without the USB device or the label, version.txt tells.
	if err := os.WriteFile(filepath.Join(kindle, "system", "version.txt"), []byte("Kindle 5.16.2.1.1 (409747 002)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !(Driver{}).Match(device.NewVolume(kindle, "", "NO NAME", device.USBInfo{})) {
		t.Error("a volume whose version.txt says Kindle wasn't matched")
	}
}

func TestOpen(t *testing.T) {
	root := t.TempDir()
	mkdirs(t, root, "documents", "system/thumbnails", "koreader")
	os.WriteFile(filepath.Join(root, "system", "version.txt"), []byte("Kindle 5.16.2.1.1 (409747 002)\n"), 0o644)
	os.WriteFile(filepath.Join(root, "documents", "Nous - Evgueni Zamiatine.epub"), []byte("not really"), 0o644)
	d, err := Driver{}.Open(context.Background(), device.NewVolume(root, "", "Kindle", device.USBInfo{Vendor: VendorID, Name: "Amazon Kindle"}))
	if err != nil {
		t.Fatal(err)
	}
	info := d.Info()
	if info.Kind != "kindle" || info.Firmware != "5.16.2.1.1" || info.Model != "Amazon Kindle" || info.ID == "" {
		t.Errorf("Info = %+v", info)
	}
	// KOReader is there, so EPUB is read, after the Kindle's own formats.
	if f := d.Formats(); f[0] != "AZW3" || !slices.Contains(f, "EPUB") {
		t.Errorf("Formats = %v", f)
	}
	if len(d.Books()) != 1 {
		t.Errorf("Books = %v", d.Books())
	}
}

func TestDeleteLastFormatBacksUpReadingData(t *testing.T) {
	root, backups := t.TempDir(), t.TempDir()
	mkdirs(t, root, "documents/Book.sdr", "system")
	files := map[string]string{"Book.azw3": "azw", "Book.pdf": "pdf", "Book.sdr/state": "position", "Book.mbp": "note"}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(root, "documents", name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	d, err := (Driver{BackupDir: backups}).Open(t.Context(), device.NewVolume(root, "", "Kindle", device.USBInfo{}))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Delete(t.Context(), []string{"documents/Book.azw3", "documents/Book.pdf"}); err != nil {
		t.Fatal(err)
	}
	dirs, err := os.ReadDir(backups)
	if err != nil || len(dirs) != 1 {
		t.Fatalf("expected one backup for last format, got %v, %v", dirs, err)
	}
	for _, name := range []string{"Book.sdr/state", "Book.mbp"} {
		data, err := os.ReadFile(filepath.Join(backups, dirs[0].Name(), "documents", name))
		if err != nil || string(data) != files[name] {
			t.Errorf("backup of %s = %q, %v", name, data, err)
		}
	}
	if files, err := os.ReadDir(filepath.Join(root, "documents")); err != nil || len(files) != 0 {
		t.Errorf("remaining files: %v, %v", files, err)
	}
}

func TestSidecars(t *testing.T) {
	got := Sidecars("documents/A/B - C.mobi")
	if got[0] != "documents/A/B - C.sdr" || !slices.Contains(got, "documents/A/B - C.apnx") {
		t.Errorf("Sidecars = %v", got)
	}
}

func TestResendAfterReconnectKeepsNamesakesAndNotes(t *testing.T) {
	root := t.TempDir()
	mkdirs(t, root, "documents", "system")
	vol := device.NewVolume(root, "", "Kindle", device.USBInfo{Vendor: VendorID})
	connect := func() device.Device {
		t.Helper()
		d, err := (Driver{}).Open(t.Context(), vol)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	src := filepath.Join(t.TempDir(), "book.txt")
	send := func(d device.Device, id, content string) string {
		t.Helper()
		if err := os.WriteFile(src, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		item := device.Upload{File: src, Book: device.Book{UUID: id, Title: "同名书", Authors: []string{"同一作者"}}}
		sent, err := d.Send(t.Context(), []device.Upload{item}, nil)
		if err != nil || len(sent) != 1 {
			t.Fatal(sent, err)
		}
		return sent[0].LPath
	}
	first := connect()
	original := send(first, "first", "原文")
	other := send(first, "second", "同名的另一本")
	first.Close()
	if original == other {
		t.Fatal("different books share a file")
	}
	sidecar := Sidecars(original)[0]
	mkdirs(t, root, sidecar)
	note := sidecar + "/state"
	if err := os.WriteFile(vol.LocalPath(note), []byte("阅读位置"), 0600); err != nil {
		t.Fatal(err)
	}
	second := connect()
	defer second.Close()
	if got := send(second, "first", "修订版"); got != original || len(second.Books()) != 2 {
		t.Fatalf("reconnected device wrote %q, want %q and exactly two books", got, original)
	}
	for path, want := range map[string]string{original: "修订版", other: "同名的另一本", note: "阅读位置"} {
		if data, err := os.ReadFile(vol.LocalPath(path)); err != nil || string(data) != want {
			t.Fatalf("%s: got %q, %v, want %q", path, data, err, want)
		}
	}
}
