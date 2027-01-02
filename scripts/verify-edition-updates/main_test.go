package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckReleaseChannel(t *testing.T) {
	build := t.TempDir()
	channel := filepath.Join(build, "updates", "lite")
	root := filepath.Join(build, "lite", "windows-amd64")
	for _, dir := range []string{channel, root} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	save := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	data := []byte("example")
	save(filepath.Join(root, "Calibreno.exe"), data)
	if err := tw.WriteHeader(&tar.Header{Name: "Calibreno.exe", Size: int64(len(data)), Mode: 0600}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	pub, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(buf.Bytes())
	name := "calibreno-1.2.3-windows-amd64.tar.gz"
	save(filepath.Join(channel, name), buf.Bytes())
	writeFeed := func(edition string) {
		feed, err := json.Marshal(map[string]any{
			"version": "1.2.3", "date": "2027-01-01T00:00:00Z", "size": buf.Len(),
			"url":       "https://github.com/lyx5710317/Calibreno/releases/download/" + edition + "-v1.2.3/" + name,
			"signature": base64.StdEncoding.EncodeToString(ed25519.Sign(private, digest[:])),
		})
		if err != nil {
			t.Fatal(err)
		}
		save(filepath.Join(channel, "update-windows-amd64.json"), feed)
	}
	writeFeed("full")
	if verify(build, "1.2.3", "lite", pub) == nil {
		t.Fatal("accepted wrong channel")
	}
	writeFeed("lite")
	if err := verify(build, "1.2.3", "lite", pub); err != nil {
		t.Fatal(err)
	}
	if verify(build, "1.2.3", "lite", make(ed25519.PublicKey, ed25519.PublicKeySize)) == nil {
		t.Fatal("accepted wrong key")
	}
	save(filepath.Join(root, "Calibreno.exe"), []byte("changed"))
	if verify(build, "1.2.3", "lite", pub) == nil {
		t.Fatal("accepted different installed contents")
	}
	save(filepath.Join(root, "Calibreno.exe"), data)
	save(filepath.Join(root, "missing.txt"), data)
	if verify(build, "1.2.3", "lite", pub) == nil {
		t.Fatal("accepted incomplete archive")
	}
}
