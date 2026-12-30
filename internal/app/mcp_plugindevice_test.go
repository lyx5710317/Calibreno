//go:build !lite

package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"dalibre/internal/device"
	"dalibre/internal/plugin"
)

func TestMCPDeviceApply(t *testing.T) {
	st := device.NewVolume(t.TempDir(), "", "Kindle", device.USBInfo{})
	a := pluginTestApp(t, &pluginTestDevice{st: st})
	ctx := context.Background()
	file := "system/kll/kll.en.zh.klld"
	if err := os.MkdirAll(filepath.Dir(st.LocalPath(file)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.LocalPath(file), []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "out.klld")
	if err := os.WriteFile(src, []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	preview := a.mcpDeviceHost(false)
	var data bytes.Buffer
	if err := preview.Read(ctx, st.ID(), deviceKLL, "", "kll.en.zh.klld", &data); err != nil || data.String() != "original" {
		t.Fatalf("preview read: %q %v", data.String(), err)
	}
	var pe *plugin.Error
	if err := preview.Write(ctx, st.ID(), deviceKLL, "", "kll.en.zh.klld", src); !errors.As(err, &pe) || pe.Kind != plugin.KindPermission {
		t.Fatalf("preview write: %v", err)
	}
	got, err := os.ReadFile(st.LocalPath(file))
	if err != nil || string(got) != "original" {
		t.Fatalf("preview changed device: %q %v", got, err)
	}
	if err := a.mcpDeviceHost(true).Write(ctx, st.ID(), deviceKLL, "", "kll.en.zh.klld", src); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(st.LocalPath(file))
	if err != nil || string(got) != "replacement" {
		t.Fatalf("apply did not write device: %q %v", got, err)
	}
	assertNoDeviceParts(t, st)
}
