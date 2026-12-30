//go:build !lite

package app

import (
	"os"
	"path/filepath"
	"testing"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/mcp"
	"dalibre/internal/plugin"
)

func TestBookDownloadPluginsUnsupported(t *testing.T) {
	a := newTestApp(t)
	a.pluginDir = t.TempDir()
	const id = "com.example.books"
	folder := t.TempDir()
	manifest := filepath.Join(folder, "plugin.json")
	for _, capabilities := range []string{`["source"]`, `{"bookSource":{},"metadata":{}}`} {
		if err := os.WriteFile(manifest, []byte(`{"id":"`+id+`","name":"Example Books","version":"1.0.0","api":1,
			"capabilities":`+capabilities+`,"permissions":{"library":"read","hosts":["a.example"]}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "main.js"), []byte(`exports.search = () => ({items: []}); exports.identify = () => []`), 0o644); err != nil {
			t.Fatal(err)
		}
		archive, err := plugin.Pack(folder, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		a.installPlugin(archive)
		a.finishInstall(archive)
		a.linkPlugin(folder)
		if _, err := (mcpHost{a}).AddPlugin(t.Context(), folder); err == nil || err.Error() != locales.PluginsStatusDownloadUnsupported() {
			t.Fatalf("MCP added unsupported plugin: %v", err)
		}
		if _, err := os.Stat(filepath.Join(a.pluginDir, id)); !os.IsNotExist(err) || a.consent != nil || a.settings.Plugins[id] != nil {
			t.Fatalf("unsupported plugin installed, configured or waiting for consent: %v", err)
		}
		// Simulate a previous install and its already granted permissions.
		m, err := plugin.Install(archive, a.pluginDir)
		if err != nil {
			t.Fatal(err)
		}
		st := a.settings.Plugin(id)
		st.Granted = grantFor(m)
		st.Values = map[string]string{"key": "saved"}
		for _, path := range []string{"", folder} {
			st.Path = path
			a.loadPlugins()
			if len(a.sources()) != 0 || len(a.plugins) != 0 || len(a.pluginsPending) != 0 || len(a.pluginErrs) != 0 {
				t.Fatal("existing unsupported plugin was offered, run, or queued for approval")
			}
			known, err := a.knownPlugin(id)
			if err != nil {
				t.Fatal(err)
			}
			if status, _, loaded := a.pluginStatus(known); status != locales.PluginsStatusDownloadUnsupported() || loaded {
				t.Fatalf("plugin status: %q, loaded %v", status, loaded)
			}
			list := a.pluginList()
			if len(list.Plugins) != 1 || list.Plugins[0].State != mcp.PluginUnsupported {
				t.Fatalf("MCP plugin state: %+v", list.Plugins)
			}
			if err := (mcpHost{a}).SetPluginEnabled(t.Context(), id, true); err == nil || err.Error() != locales.PluginsStatusDownloadUnsupported() {
				t.Fatalf("MCP enabled unsupported plugin: %v", err)
			}
		}
		if _, err := os.Stat(filepath.Join(a.pluginDir, id, "plugin.json")); err != nil || st.Values["key"] != "saved" {
			t.Fatalf("legacy files or settings were removed: %v", err)
		}
		if err := plugin.Uninstall(a.pluginDir, id); err != nil {
			t.Fatal(err)
		}
		delete(a.settings.Plugins, id)
	}
}
