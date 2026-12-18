package calibre

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
)

// LibraryHealthKind identifies a fact or a suggestion for the report.
type LibraryHealthKind string

const (
	LibraryHealthMissing       LibraryHealthKind = "missing_file"
	LibraryHealthUnreadable    LibraryHealthKind = "unreadable"
	LibraryHealthNonRegular    LibraryHealthKind = "not_regular"
	LibraryHealthEmpty         LibraryHealthKind = "empty_file"
	LibraryHealthSizeMismatch  LibraryHealthKind = "size_mismatch"
	LibraryHealthUnsafePath    LibraryHealthKind = "unsafe_path"
	LibraryHealthChanged       LibraryHealthKind = "changed_during_scan"
	LibraryHealthMissingCover  LibraryHealthKind = "missing_cover"
	LibraryHealthMissingAuthor LibraryHealthKind = "missing_author"
	LibraryHealthNoFormats     LibraryHealthKind = "no_formats"
)

// LibraryHealthIssue refers to a book and, when applicable, a relative file.
type LibraryHealthIssue struct {
	Kind                     LibraryHealthKind
	BookID                   int64
	Format, Path             string
	ExpectedSize, ActualSize int64
}

// LibraryHealthMatch describes the metadata that made books worth comparing.
type LibraryHealthMatch string

const (
	LibraryHealthMatchISBN        LibraryHealthMatch = "isbn"
	LibraryHealthMatchTitleAuthor LibraryHealthMatch = "title_author"
)

// LibraryPossibleDuplicateGroup is a hint for review, independent of whether
// any of the books' format files happen to be identical.
type LibraryPossibleDuplicateGroup struct {
	BookIDs []int64
	Match   LibraryHealthMatch
}

// LibraryHealthReport is a read-only inspection of the open library.
type LibraryHealthReport struct {
	BooksScanned, FilesScanned int
	Issues                     []LibraryHealthIssue
	Duplicates                 []LibraryDuplicateGroup
	PossibleDuplicates         []LibraryPossibleDuplicateGroup
}

// ExactDuplicates reuses the same format inspection as ScanDuplicates.
// Cover findings and metadata suggestions are never removal candidates.
func (r *LibraryHealthReport) ExactDuplicates() LibraryDuplicateReport {
	report := LibraryDuplicateReport{Groups: r.Duplicates, BooksScanned: r.BooksScanned, FilesScanned: r.FilesScanned}
	for _, issue := range r.Issues {
		if issue.Format == "" {
			continue
		}
		switch issue.Kind {
		case LibraryHealthMissing, LibraryHealthUnreadable, LibraryHealthNonRegular, LibraryHealthUnsafePath, LibraryHealthChanged:
			report.Unreadable = append(report.Unreadable, unreadableFormatRef(issue.Path, issue.BookID))
		}
	}
	return report
}

// ScanHealth checks one snapshot of the library metadata and the files it
// references. Identical format files are grouped during the same pass.
func (l *Library) ScanHealth(ctx context.Context, progress func(done, total int)) (LibraryHealthReport, error) {
	if err := ctx.Err(); err != nil {
		return LibraryHealthReport{}, err
	}
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		return LibraryHealthReport{}, err
	}
	defer root.Close()
	originalRoot, err := root.Stat(".")
	if err != nil {
		return LibraryHealthReport{}, err
	}
	snapshot, err := l.readLibraryScanSnapshot(ctx, true)
	if err != nil {
		return LibraryHealthReport{}, err
	}
	report := LibraryHealthReport{BooksScanned: snapshot.bookCount, FilesScanned: len(snapshot.files)}
	total := len(snapshot.files) + len(snapshot.books)
	advance := func(done int) {
		if progress != nil {
			progress(done, total)
		}
	}
	report.Duplicates, err = inspectLibraryFormats(ctx, root, snapshot.files, func(done, _ int) { advance(done) },
		func(file libraryScanFile, err error) {
			addFormatHealthIssues(&report, file, err)
		})
	if err != nil {
		return LibraryHealthReport{}, err
	}

	for i, book := range snapshot.books {
		if err := ctx.Err(); err != nil {
			return LibraryHealthReport{}, err
		}
		addBookHealthIssues(&report, root, book)
		advance(len(snapshot.files) + i + 1)
	}
	if err := ctx.Err(); err != nil {
		return LibraryHealthReport{}, err
	}
	// A disconnected or remounted drive during the scan must not turn all
	// of its formats into individual missing-file findings.
	currentRoot, err := os.Stat(l.Root)
	if err != nil {
		return LibraryHealthReport{}, err
	}
	if !os.SameFile(originalRoot, currentRoot) {
		return LibraryHealthReport{}, fmt.Errorf("library directory changed during scan: %w", ErrBookChanged)
	}
	report.PossibleDuplicates = possibleLibraryDuplicates(snapshot.books, report.Duplicates)
	if err := ctx.Err(); err != nil {
		return LibraryHealthReport{}, err
	}
	return report, nil
}

