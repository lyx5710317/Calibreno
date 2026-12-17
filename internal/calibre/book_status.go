package calibre

import (
	"database/sql"
	"encoding/json"
	"errors"
)

const bookStatusData = "calibreno.book_status"

// BookStatus is an explicitly chosen reading status. The zero value is unset.
type BookStatus string

const (
	BookStatusWantToRead BookStatus = "want_to_read"
	BookStatusReading    BookStatus = "reading"
	BookStatusRead       BookStatus = "read"
	BookStatusDropped    BookStatus = "dropped"
	BookStatusArchived   BookStatus = "archived"
)

// ErrInvalidBookStatus means the requested status is outside the supported set.
var ErrInvalidBookStatus = errors.New("invalid book status")

func (s BookStatus) valid() bool {
	switch s {
	case BookStatusWantToRead, BookStatusReading, BookStatusRead, BookStatusDropped, BookStatusArchived:
		return true
	default:
		return false
	}
}

type storedBookStatus struct {
	UUID   string     `json:"uuid"`
	Status BookStatus `json:"status"`
}

func decodeBookStatus(raw, bookUUID string) BookStatus {
	var stored storedBookStatus
	if err := json.Unmarshal([]byte(raw), &stored); err != nil || stored.UUID == "" || stored.UUID != bookUUID || !stored.Status.valid() {
		return ""
	}
	return stored.Status
}

// SetBookStatus saves a status for the same book identity.
func (l *Library) SetBookStatus(book *Book, status BookStatus) error {
	if err := validateBookStatusUpdate(book, status); err != nil {
		return err
	}
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := setBookStatus(tx, book, status); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateMetadataWithBookStatus saves a checked metadata edit, its status and
// any book type changes together. Pass nil when book types are unchanged.
func (l *Library) UpdateMetadataWithBookStatus(old *Book, m Metadata, status BookStatus, edit *BookTypeEdit) error {
	if err := validateBookStatusUpdate(old, status); err != nil {
		return err
	}
	var types *bookTypeWrite
	if edit != nil {
		types = &bookTypeWrite{edit: edit}
	}
	return l.updateMetadata(old, m, true, types, status)
}

func validateBookStatusUpdate(book *Book, status BookStatus) error {
	if book == nil || book.ID <= 0 || book.UUID == "" {
		return ErrBookChanged
	}
	if !status.valid() {
		return ErrInvalidBookStatus
	}
	return nil
}

func setBookStatus(tx *sql.Tx, book *Book, status BookStatus) error {
	raw, err := json.Marshal(storedBookStatus{UUID: book.UUID, Status: status})
	if err != nil {
		return err
	}
	result, err := tx.Exec(`INSERT INTO books_plugin_data (book, name, val)
		SELECT id, ?, ? FROM books WHERE id = ? AND uuid = ?
		ON CONFLICT (book, name) DO UPDATE SET val = excluded.val`, bookStatusData, string(raw), book.ID, book.UUID)
	if err != nil {
		return err
	}
	matched, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if matched != 1 {
		return ErrBookChanged
	}
	return nil
}
