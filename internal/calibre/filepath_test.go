package calibre

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveLibraryFileThroughRootAlias(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "Library")
	bookDir := filepath.Join(root, "Book")
	outside := filepath.Join(parent, "Outside")
	for _, dir := range []string{bookDir, outside} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "book.epub"), []byte("sample"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(parent, "Library alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("cannot create a directory symlink: %v", err)
	}
	if _, err := filepath.EvalSymlinks(alias); err != nil {
		t.Skipf("cannot resolve the directory symlink: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "redirect")); err != nil {
		t.Fatal(err)
	}
	lib := &Library{Root: alias}
	path, err := lib.ResolveLibraryFile(filepath.Join(alias, "Book", "book.epub"))
	if err != nil {
		t.Fatal(err)
	}
	if path == filepath.Join(alias, "Book", "book.epub") {
		t.Fatalf("expected canonical path, got %q", path)
	}
	if again, err := lib.ResolveLibraryFile(path); err != nil || again != path {
		t.Fatalf("revalidate %q = %q, %v", path, again, err)
	}
	if dir, err := lib.ResolveLibraryDirectory(filepath.Dir(path)); err != nil || dir != filepath.Dir(path) {
		t.Fatalf("revalidate containing directory = %q, %v", dir, err)
	}
	for _, via := range []string{alias, filepath.Dir(filepath.Dir(path))} {
		if _, err := lib.ResolveLibraryFile(filepath.Join(via, "redirect", "book.epub")); !errors.Is(err, ErrLibraryFileOutside) {
			t.Fatalf("redirect under %q = %v", via, err)
		}
	}
}

func TestResolveLibraryFile(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "Library")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	lib := &Library{Root: root}
	inside := filepath.Join(root, "inside.epub")
	outside := filepath.Join(parent, "outside.epub")
	for _, path := range []string{inside, outside} {
		if err := os.WriteFile(path, []byte("sample"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := lib.ResolveLibraryFile(inside); err != nil || !withinLibrary(realRoot, got) {
		t.Fatalf("in-library file returned %q, %v", got, err)
	}
	if _, err := lib.ResolveLibraryFile(outside); !errors.Is(err, ErrLibraryFileOutside) {
		t.Fatalf("outside file returned %v", err)
	}
	t.Run("symlink", func(t *testing.T) {
		link := filepath.Join(root, "outside.epub")
		if err := os.Symlink(outside, link); err != nil {
			t.Skipf("cannot create symlink: %v", err)
		}
		if _, err := lib.ResolveLibraryFile(link); !errors.Is(err, ErrLibraryFileOutside) {
			t.Fatalf("symlink returned %v", err)
		}
	})
}
