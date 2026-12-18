package calibre

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// LibraryDuplicateGroup contains books whose files in Format match.
type LibraryDuplicateGroup struct {
	BookIDs []int64
	Format  string
	Digest  [sha256.Size]byte
}

type LibraryDuplicateReport struct {
	Groups       []LibraryDuplicateGroup
	BooksScanned int
	FilesScanned int
	Unreadable   []string // library-relative paths or book references for invalid paths
}

func unreadableFormatRef(path string, id int64) string {
	if path == "" {
		return fmt.Sprintf("#%d", id)
	}
	return path
}

type libraryScanFile struct {
	bookID       int64
	format, path string
	recordedSize int64
	info         os.FileInfo
	err          error
}

type libraryScanBook struct {
	id                        int64
	path, title, author, isbn string
	hasCover, hasFormats      bool
}

type libraryScanSnapshot struct {
	files     []libraryScanFile
	books     []libraryScanBook
	bookCount int
}

type libraryScanSize struct {
	format string
	size   int64
}

// FormatMatches checks one registered file without scanning other books.
func (l *Library) FormatMatches(ctx context.Context, b *Book, f FormatFile, digest string, size int64) (bool, error) {
	name := libraryScanPath(b.Path, f.Name, f.Format)
	if name == "" {
		return false, ErrBookChanged
	}
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		return false, err
	}
	defer root.Close()
	info, err := root.Stat(name)
	if err != nil || info.Size() != size {
		return false, err
	}
	sum, err := scanLibraryFile(ctx, root, libraryScanFile{path: name, info: info}, true)
	return err == nil && hex.EncodeToString(sum[:]) == digest, err
}

// BookWithFormatFingerprint checks bytes even for a title whose metadata was edited.
func (l *Library) BookWithFormatFingerprint(ctx context.Context, format, digest string, bytes int64) (*Book, error) {
	snapshot, err := l.readLibraryScanSnapshot(ctx, false)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	for _, file := range snapshot.files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if file.format != format || file.path == "" {
			continue
		}
		info, err := root.Stat(file.path)
		if errors.Is(err, os.ErrNotExist) || (err == nil && (!info.Mode().IsRegular() || info.Size() != bytes)) {
			continue
		}
		if err != nil {
			return nil, err
		}
		file.info = info
		sum, err := scanLibraryFile(ctx, root, file, true)
		if err != nil {
			return nil, err
		}
		if hex.EncodeToString(sum[:]) == digest {
			return l.Book(file.bookID)
		}
	}
	return nil, nil
}

// ScanDuplicates reads the current format records. It groups equal digests
// within a single format without changing the library. Progress counts
// format records, including any that cannot be inspected.
func (l *Library) ScanDuplicates(ctx context.Context, progress func(done, total int)) (LibraryDuplicateReport, error) {
	snapshot, err := l.readLibraryScanSnapshot(ctx, false)
	if err != nil {
		return LibraryDuplicateReport{}, err
	}
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		return LibraryDuplicateReport{}, err
	}
	defer root.Close()

	report := LibraryDuplicateReport{BooksScanned: snapshot.bookCount, FilesScanned: len(snapshot.files)}
	groups, err := inspectLibraryFormats(ctx, root, snapshot.files, progress, func(file libraryScanFile, err error) {
		if err != nil {
			report.Unreadable = append(report.Unreadable, unreadableFormatRef(file.path, file.bookID))
		}
	})
	if err != nil {
		return LibraryDuplicateReport{}, err
	}
	report.Groups = groups
	return report, nil
}

var errLibraryScanNonRegular = errors.New("the library path is not a regular file")

