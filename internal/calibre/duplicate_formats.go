package calibre

import (
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// DuplicateFormat identifies a missing format with exactly one selected
// source. Conflicting formats require an explicit choice per format.
type DuplicateFormat struct {
	Source int64
	Format string
}

// FormatSources limits choices to the checked donors in this review.
func (r DuplicateReview) FormatSources() map[string][]int64 {
	keep := r.Books[r.Keep]
	if keep == nil || !slices.Contains(r.BookIDs, r.Keep) || !slices.Contains(keep.Formats, r.Format) {
		return nil
	}
	donors := map[string][]int64{}
	for _, id := range r.BookIDs {
		if id == r.Keep {
			continue
		}
		b := r.Books[id]
		if b == nil || b.ID != id || !slices.Contains(b.Formats, r.Format) {
			return nil
		}
		for _, f := range b.Formats {
			if !scanFileComponent(f) || strings.Contains(f, ".") || strings.HasPrefix(f, "ORIGINAL_") || f != strings.ToUpper(f) || slices.Contains(keep.Formats, f) {
				continue
			}
			donors[f] = append(donors[f], id)
		}
	}
	return donors
}

// ResolveDuplicateFormats never silently substitutes a different donor for
// an explicit choice, even if only one candidate remains.
func ResolveDuplicateFormats(donors map[string][]int64, choices map[string]int64) (copies []DuplicateFormat, conflicts []string) {
	for f, ids := range donors {
		id, chosen := choices[f]
		if !chosen && len(ids) == 1 {
			id = ids[0]
		}
		if id == 0 || !slices.Contains(ids, id) {
			conflicts = append(conflicts, f)
			continue
		}
		copies = append(copies, DuplicateFormat{id, f})
	}
	for f := range choices {
		if _, ok := donors[f]; !ok {
			conflicts = append(conflicts, f)
		}
	}
	slices.Sort(conflicts)
	slices.SortFunc(copies, func(a, b DuplicateFormat) int { return strings.Compare(a.Format, b.Format) })
	return
}

func (r DuplicateReview) MissingFormats() ([]DuplicateFormat, []string) {
	return ResolveDuplicateFormats(r.FormatSources(), nil)
}

// MergeDuplicateFormats only adds files. TrashDuplicates remains a separate
// operation requiring a new review. Never replace the target's metadata.
func (l *Library) MergeDuplicateFormats(r DuplicateReview) error {
	return l.MergeDuplicateFormatsFrom(r, nil)
}

func (l *Library) MergeDuplicateFormatsFrom(r DuplicateReview, choices map[string]int64) error {
	copies, conflicts := ResolveDuplicateFormats(r.FormatSources(), choices)
	if len(copies) == 0 || len(conflicts) != 0 {
		return ErrBookChanged
	}
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	changes := make([]formatChange, 0, len(copies))
	for _, copy := range copies {
		book := r.Books[copy.Source]
		details, err := l.Details(book)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(details.Files, func(file FormatFile) bool { return file.Format == copy.Format })
		if i < 0 {
			return ErrBookChanged
		}
		file := details.Files[i]
		rel := libraryScanPath(book.Path, file.Name, file.Format)
		if rel == "" || checkTrashPath(root, rel) != nil {
			return ErrBookChanged
		}
		source, err := l.ResolveLibraryFile(file.Path)
		if err != nil {
			return err
		}
		changes = append(changes, formatChange{format: copy.Format, source: source})
	}
	return l.applyFormatChanges(r.Books[r.Keep], changes, func(tx *sql.Tx) error {
		if err := r.check(tx, root); err != nil {
			return err
		}
		for _, id := range r.BookIDs {
			book := r.Books[id]
			if id != book.ID || book.UUID == "" {
				return ErrBookChanged
			}
			if err := checkBookVersion(tx, book); err != nil {
				return err
			}
			if id == r.Keep {
				continue
			}
			// A matching title or ISBN alone can never authorize this operation.
			m, err := describeTrash(tx, id, r.Format)
			if err != nil {
				return err
			}
			sums, _, err := trashHashes(root, m.source(m.Dir))
			if err != nil {
				return err
			}
			if sum, ok := sums["."]; !ok || sum != r.Digest {
				return ErrBookChanged
			}
		}
		for i, copy := range copies {
			m, err := describeTrash(tx, copy.Source, copy.Format)
			if err != nil {
				return err
			}
			path := m.source(m.Dir)
			sums, size, err := trashHashes(root, path)
			if err != nil {
				return err
			}
			sum, ok := sums["."]
			if !ok || size <= 0 || hex.EncodeToString(sum[:]) != changes[i].after {
				return ErrBookChanged
			}
			source, err := l.ResolveLibraryFile(filepath.Join(l.Root, path))
			if err != nil || source != changes[i].source {
				return ErrBookChanged
			}
		}
		return nil
	})
}
