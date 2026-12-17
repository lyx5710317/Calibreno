package calibre

import (
	"database/sql"
	"os"
	"slices"
	"strings"
)

// DuplicateReview binds a user's selection to the files they saw. The
// retained copy must still match the original digest at write time.
type DuplicateReview struct {
	LibraryDuplicateGroup
	Keep  int64
	Books map[int64]*Book
}

func (r DuplicateReview) check(tx *sql.Tx, root *os.Root) error {
	if len(r.BookIDs) < 2 || !slices.Contains(r.BookIDs, r.Keep) || r.Format == "" {
		return ErrBookChanged
	}
	seen := map[string]bool{}
	for _, id := range r.BookIDs {
		m, err := describeTrash(tx, id, r.Format)
		if err != nil {
			return err
		}
		b := r.Books[id]
		if b == nil || b.UUID != m.UUID || b.Path != m.Dir {
			return ErrBookChanged
		}
		var count int
		if err := tx.QueryRow("SELECT count(*) FROM data WHERE book=?", id).Scan(&count); err != nil {
			return err
		}
		if count != len(b.Formats) {
			return ErrBookChanged
		}
		src := m.source(m.Dir)
		key := strings.ToLower(src)
		if seen[key] {
			return ErrBookChanged
		}
		seen[key] = true
		if id == r.Keep {
			sums, _, err := trashHashes(root, src)
			if err != nil {
				return err
			}
			if sum, ok := sums["."]; !ok || sum != r.Digest {
				return ErrBookChanged
			}
		}
	}
	return nil
}

func (l *Library) TrashDuplicates(review DuplicateReview) error {
	ids := slices.DeleteFunc(slices.Clone(review.BookIDs), func(id int64) bool { return id == review.Keep })
	if len(ids) == 0 {
		return ErrBookChanged
	}
	return l.archive(ids, review.Format, &review)
}