func healthFileError(err error) LibraryHealthKind {
	switch {
	case errors.Is(err, ErrLibraryFileOutside):
		return LibraryHealthUnsafePath
	case errors.Is(err, errLibraryScanNonRegular):
		return LibraryHealthNonRegular
	case errors.Is(err, ErrBookChanged):
		return LibraryHealthChanged
	case errors.Is(err, os.ErrNotExist):
		return LibraryHealthMissing
	default:
		return LibraryHealthUnreadable
	}
}

func addFormatHealthIssues(report *LibraryHealthReport, file libraryScanFile, err error) {
	issue := LibraryHealthIssue{BookID: file.bookID, Format: file.format, Path: file.path}
	if err != nil {
		issue.Kind = healthFileError(err)
		report.Issues = append(report.Issues, issue)
		return
	}
	size := file.info.Size()
	if size == 0 {
		issue.Kind = LibraryHealthEmpty
		report.Issues = append(report.Issues, issue)
	}
	if file.recordedSize >= 0 && file.recordedSize != size {
		issue.Kind = LibraryHealthSizeMismatch
		issue.ExpectedSize, issue.ActualSize = file.recordedSize, size
		report.Issues = append(report.Issues, issue)
	}
}

func addBookHealthIssues(report *LibraryHealthReport, root *os.Root, book libraryScanBook) {
	if !book.hasFormats {
		report.Issues = append(report.Issues, LibraryHealthIssue{Kind: LibraryHealthNoFormats, BookID: book.id})
	}
	if book.author == "" {
		report.Issues = append(report.Issues, LibraryHealthIssue{Kind: LibraryHealthMissingAuthor, BookID: book.id})
	}

	issue := LibraryHealthIssue{BookID: book.id, Path: libraryScanPath(book.path, "cover", "jpg")}
	if !book.hasCover {
		issue.Kind = LibraryHealthMissingCover
	} else if issue.Path == "" {
		issue.Kind = LibraryHealthUnsafePath
	} else {
		info, err := root.Stat(issue.Path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			issue.Kind = LibraryHealthMissingCover
		case err != nil:
			issue.Kind = healthFileError(err)
		case !info.Mode().IsRegular():
			issue.Kind = LibraryHealthNonRegular
		case info.Size() == 0:
			issue.Kind = LibraryHealthEmpty
		}
	}
	if issue.Kind != "" {
		report.Issues = append(report.Issues, issue)
	}
}

// possibleLibraryDuplicates uses the importer's normalization, and omits
// groups already accounted for by a single exact-format match.
func possibleLibraryDuplicates(books []libraryScanBook, exact []LibraryDuplicateGroup) []LibraryPossibleDuplicateGroup {
	byISBN, byTitle := map[string][]int64{}, map[string][]int64{}
	for _, book := range books {
		if isbn := digits(book.isbn); len(isbn) == 10 || len(isbn) == 13 {
			byISBN[isbn] = append(byISBN[isbn], book.id)
		}
		if title := fold(book.title); title != "" && title != "unknown" && fold(book.author) != "" {
			key := dupKey(book.title, book.author)
			byTitle[key] = append(byTitle[key], book.id)
		}
	}

	exactByBook := make(map[int64][][]int64)
	for _, group := range exact {
		for _, id := range group.BookIDs {
			exactByBook[id] = append(exactByBook[id], group.BookIDs)
		}
	}
	known := map[string]bool{}
	var result []LibraryPossibleDuplicateGroup
	add := func(match LibraryHealthMatch, groups map[string][]int64) {
		for _, ids := range groups {
			if len(ids) < 2 {
				continue
			}
			if slices.ContainsFunc(exactByBook[ids[0]], func(other []int64) bool {
				return allInDuplicateGroup(ids, other)
			}) {
				continue
			}
			key := fmt.Sprint(ids)
			if !known[key] {
				known[key] = true
				result = append(result, LibraryPossibleDuplicateGroup{BookIDs: ids, Match: match})
			}
		}
	}
	add(LibraryHealthMatchISBN, byISBN)
	add(LibraryHealthMatchTitleAuthor, byTitle)
	slices.SortFunc(result, func(a, b LibraryPossibleDuplicateGroup) int {
		if order := cmp.Compare(a.Match, b.Match); order != 0 {
			return order
		}
		return slices.Compare(a.BookIDs, b.BookIDs)
	})
	return result
}

func allInDuplicateGroup(ids, group []int64) bool {
	if len(ids) > len(group) {
		return false
	}
	for _, id := range ids {
		if _, ok := slices.BinarySearch(group, id); !ok {
			return false
		}
	}
	return true
}
