//go:build editioncheck

package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Build with short-lived keys only. No credentials are read from disk and
// only the local test server is contacted. The output is never published.
func TestSignedEditionPackages(t *testing.T) {
	keys := map[string]ed25519.PublicKey{}
	for _, name := range []string{"full", "lite"} {
		pub, private, err := ed25519.GenerateKey(nil)
		if err != nil {
			t.Fatal(err)
		}
		keys[name] = pub
		prefix := "CALIBRENO_" + strings.ToUpper(name) + "_UPDATE_"
		t.Setenv(prefix+"PUBLIC_KEY", base64.StdEncoding.EncodeToString(pub))
		t.Setenv(prefix+"PRIVATE_KEY", base64.StdEncoding.EncodeToString(private))
	}
	command := exec.CommandContext(t.Context(), "pwsh", "-NoProfile", "-Command", `$ErrorActionPreference="Stop"; $items=@(& ./scripts/build-windows.ps1 -Edition Both -SignedUpdates -Installer:($env:CALIBRENO_TEST_RELEASE_PREPARE -eq "1")); $out=Split-Path -Parent ($items|Where-Object { $_.Path -like "*.zip" }|Select-Object -First 1).Path; Write-Output "OUTPUT=$out"`)
	command.Dir = filepath.Join("..", "..")
	result, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("building update fixtures: %v\n%s", err, result)
	}
	_, path, ok := strings.Cut(string(result), "OUTPUT=")
	if !ok {
		t.Fatal("no build directory")
	}
	path = strings.TrimSpace(path)
	for _, name := range []string{"FULL", "LITE"} {
		t.Setenv("CALIBRENO_"+name+"_UPDATE_PRIVATE_KEY", "")
	}
	if os.Getenv("CALIBRENO_TEST_RELEASE_PREPARE") == "1" {
		cmd := exec.CommandContext(t.Context(), "pwsh", "-NoProfile", "-File", "./scripts/prepare-edition-release.ps1", "-Build", path)
		cmd.Dir = command.Dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("preparing release fixtures: %v\n%s", err, out)
		}
		for name := range keys {
			data, err := os.ReadFile(filepath.Join(path, "updates", name, "update-windows-amd64.json"))
			var feed struct{ Version string }
			if err != nil || json.Unmarshal(data, &feed) != nil || feed.Version == "" {
				t.Fatal("missing release version")
			}
			draft := filepath.Join(path, "release-drafts", name+"-v"+feed.Version)
			files, err := os.ReadDir(filepath.Join(draft, "assets"))
			if err != nil || len(files) != 5 {
				t.Fatal("wrong draft asset count", name, err)
			}
			notes, err := os.ReadFile(filepath.Join(draft, "NOTES.md"))
			if err != nil || !strings.Contains(string(notes), "Calibreno "+name+" "+feed.Version) {
				t.Fatal("wrong release notes", name)
			}
		}
		t.Log("both offline release drafts verified with temporary keys")
	}
	for name, key := range keys {
		dir := filepath.Join(path, "updates", name)
		data, err := os.ReadFile(filepath.Join(dir, "update-windows-amd64.json"))
		if err != nil {
			t.Fatal(err)
		}
		var feed struct {
			Version, URL, Signature string
			Size                    int64
		}
		if json.Unmarshal(data, &feed) != nil || !strings.Contains(feed.URL, "/download/"+name+"-v"+feed.Version+"/") {
			t.Fatal("wrong feed for", name)
		}
		f, err := os.Open(filepath.Join(dir, filepath.Base(feed.URL)))
		if err != nil {
			t.Fatal(err)
		}
		hash := sha256.New()
		size, err := io.Copy(hash, f)
		f.Close()
		if err != nil || size != feed.Size {
			t.Fatal("wrong size", err)
		}
		sig, err := base64.StdEncoding.DecodeString(feed.Signature)
		digest := hash.Sum(nil)
		if err != nil || !ed25519.Verify(key, digest, sig) {
			t.Fatal("invalid update signature", name)
		}
		for other, k := range keys {
			if other != name && ed25519.Verify(k, digest, sig) {
				t.Fatal("accepted other edition", name)
			}
		}
		digest[0] ^= 1
		if ed25519.Verify(key, digest, sig) {
			t.Fatal("accepted corrupted download")
		}
		t.Logf("%s update verified, mismatched key and damaged payload rejected", name)
		t.Run(name, func(t *testing.T) {
			testLoopbackUpdate(t, path, name, base64.StdEncoding.EncodeToString(key))
		})
	}
}
