// Command calibreno-setup installs one checked Windows desktop payload.
package main

import (
	"archive/zip"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	errBusy   = errors.New("Calibreno is running or installation is locked")
	errSwitch = errors.New("changing edition requires confirmation")
	errOlder  = errors.New("downgrade requires confirmation")
)

type options struct {
	dir, bundle, hash, edition      string
	allowSwitch, allowOlder, remove bool
}

func main() {
	var o options
	flag.StringVar(&o.dir, "dir", "", "installation directory")
	flag.StringVar(&o.bundle, "zip", "", "desktop ZIP")
	flag.StringVar(&o.hash, "sha256", "", "expected ZIP digest")
	flag.StringVar(&o.edition, "edition", "", "installer edition")
	flag.BoolVar(&o.allowSwitch, "switch", false, "allow edition switch")
	flag.BoolVar(&o.allowOlder, "downgrade", false, "allow a previous version")
	flag.BoolVar(&o.remove, "remove", false, "uninstall")
	flag.Parse()
	if err := run(o); err != nil {
		fmt.Fprintln(os.Stderr, err)
		switch {
		case errors.Is(err, errBusy):
			os.Exit(3)
		case errors.Is(err, errForeign):
			os.Exit(4)
		case errors.Is(err, errSwitch):
			os.Exit(6)
		case errors.Is(err, errOlder):
			os.Exit(7)
		default:
			os.Exit(5)
		}
	}
}

func plainEntry(root *os.Root, name string, dir bool) bool {
	info, err := root.Lstat(name)
	if err != nil || info.IsDir() != dir || (!dir && !info.Mode().IsRegular()) {
		return false
	}
	attr, err := attributes(filepath.Join(root.Name(), name))
	return err == nil && attr&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

func attributes(name string) (uint32, error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	return windows.GetFileAttributes(p)
}

func exclusive(name string, create bool) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	mode, attr := uint32(windows.OPEN_EXISTING), uint32(windows.FILE_ATTRIBUTE_NORMAL)
	if create {
		mode = windows.CREATE_NEW
		attr = windows.FILE_ATTRIBUTE_TEMPORARY | windows.FILE_FLAG_DELETE_ON_CLOSE
	}
	h, err := windows.CreateFile(p, windows.GENERIC_WRITE, 0, nil, mode, attr, 0)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", errBusy, err)
	}
	return h, nil
}

type installation struct {
	edition string
	version uint64
	entries []string
}

func version(path string) (uint64, error) {
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil || size == 0 {
		return 0, errForeign
	}
	buf := make([]byte, size)
	if err := windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&buf[0])); err != nil {
		return 0, err
	}
	var fixed *windows.VS_FIXEDFILEINFO
	var n uint32
	if err := windows.VerQueryValue(unsafe.Pointer(&buf[0]), "\\", unsafe.Pointer(&fixed), &n); err != nil || fixed == nil || uintptr(n) < unsafe.Sizeof(*fixed) {
		return 0, errForeign
	}
	return uint64(fixed.FileVersionMS)<<32 | uint64(fixed.FileVersionLS), nil
}

func inspect(root *os.Root) (installation, error) {
	var pkg installation
	for _, name := range managed {
		present, err := exists(root, name)
		if err != nil {
			return pkg, err
		}
		if !present {
			continue
		}
		if !plainEntry(root, name, name == runtimeDir) {
			return pkg, errForeign
		}
		pkg.entries = append(pkg.entries, name)
	}
	if len(pkg.entries) == 0 {
		return pkg, nil
	}
	path := filepath.Join(root.Name(), exe)
	build, err := buildinfo.ReadFile(path)
	if err != nil || build.Main.Path != "dalibre" || !slices.Contains(pkg.entries, uninstall) {
		return pkg, errForeign
	}
	pkg.edition = "full"
	for _, setting := range build.Settings {
		if setting.Key == "-tags" && slices.Contains(strings.Split(setting.Value, ","), "lite") {
			pkg.edition = "lite"
		}
	}
	names, err := root.ReadFile(".mygo-files")
	if err != nil {
		return pkg, errForeign
	}
	files := strings.Fields(string(names))
	for _, name := range files {
		if !slices.Contains(managed, name) || name == uninstall || name == ".mygo-files" {
			return pkg, errForeign
		}
	}
	if !slices.Contains(files, exe) || !slices.Contains(files, "icon.png") {
		return pkg, errForeign
	}
	if slices.Contains(pkg.entries, runtimeDir) {
		if pkg.edition != "full" || !slices.Contains(files, runtimeDir) || !plainEntry(root, runtimeDir+"/engine/main.js", false) {
			return pkg, errForeign
		}
	}
	pkg.version, err = version(path)
	return pkg, err
}

