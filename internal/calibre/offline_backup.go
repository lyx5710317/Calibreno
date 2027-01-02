package calibre

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

var ErrBackupChanged = errors.New("backup contents changed or are incomplete")
var ErrLibraryBusy = errors.New("close the library and finish any pending SQLite recovery before copying")

// OfflineBackup describes a directory snapshot. Only paths found by walking
// the actual tree are used for copies. No paths are read from the manifest.
type OfflineBackup struct {
	Version int
	Files   int64
	Bytes   int64
	SHA256  string
}

const offlineManifest = "calibreno-library.json"

var ErrBackupDestination = errors.New("choose a destination outside the source and other backups")

// OfflineBackupRoot recognizes both the container and its library folder.
// Even a damaged backup must not be opened as a writable library.
func OfflineBackupRoot(path string) string {
	path = filepath.Clean(path)
	if strings.EqualFold(filepath.Base(path), "library") {
		parent := filepath.Dir(path)
		if _, err := os.Lstat(filepath.Join(parent, offlineManifest)); err == nil {
			return parent
		}
	}
	if _, err := os.Lstat(filepath.Join(path, offlineManifest)); err == nil {
		return path
	}
	return ""
}

type backupReader struct {
	context.Context
	io.Reader
}

func (r backupReader) Read(p []byte) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func checkOffline(root *os.Root) error {
	for _, suffix := range []string{"-journal", "-wal", "-shm"} {
		if _, err := root.Lstat("metadata.db" + suffix); err == nil {
			return ErrLibraryBusy
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	st, err := root.Lstat("metadata.db")
	if err != nil || !st.Mode().IsRegular() {
		return ErrNotLibrary
	}
	return nil
}

// Keep a read transaction on the database during the file traversal. Calibre
// libraries in WAL mode must first be checkpointed and closed by their owner.
func scanOffline(ctx context.Context, source, target string) (OfflineBackup, error) {
	var result OfflineBackup
	root, err := os.OpenRoot(source)
	if err != nil {
		return result, err
	}
	defer root.Close()
	if err = checkOffline(root); err != nil {
		return result, err
	}
	lib, err := OpenReadOnly(source)
	if err != nil {
		return result, err
	}
	defer lib.Close()
	conn, err := lib.db.Conn(ctx)
	if err != nil {
		return result, err
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, "BEGIN"); err != nil {
		return result, err
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	var valid string
	if err = conn.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&valid); err != nil {
		return result, err
	}
	if valid != "ok" {
		return result, ErrBackupChanged
	}
	var books int64
	if err = conn.QueryRowContext(ctx, "SELECT count(*) FROM books").Scan(&books); err != nil {
		return result, ErrNotLibrary
	}
	var dst *os.Root
	if target != "" {
		dst, err = os.OpenRoot(target)
		if err != nil {
			return result, err
		}
		defer dst.Close()
	}
	hash := sha256.New()
	buf := make([]byte, 256<<10)
	result.Version = 1
	err = fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if path == "." {
			return nil
		}
		local, err := filepath.Localize(path)
		if err != nil {
			return err
		}
		before, err := entry.Info()
		if err != nil {
			return err
		}
		if before.IsDir() {
			fmt.Fprintf(hash, "D%d:%s", len(path), path)
			if dst != nil {
				return dst.Mkdir(local, 0700)
			}
			return nil
		}
		if !before.Mode().IsRegular() {
			return fmt.Errorf("unsupported file in library: %s", path)
		}
		src, err := root.Open(local)
		if err != nil {
			return err
		}
		defer src.Close()
		// Length prefixes make the stream unambiguous for arbitrary file
		// names and contents. WalkDir supplies a stable lexical order.
		fmt.Fprintf(hash, "F%d:%s%d:", len(path), path, before.Size())
		var output io.Writer = hash
		var f *os.File
		if dst != nil {
			f, err = dst.OpenFile(local, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			output = io.MultiWriter(hash, f)
		}
		size, err := io.CopyBuffer(output, backupReader{ctx, src}, buf)
		if f != nil {
			err = errors.Join(err, f.Sync(), f.Close())
		}
		if err != nil {
			return err
		}
		after, err := root.Lstat(local)
		if err != nil {
			return err
		}
		if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || size != before.Size() || size != after.Size() {
			return ErrBackupChanged
		}
		result.Files++
		result.Bytes += size
		return nil
	})
	if err != nil {
		return result, err
	}
	result.SHA256 = hex.EncodeToString(hash.Sum(nil))
	return result, checkOffline(root)
}

func readOfflineManifest(source string) (OfflineBackup, error) {
	var report OfflineBackup
	root, err := os.OpenRoot(source)
	if err != nil {
		return report, err
	}
	defer root.Close()
	dir, err := root.Lstat("library")
	if err != nil || !dir.IsDir() {
		return report, ErrBackupChanged
	}
	st, err := root.Lstat(offlineManifest)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 4096 {
		return report, ErrBackupChanged
	}
	data, err := root.ReadFile(offlineManifest)
	if err != nil || json.Unmarshal(data, &report) != nil || report.Version != 1 || report.Files < 1 || report.Bytes < 1 || len(report.SHA256) != 64 {
		return report, ErrBackupChanged
	}
	return report, nil
}

func VerifyOfflineBackup(ctx context.Context, source string) (OfflineBackup, error) {
	want, err := readOfflineManifest(source)
	if err != nil {
		return OfflineBackup{}, err
	}
	got, err := scanOffline(ctx, filepath.Join(source, "library"), "")
	if err == nil && got != want {
		err = ErrBackupChanged
	}
	return got, err
}

// The target is always a new sibling of the temporary directory. A crash
// before publication leaves the original and any previous backup untouched.
func publishOffline(ctx context.Context, source, target string, restore bool) (OfflineBackup, error) {
	var zero, want OfflineBackup
	src, err := filepath.Abs(source)
	if err != nil {
		return zero, err
	}
	src, err = filepath.EvalSymlinks(src)
	if err != nil {
		return zero, err
	}
	out, err := filepath.Abs(target)
	if err != nil {
		return zero, err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(out))
	if err != nil {
		return zero, err
	}
	out = filepath.Join(parent, filepath.Base(out))
	if _, err = os.Lstat(out); err == nil {
		return zero, fs.ErrExist
	} else if !errors.Is(err, fs.ErrNotExist) {
		return zero, err
	}
	// Walk physical ancestors too, including junctions and case aliases.
	st, err := os.Stat(src)
	if err != nil {
		return zero, err
	}
	for p := parent; ; p = filepath.Dir(p) {
		here, err := os.Stat(p)
		if err != nil {
			return zero, err
		}
		if _, err := os.Lstat(filepath.Join(p, "metadata.db")); err == nil {
			return zero, ErrBackupDestination
		} else if !errors.Is(err, fs.ErrNotExist) {
			return zero, err
		}
		if os.SameFile(st, here) || OfflineBackupRoot(p) != "" {
			return zero, ErrBackupDestination
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	stage, err := os.MkdirTemp(parent, ".calibreno-pending-")
	if err != nil {
		return zero, err
	}
	defer os.RemoveAll(stage)
	dest := stage
	if restore {
		want, err = readOfflineManifest(src)
		if err != nil {
			return zero, err
		}
		src = filepath.Join(src, "library")
	} else {
		dest = filepath.Join(stage, "library")
		if err = os.Mkdir(dest, 0700); err != nil {
			return zero, err
		}
	}
	report, err := scanOffline(ctx, src, dest)
	if err != nil {
		return zero, err
	}
	if restore && want != report {
		return zero, ErrBackupChanged
	}
	copied, err := scanOffline(ctx, dest, "")
	if err != nil {
		return zero, err
	}
	if report != copied {
		return zero, ErrBackupChanged
	}
	if !restore {
		// A cover or format can be replaced independently of SQLite.
		again, err := scanOffline(ctx, src, "")
		if err != nil {
			return zero, err
		}
		if again != report {
			return zero, ErrBackupChanged
		}
		data, err := json.Marshal(report)
		if err != nil {
			return zero, err
		}
		f, err := os.OpenFile(filepath.Join(stage, offlineManifest), os.O_EXCL|os.O_WRONLY|os.O_CREATE, 0600)
		if err != nil {
			return zero, err
		}
		_, err = f.Write(data)
		if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
			return zero, err
		}
	}
	if err = ctx.Err(); err != nil {
		return zero, err
	}
	if err = os.Rename(stage, out); err != nil {
		return zero, err
	}
	return report, nil
}

func BackupOffline(ctx context.Context, library, destination string) (OfflineBackup, error) {
	return publishOffline(ctx, library, destination, false)
}

func RestoreOffline(ctx context.Context, backup, destination string) (OfflineBackup, error) {
	return publishOffline(ctx, backup, destination, true)
}
