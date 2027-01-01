package calibre

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Decode only bounded images. Larger files need manual review, not replacement.
const maxHealthCoverBytes = 32 << 20
const maxHealthCoverPixels = 24_000_000

var ErrRepairFile = errors.New("invalid replacement file")
var errCoverLimit = errors.New("cover exceeds inspection limits")

func validateHealthCover(data []byte) error {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxHealthCoverPixels/cfg.Height {
		return errCoverLimit
	}
	_, _, err = image.Decode(bytes.NewReader(data))
	return err
}

func readHealthCover(f *os.File) ([]byte, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxHealthCoverBytes {
		return nil, errCoverLimit
	}
	data, err := io.ReadAll(io.LimitReader(f, maxHealthCoverBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != info.Size() {
		return nil, ErrBookChanged
	}
	return data, nil
}

// ReadReplacementCover fully decodes the chosen file before any library write.
func ReadReplacementCover(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := readHealthCover(f)
	if err != nil || validateHealthCover(data) != nil {
		return nil, ErrRepairFile
	}
	return PrepareRecoveryCover(data)
}

func inspectHealthCover(root *os.Root, registered bool, issue *LibraryHealthIssue) {
	if issue.Path == "" {
		issue.Kind = LibraryHealthUnsafePath
		return
	}
	info, err := root.Lstat(issue.Path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		issue.Kind = LibraryHealthMissingCover
		return
	case err != nil:
		issue.Kind = healthFileError(err)
		return
	case !info.Mode().IsRegular():
		issue.Kind = LibraryHealthNonRegular
		return
	case checkTrashPath(root, issue.Path) != nil:
		issue.Kind = LibraryHealthUnsafePath
		return
	}
	f, err := root.Open(issue.Path)
	if err != nil {
		issue.Kind = healthFileError(err)
		return
	}
	defer f.Close()
	data, err := readHealthCover(f)
	if err != nil {
		issue.Kind = healthFileError(err)
		return
	}
	after, err := root.Lstat(issue.Path)
	if err != nil || !sameLibraryScanVersion(info, after) {
		issue.Kind = LibraryHealthChanged
		return
	}
	switch err := validateHealthCover(data); {
	case len(data) == 0:
		issue.Kind = LibraryHealthEmpty
	case errors.Is(err, errCoverLimit):
		issue.Kind = LibraryHealthUnreadable
		return
	case err != nil:
		issue.Kind = LibraryHealthInvalidCover
	case !registered:
		issue.Kind = LibraryHealthUnregisteredCover
	default:
		return
	}
	sum := sha256.Sum256(data)
	issue.CoverSHA = hex.EncodeToString(sum[:])
	issue.ActualSize = int64(len(data))
}

// RegisterHealthCover repairs only the flag. Never transcode or replace the
// existing image just to make it visible again.
func (l *Library) RegisterHealthCover(b *Book, issue LibraryHealthIssue) error {
	if b == nil || b.HasCover || b.ID != issue.BookID || issue.Kind != LibraryHealthUnregisteredCover || issue.CoverSHA == "" || issue.Path != libraryScanPath(b.Path, "cover", "jpg") {
		return ErrBookChanged
	}
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = checkRecoveryOPFTarget(root, filepath.FromSlash(b.Path)); err != nil {
		return err
	}
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = checkBookVersion(tx, b); err != nil {
		return err
	}
	current, err := l.RecoveryCoverFile(b)
	if err != nil || current.SHA != issue.CoverSHA || current.Size != issue.ActualSize {
		return ErrBookChanged
	}
	result, err := tx.Exec("UPDATE books SET has_cover=1,last_modified=? WHERE id=? AND coalesce(has_cover,0)=0", formatTime(time.Now()), b.ID)
	if err = checkFormatChange(result, err); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT OR IGNORE INTO metadata_dirtied(book) VALUES(?)", b.ID); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return l.writeRecoveryCoverOPF(root, b.ID)
}

// InspectRelinkFile checks the selected file before the user confirms it.
// The actual copy must match the reviewed digest and file size.
func InspectRelinkFile(source, format string) (string, int64, error) {
	if !strings.EqualFold(filepath.Ext(source), "."+format) {
		return "", 0, ErrRepairFile
	}
	f, err := os.Open(source)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 {
		return "", 0, ErrRepairFile
	}
	if err = checkReplacementContainer(f, info.Size(), format); err != nil {
		return "", 0, err
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(f, info.Size()+1))
	if err != nil {
		return "", 0, err
	}
	if n != info.Size() {
		return "", 0, ErrBookChanged
	}
	return hex.EncodeToString(hash.Sum(nil)), n, nil
}

// RelinkMissingFormat restores the database's original relative path. Publish
// without replacing any file, including a copy restored by another program.
func (l *Library) RelinkMissingFormat(b *Book, issue LibraryHealthIssue, source, digest string, size int64) error {
	if b == nil || b.ID != issue.BookID || b.UUID == "" || issue.Kind != LibraryHealthMissing ||
		!scanFileComponent(issue.Format) || strings.Contains(issue.Format, ".") || strings.HasPrefix(issue.Format, "ORIGINAL_") ||
		!filepath.IsLocal(issue.Path) || filepath.Clean(issue.Path) != issue.Path || !filepath.IsLocal(filepath.FromSlash(b.Path)) {
		return ErrBookChanged
	}
	if size <= 0 || !strings.EqualFold(filepath.Ext(source), "."+issue.Format) {
		return ErrRepairFile
	}
	file, err := os.Open(source)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		return ErrBookChanged
	}
	if err = checkReplacementContainer(file, size, issue.Format); err != nil {
		return err
	}
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = checkTrashPath(root, issue.Path); err != nil {
		return err
	}
	dir := filepath.Dir(issue.Path)
	if dir == "." || dir != filepath.FromSlash(b.Path) || strings.EqualFold(filepath.Base(issue.Path), "metadata.opf") || strings.EqualFold(filepath.Base(issue.Path), "cover.jpg") {
		return ErrBookChanged
	}
	// Only recreate a missing book directory for a still-current book.
	if _, statErr := root.Stat(dir); errors.Is(statErr, os.ErrNotExist) {
		current, err := l.Book(b.ID)
		if err != nil {
			return err
		}
		if current.UUID != b.UUID || current.Path != b.Path || !current.LastModified.Equal(b.LastModified) {
			return ErrBookChanged
		}
		if err = root.MkdirAll(dir, 0755); err != nil {
			return err
		}
	}
	if _, err = l.recoveryBookDirectory(b); err != nil {
		return err
	}
	tmp := filepath.Join(dir, ".calibreno-relink-"+newUUID())
	staged, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(staged, h), io.LimitReader(file, size+1))
	if err = errors.Join(copyErr, staged.Sync(), staged.Close()); err != nil {
		return err
	}
	if n != size || hex.EncodeToString(h.Sum(nil)) != digest {
		return ErrBookChanged
	}
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = checkBookVersion(tx, b); err != nil {
		return err
	}
	var name string
	var recorded sql.NullInt64
	if err = tx.QueryRow("SELECT name, uncompressed_size FROM data WHERE book=? AND format=?", b.ID, issue.Format).Scan(&name, &recorded); err != nil {
		return err
	}
	if libraryScanPath(b.Path, name, issue.Format) != issue.Path || (recorded.Valid && recorded.Int64 != issue.ExpectedSize) || (!recorded.Valid && issue.ExpectedSize != -1) {
		return ErrBookChanged
	}
	if err = checkTrashPath(root, issue.Path); err != nil {
		return err
	}
	if _, err = root.Lstat(issue.Path); !errors.Is(err, os.ErrNotExist) {
		return ErrBookChanged
	}
	if _, err = tx.Exec("UPDATE data SET uncompressed_size=? WHERE book=? AND format=?", size, b.ID, issue.Format); err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE books SET last_modified=? WHERE id=?", formatTime(time.Now()), b.ID); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT OR IGNORE INTO metadata_dirtied(book) VALUES(?)", b.ID); err != nil {
		return err
	}
	if err = root.Link(tmp, issue.Path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return ErrBookChanged
		}
		// FAT and some network shares do not support hard links.
		if err = publishRelinkCopy(root, tmp, issue.Path); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return errors.Join(err, root.Remove(issue.Path))
	}
	return nil
}

func publishRelinkCopy(root *os.Root, tmp, path string) error {
	in, err := root.Open(tmp)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	if err = errors.Join(copyErr, out.Sync(), out.Close()); err != nil {
		return errors.Join(err, root.Remove(path))
	}
	return nil
}

// Catch common file-selection mistakes without interpreting book contents.
// ReaderAt keeps the file offset at zero for the subsequent verified copy.
func checkReplacementContainer(file *os.File, size int64, format string) error {
	switch format {
	case "EPUB":
		reader, err := zip.NewReader(file, size)
		if err != nil {
			return ErrRepairFile
		}
		for _, entry := range reader.File {
			if entry.Name == "META-INF/container.xml" && entry.UncompressedSize64 > 0 {
				return nil
			}
		}
		return ErrRepairFile
	case "PDF":
		var header [1024]byte
		n, _ := file.ReadAt(header[:], 0)
		if !bytes.Contains(header[:n], []byte("%PDF-")) {
			return ErrRepairFile
		}
	}
	return nil
}
