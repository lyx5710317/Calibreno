package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/windows"
)

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func writeTestEntry(t *testing.T, r *os.Root, prefix, name, value string) {
	t.Helper()
	file := prefix + name
	if name == runtimeDir {
		requireOK(t, r.Mkdir(file, 0700))
		file += "/runtime"
	}
	requireOK(t, r.WriteFile(file, []byte(value), 0600))
}

func assertBefore(t *testing.T, r *os.Root, work journal) {
	t.Helper()
	for _, name := range managed {
		ok, err := exists(r, name)
		requireOK(t, err)
		if ok != slices.Contains(work.Before, name) {
			t.Fatalf("wrong entry after restore: %q", name)
		}
		if !ok {
			continue
		}
		if name == runtimeDir {
			name += "/runtime"
		}
		data, err := r.ReadFile(name)
		requireOK(t, err)
		if string(data) != "old" {
			t.Fatal("unexpected content", name)
		}
	}
	data, err := r.ReadFile("private.epub")
	requireOK(t, err)
	if string(data) != "user" {
		t.Fatal("user file changed")
	}
}

func prepare(t *testing.T, job journal) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())
	requireOK(t, err)
	t.Cleanup(func() { root.Close() })
	requireOK(t, root.WriteFile("private.epub", []byte("user"), 0600))
	requireOK(t, start(root))
	for _, name := range job.Before {
		writeTestEntry(t, root, "", name, "old")
	}
	for _, name := range job.After {
		writeTestEntry(t, root, transaction+"/new/", name, "new")
	}
	return root
}

func TestRecoveryAtEveryFileBoundary(t *testing.T) {
	lite := []string{exe, ".mygo-files", "icon.png", uninstall}
	for i, job := range []journal{{nil, lite}, {managed, lite}, {lite, managed}, {lite, lite}, {managed, nil}} {
		for cut := 0; cut <= len(job.Before)+len(job.After); cut++ {
			t.Run(fmt.Sprintf("case%d-at%d", i, cut), func(t *testing.T) {
				r := prepare(t, job)
				data, err := json.Marshal(job)
				requireOK(t, err)
				requireOK(t, r.WriteFile(transaction+"/journal", data, 0600))
				for j := 0; j < cut; j++ {
					if j < len(job.Before) {
						name := job.Before[j]
						requireOK(t, r.Rename(name, transaction+"/old/"+name))
					} else {
						name := job.After[len(job.After)-1-(j-len(job.Before))]
						requireOK(t, r.Rename(transaction+"/new/"+name, name))
					}
				}
				requireOK(t, recoverInstall(r))
				requireOK(t, recoverInstall(r))
				assertBefore(t, r, job)
			})
		}
	}
}

func TestTransactionLockAndCommit(t *testing.T) {
	job := journal{managed, []string{exe, ".mygo-files", "icon.png", uninstall}}
	r := prepare(t, job)
	h, err := exclusive(filepath.Join(r.Name(), uninstall), false)
	requireOK(t, err)
	err = replace(r, job)
	requireOK(t, windows.CloseHandle(h))
	if err == nil {
		t.Fatal("locked uninstaller replaced")
	}
	requireOK(t, recoverInstall(r))
	assertBefore(t, r, job)
	r = prepare(t, job)
	requireOK(t, replace(r, job))
	requireOK(t, recoverInstall(r))
	data, err := r.ReadFile(exe)
	if err != nil || string(data) != "new" {
		t.Fatal("new application not committed", err)
	}
	if ok, err := exists(r, runtimeDir); err != nil || ok {
		t.Fatal("stale runtime")
	}
}

func TestForeignDirectoryAndCorruptedPackage(t *testing.T) {
	dir := t.TempDir()
	doc := filepath.Join(dir, "private.epub")
	requireOK(t, os.WriteFile(doc, []byte("user"), 0600))
	if err := run(options{dir: dir, bundle: doc, edition: "lite", hash: "wrong"}); err == nil {
		t.Fatal("corrupt ZIP accepted")
	}
	requireOK(t, os.Mkdir(filepath.Join(dir, transaction), 0700))
	requireOK(t, os.WriteFile(filepath.Join(dir, transaction, "private"), []byte("user"), 0600))
	if err := run(options{dir: dir, remove: true}); !errors.Is(err, errForeign) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, transaction, "private")); err != nil {
		t.Fatal("foreign directory deleted")
	}
	if _, err := os.Stat(doc); err != nil {
		t.Fatal("foreign file deleted")
	}
}

func TestRecoveryWithMissingOrDamagedJournal(t *testing.T) {
	// Old files can still be the only intact copy. No usable journal means
	// no permission to clean up or publish a replacement.
	for _, tc := range []struct{ name, file, body string }{
		{"missing", "", ""},
		{"empty", "journal", "{}"},
		{"partial", "journal", `{"Before":["Calibreno.exe"]}`},
		{"duplicate", "journal", `{"Before":["Calibreno.exe",".mygo-files",".mygo-files","Uninstall.exe"]}`},
		{"broken-commit", "committed", "null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := prepare(t, journal{managed, nil})
			backup := transaction + "/old/" + exe
			requireOK(t, r.Rename(exe, backup))
			if tc.file != "" {
				requireOK(t, r.WriteFile(transaction+"/"+tc.file, []byte(tc.body), 0600))
			}
			if err := recoverInstall(r); !errors.Is(err, errForeign) {
				t.Fatalf("expected refusal, got %v", err)
			}
			b, err := r.ReadFile(backup)
			if err != nil || string(b) != "old" {
				t.Fatal("lost original executable", err)
			}
		})
	}
}

func TestRecoveryAtStagingBoundaries(t *testing.T) {
	r, err := os.OpenRoot(t.TempDir())
	requireOK(t, err)
	defer r.Close()
	requireOK(t, r.Mkdir(transaction, 0700))
	requireOK(t, recoverInstall(r))
	requireOK(t, start(r))
	requireOK(t, r.WriteFile(transaction+"/pending", []byte("{"), 0600))
	requireOK(t, recoverInstall(r))
	requireOK(t, start(r))
	requireOK(t, recoverInstall(r))
}