// inspectLibraryFormats verifies the actual files and reads their content
// only when their format and on-disk size make an exact match possible.
func inspectLibraryFormats(ctx context.Context, root *os.Root, files []libraryScanFile, progress func(done, total int), inspected func(libraryScanFile, error)) ([]LibraryDuplicateGroup, error) {
	if progress != nil {
		progress(0, len(files))
	}
	sizeCounts := make(map[libraryScanSize]int)
	for i := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		file := &files[i]
		if file.path == "" {
			file.err = ErrLibraryFileOutside
			continue
		}
		file.info, file.err = root.Stat(file.path)
		if file.err != nil {
			continue
		}
		if !file.info.Mode().IsRegular() {
			file.err = errLibraryScanNonRegular
			continue
		}
		sizeCounts[libraryScanSize{file.format, file.info.Size()}]++
	}
	type matchKey struct {
		libraryScanSize
		sum [sha256.Size]byte
	}
	matches := make(map[matchKey][]int64)
	for i, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		err := file.err
		if err == nil {
			size := libraryScanSize{file.format, file.info.Size()}
			hash := sizeCounts[size] > 1
			sum, scanErr := scanLibraryFile(ctx, root, file, hash)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			err = scanErr
			if errors.Is(err, os.ErrNotExist) {
				err = ErrBookChanged
			}
			if err == nil && hash {
				key := matchKey{size, sum}
				matches[key] = append(matches[key], file.bookID)
			}
		}
		inspected(file, err)
		if progress != nil {
			progress(i+1, len(files))
		}
	}
	var groups []LibraryDuplicateGroup
	for key, ids := range matches {
		// The snapshot is ordered by book ID. A group represents distinct books.
		ids = slices.Compact(ids)
		if len(ids) > 1 {
			groups = append(groups, LibraryDuplicateGroup{BookIDs: ids, Format: key.format, Digest: key.sum})
		}
	}
	slices.SortFunc(groups, func(a, b LibraryDuplicateGroup) int {
		if order := cmp.Compare(a.Format, b.Format); order != 0 {
			return order
		}
		return slices.Compare(a.BookIDs, b.BookIDs)
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return groups, nil
}

// readLibraryScanSnapshot releases the database rows before any file
// checks or progress callbacks run.
func (l *Library) readLibraryScanSnapshot(ctx context.Context, includeMetadata bool) (libraryScanSnapshot, error) {
	columns := "b.id, b.path, d.id, d.format, d.name, d.uncompressed_size"
	if includeMetadata {
		columns += `, b.has_cover, b.title, (
			SELECT a.name FROM books_authors_link l JOIN authors a ON a.id = l.author
			WHERE l.book = b.id AND length(trim(a.name)) > 0 AND lower(trim(a.name)) != 'unknown'
			ORDER BY l.id LIMIT 1
		), (SELECT i.val FROM identifiers i WHERE i.book = b.id AND lower(i.type) = 'isbn' ORDER BY i.id LIMIT 1)`
	}
	rows, err := l.db.QueryContext(ctx, "SELECT "+columns+
		" FROM books b LEFT JOIN data d ON d.book = b.id ORDER BY b.id, d.format, d.id")
	if err != nil {
		return libraryScanSnapshot{}, err
	}
	defer rows.Close()
	var snapshot libraryScanSnapshot
	var previous int64
	for rows.Next() {
		var id int64
		var dir, format, name sql.NullString
		var dataID, size sql.NullInt64
		var hasCover sql.NullBool
		var title, author, isbn sql.NullString
		dest := []any{&id, &dir, &dataID, &format, &name, &size}
		if includeMetadata {
			dest = append(dest, &hasCover, &title, &author, &isbn)
		}
		if err := rows.Scan(dest...); err != nil {
			return libraryScanSnapshot{}, err
		}
		if snapshot.bookCount == 0 || id != previous {
			previous, snapshot.bookCount = id, snapshot.bookCount+1
			if includeMetadata {
				snapshot.books = append(snapshot.books, libraryScanBook{
					id: id, path: dir.String, title: title.String, author: author.String,
					isbn: isbn.String, hasCover: hasCover.Bool, hasFormats: dataID.Valid,
				})
			}
		}
		if dataID.Valid {
			recordedSize := int64(-1)
			if size.Valid {
				recordedSize = size.Int64
			}
			snapshot.files = append(snapshot.files, libraryScanFile{
				bookID: id, format: strings.ToUpper(format.String),
				path: libraryScanPath(dir.String, name.String, format.String), recordedSize: recordedSize,
			})
		}
	}
	return snapshot, rows.Err()
}

func libraryScanPath(dir, name, format string) string {
	dir = filepath.FromSlash(dir)
	if !filepath.IsLocal(dir) || filepath.Clean(dir) == "." || !scanFileComponent(name) || !scanFileComponent(format) {
		return ""
	}
	return filepath.Join(dir, name+"."+strings.ToLower(format))
}

func scanFileComponent(name string) bool {
	return filepath.IsLocal(name) && name != "." && !strings.ContainsAny(name, "/\\:\x00")
}

func scanLibraryFile(ctx context.Context, root *os.Root, file libraryScanFile, hash bool) ([sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	f, err := root.Open(file.path)
	if err != nil {
		return sum, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return sum, err
	}
	if !info.Mode().IsRegular() || !sameLibraryScanVersion(file.info, info) {
		return sum, ErrBookChanged
	}
	if !hash {
		return sum, nil
	}
	digest := sha256.New()
	n, err := io.Copy(digest, libraryScanReader{ctx: ctx, Reader: f})
	if err != nil {
		return sum, err
	}
	infoAfter, err := root.Stat(file.path)
	if err != nil {
		return sum, err
	}
	if n != info.Size() || !sameLibraryScanVersion(info, infoAfter) {
		return sum, ErrBookChanged
	}
	digest.Sum(sum[:0])
	return sum, nil
}

func sameLibraryScanVersion(a, b os.FileInfo) bool {
	return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

type libraryScanReader struct {
	ctx context.Context
	io.Reader
}

func (r libraryScanReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
