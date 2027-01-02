// Command verify-edition-updates checks signed Windows updates against the
// staged binaries validated by check-edition-artifacts.ps1. It never extracts
// archive paths, contacts the network or requires private keys.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

func main() {
	if len(os.Args) != 3 || !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(os.Args[2]) {
		fmt.Fprintln(os.Stderr, "usage: verify-edition-updates BUILD VERSION")
		os.Exit(2)
	}
	if err := verifyBoth(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func verifyBoth(build, version string) error {
	var previous ed25519.PublicKey
	for _, edition := range []string{"lite", "full"} {
		key, err := base64.StdEncoding.DecodeString(os.Getenv("CALIBRENO_" + strings.ToUpper(edition) + "_UPDATE_PUBLIC_KEY"))
		if err != nil || len(key) != ed25519.PublicKeySize || bytes.Equal(previous, key) {
			return fmt.Errorf("%s: missing, invalid or repeated public key", edition)
		}
		previous = key
		if err := verify(build, version, edition, key); err != nil {
			return fmt.Errorf("%s: %w", edition, err)
		}
	}
	return nil
}

func verify(build, version, edition string, key ed25519.PublicKey) error {
	dir := filepath.Join(build, "updates", edition)
	name := "calibreno-" + version + "-windows-amd64.tar.gz"
	url := "https://github.com/lyx5710317/Calibreno/releases/download/" + edition + "-v" + version + "/" + name
	data, err := os.ReadFile(filepath.Join(dir, "update-windows-amd64.json"))
	if err != nil {
		return err
	}
	var feed struct {
		Version, URL, Signature string
		Size                    int64
		Date                    time.Time
	}
	if err = json.Unmarshal(data, &feed); err != nil || feed.Date.IsZero() || feed.Version != version || feed.URL != url || feed.Size <= 0 {
		return errors.New("invalid update manifest, version or channel")
	}
	file, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil || size != feed.Size {
		return errors.New("incomplete update archive")
	}
	sig, err := base64.StdEncoding.DecodeString(feed.Signature)
	if err != nil || !ed25519.Verify(key, hash.Sum(nil), sig) {
		return errors.New("invalid update signature")
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return compareArchive(file, filepath.Join(build, edition, "windows-amd64"))
}

func compareArchive(file io.Reader, root string) error {
	expected := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		expected[filepath.ToSlash(name)] = path
		return nil
	})
	if err != nil {
		return err
	}
	gz, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer gz.Close()
	ar := tar.NewReader(gz)
	for {
		h, err := ar.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeDir && fs.ValidPath(strings.TrimSuffix(h.Name, "/")) {
			continue
		}
		path, ok := expected[h.Name]
		if !ok || h.Typeflag != tar.TypeReg {
			return fmt.Errorf("unexpected update entry %q", h.Name)
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		want, got := sha256.New(), sha256.New()
		n, err := io.Copy(want, f)
		f.Close()
		if err != nil || n != h.Size {
			return fmt.Errorf("size mismatch for %q", h.Name)
		}
		if _, err = io.Copy(got, ar); err != nil || !bytes.Equal(want.Sum(nil), got.Sum(nil)) {
			return fmt.Errorf("update differs from installed files at %q", h.Name)
		}
		delete(expected, h.Name)
	}
	if len(expected) > 0 {
		return errors.New("missing files in update archive")
	}
	_, err = io.Copy(io.Discard, gz)
	return err
}