func stage(root *os.Root, o options) (installation, error) {
	var empty installation
	f, err := os.Open(o.bundle)
	if err != nil {
		return empty, err
	}
	defer f.Close()
	sum := sha256.New()
	size, err := io.Copy(sum, f)
	if err != nil || !strings.EqualFold(hex.EncodeToString(sum.Sum(nil)), o.hash) {
		return empty, errors.New("damaged installation archive")
	}
	archive, err := zip.NewReader(f, size)
	if err != nil {
		return empty, err
	}
	for _, file := range archive.File {
		name := file.Name
		if !file.Mode().IsRegular() || !(name == exe || name == "icon.png" || name == ".mygo-files" || (o.edition == "full" && strings.HasPrefix(name, runtimeDir+"/"))) || strings.ContainsAny(name, "\\:") || !filepath.IsLocal(name) || filepath.ToSlash(filepath.Clean(name)) != name {
			return empty, fmt.Errorf("unexpected package entry %q", name)
		}
	}
	dst, err := root.OpenRoot(transaction + "/new")
	if err != nil {
		return empty, err
	}
	defer dst.Close()
	if err := os.CopyFS(dst.Name(), archive); err != nil {
		return empty, err
	}
	shell, err := os.ReadFile(filepath.Join(filepath.Dir(o.bundle), uninstall))
	if err != nil || len(shell) == 0 {
		return empty, errors.New("missing uninstaller")
	}
	if err := dst.WriteFile(uninstall, shell, 0700); err != nil {
		return empty, err
	}
	next, err := inspect(dst)
	if err != nil {
		return empty, err
	}
	if next.edition != o.edition || !slices.Contains(next.entries, "icon.png") || (next.edition == "full") != slices.Contains(next.entries, runtimeDir) {
		return empty, errForeign
	}
	return next, nil
}

func run(o options) (err error) {
	path := filepath.Clean(o.dir)
	if !filepath.IsAbs(path) || filepath.Dir(path) == path || (!o.remove && o.edition != "full" && o.edition != "lite") {
		return errForeign
	}
	if !o.remove {
		if err := os.MkdirAll(path, 0700); err != nil {
			return err
		}
	}
	attr, err := attributes(path)
	if err != nil || attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errForeign
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	lock, err := exclusive(filepath.Join(path, ".calibreno-install.lock"), true)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(lock)
	if err := recoverInstall(root); err != nil {
		return err
	}
	old, err := inspect(root)
	if err != nil {
		return err
	}
	checkBusy := func() error {
		if old.edition == "" {
			return nil
		}
		h, err := exclusive(filepath.Join(path, exe), false)
		if err != nil {
			return err
		}
		return windows.CloseHandle(h)
	}
	if err := checkBusy(); err != nil {
		return err
	}
	if o.remove && old.edition == "" {
		return errForeign
	}
	if !o.remove && old.edition != "" && old.edition != o.edition && !o.allowSwitch {
		return errSwitch
	}
	if err := start(root); err != nil {
		return err
	}
	defer func() {
		// A committed install only has leftover staging files. Never report a
		// failed activation if only deleting old files needs to be retried.
		if e := recoverInstall(root); e != nil && err != nil {
			err = fmt.Errorf("repair required: %v (original error: %v)", e, err)
		}
	}()
	work := journal{Before: old.entries}
	if !o.remove {
		next, err := stage(root, o)
		if err != nil {
			return err
		}
		if next.version < old.version && !o.allowOlder {
			return errOlder
		}
		work.After = next.entries
	}
	if err := checkBusy(); err != nil {
		return err
	}
	return replace(root, work)
}
