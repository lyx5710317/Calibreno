//go:build editioncheck

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

// Run MyGo's actual Windows file replacement in a disposable child. The parent
// never installs updates. Only the transport URL changes in these manifests.
func testLoopbackUpdate(t *testing.T, build, edition, publicKey string) {
	other := "lite"
	if edition == other {
		other = "full"
	}
	root := t.TempDir()
	dir := filepath.Join(root, "App")
	requireOK(t, os.Mkdir(dir, 0700))
	for file, content := range map[string]string{
		"private.epub": "fixture", uninstall: "fixture", "icon.png": "old",
		".mygo-files": exe + "\nicon.png\n",
	} {
		requireOK(t, os.WriteFile(filepath.Join(dir, file), []byte(content), 0600))
	}
	var requests atomic.Int32
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	defer server.Close()
	feeds := map[string]map[string]any{}
	for _, flavor := range []string{edition, other} {
		p := filepath.Join(build, "updates", flavor)
		data, err := os.ReadFile(filepath.Join(p, "update-windows-amd64.json"))
		requireOK(t, err)
		var feed map[string]any
		requireOK(t, json.Unmarshal(data, &feed))
		archive := filepath.Join(p, filepath.Base(feed["url"].(string)))
		feed["url"] = server.URL + "/" + flavor
		feeds[flavor] = feed
		mux.HandleFunc("/"+flavor, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/octet-stream")
			http.ServeFile(w, r, archive)
		})
	}
	mux.HandleFunc("/partial", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "partial")
	})
	mux.HandleFunc("/manifest", func(w http.ResponseWriter, r *http.Request) {
		switch requests.Add(1) {
		case 1:
			feed := map[string]any{"url": server.URL + "/partial"}
			for _, k := range []string{"version", "size", "signature"} {
				feed[k] = feeds[edition][k]
			}
			_ = json.NewEncoder(w).Encode(feed)
		case 2:
			_ = json.NewEncoder(w).Encode(feeds[other])
		default:
			_ = json.NewEncoder(w).Encode(feeds[edition])
		}
	})
	const flag = " -X github.com/egoist/mygo."
	ld := "-s -w" + flag + "production=1" + flag + "packageIdentifier=org.calibreno.fixture" +
		flag + "packageVersion=0.0.1" + flag + "packageUpdateFeed=" + server.URL + "/manifest" +
		flag + "packageUpdateKey=" + publicKey
	binary := filepath.Join(dir, exe)
	compile := exec.CommandContext(t.Context(), "go", "test", "-c", "-tags=editioncheck", "-ldflags", ld, "-o", binary, ".")
	if out, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("build test client: %v\n%s", err, out)
	}
	run := exec.CommandContext(t.Context(), binary, "-test.run=^TestLocalUpdateClient$", "-test.v")
	run.Dir = dir
	run.Env = append(os.Environ(), "CALIBRENO_UPDATE_FIXTURE="+dir)
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("local update: %v\n%s", err, out)
	}
	if requests.Load() != 3 || fileDigest(t, binary) != fileDigest(t, filepath.Join(build, edition, "windows-amd64", exe)) {
		t.Fatal("unexpected update requests or installed executable")
	}
	installed, err := os.OpenRoot(dir)
	requireOK(t, err)
	defer installed.Close()
	pkg, err := inspect(installed)
	requireOK(t, err)
	if pkg.edition != edition {
		t.Fatal("unexpected installed edition")
	}
	for _, file := range []string{"private.epub", uninstall} {
		b, err := installed.ReadFile(file)
		if err != nil || string(b) != "fixture" {
			t.Fatal("update changed adjacent file", file, err)
		}
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 1 {
		t.Fatal("update left staging files", files, err)
	}
	// Start the new byte-for-byte verified application via its non-GUI path.
	check := exec.CommandContext(t.Context(), binary, "convert", "-h")
	check.Dir = dir
	out, err := check.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "Usage: Calibreno") || strings.Contains(string(out), "Calibreno Lite") != (edition == "lite") {
		t.Fatalf("launch after update: %v\n%s", err, out)
	}
	t.Log("partial download and cross-edition update rejected, retry installed and launched the correct executable")
}

func fileDigest(t *testing.T, path string) [32]byte {
	t.Helper()
	f, err := os.Open(path)
	requireOK(t, err)
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	requireOK(t, err)
	return [32]byte(h.Sum(nil))
}

func TestLocalUpdateClient(t *testing.T) {
	dir := os.Getenv("CALIBRENO_UPDATE_FIXTURE")
	if dir == "" {
		t.Skip("run as a child of TestSignedEditionPackages")
	}
	binary, err := os.Executable()
	requireOK(t, err)
	if binary != filepath.Join(dir, exe) || !mygo.Updater.Enabled() {
		t.Fatal("expected isolated test client")
	}
	before := fileDigest(t, binary)
	for _, want := range []string{"downloaded 7 bytes", "not signed", ""} {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		update, err := mygo.Updater.Check(ctx)
		if err != nil || update == nil {
			cancel()
			t.Fatal("check", err)
		}
		err = update.Install(ctx, nil)
		cancel()
		if want == "" {
			requireOK(t, err)
			return
		}
		if err == nil || errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), want) || fileDigest(t, binary) != before {
			t.Fatal("failed download did not preserve previous program", want, err)
		}
	}
}
