package batch

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"dalibre/internal/calibre"
)

func formatFile(lib *calibre.Library, book *calibre.Book, format string) (calibre.FormatFile, error) {
	details, err := lib.Details(book)
	if err != nil {
		return calibre.FormatFile{}, err
	}
	for _, file := range details.Files {
		if strings.EqualFold(file.Format, format) {
			file.Path, err = lib.ResolveLibraryFile(file.Path)
			return file, err
		}
	}
	return calibre.FormatFile{}, os.ErrNotExist
}

func (s *Store) createFormatRecovery(lib *calibre.Library, b *Batch, item *Item, target *calibre.Book, before string) (RecoveryEntry, error) {
	file, err := formatFile(lib, target, item.Format)
	if err != nil {
		return RecoveryEntry{}, err
	}
	return s.CreateRecovery(lib, RecoveryEntry{
		BatchID: b.ID, Book: Ref(target), Kind: RecoveryFormat, Format: file.Format,
		OriginalSHA: before, OriginalSize: -1, AfterSHA: item.Digest, AfterSize: item.Size,
	}, file.Path)
}

type formatRecovery struct {
	book   *calibre.Book
	digest string
}

func (s *Store) inspectFormatRecovery(lib *calibre.Library, e RecoveryEntry) (formatRecovery, RecoveryStatus, error) {
	var format formatRecovery
	if err := e.CheckLibrary(lib); err != nil {
		return format, RecoveryConflict, err
	}
	if e.Kind != RecoveryFormat {
		return format, RecoveryConflict, calibre.ErrBookChanged
	}
	if e.State == RecoveryDiscarded {
		return format, RecoveryMissing, nil
	}
	book, err := lib.BookByUUID(e.Book.UUID)
	if errors.Is(err, sql.ErrNoRows) {
		return format, RecoveryConflict, nil
	}
	if err != nil {
		return format, RecoveryConflict, err
	}
	file, err := formatFile(lib, book, e.Format)
	if errors.Is(err, os.ErrNotExist) {
		return format, RecoveryConflict, nil
	}
	if err != nil {
		return format, RecoveryConflict, err
	}
	format = formatRecovery{book: book}
	digest, size, err := calibre.FileFingerprint(file.Path)
	if err != nil {
		return format, RecoveryConflict, err
	}
	format.digest = digest
	if digest == e.OriginalSHA && size == e.OriginalSize {
		if e.State == RecoveryPrepared {
			return format, RecoveryNotApplied, nil
		}
		if file.Size != e.OriginalSize {
			return format, RecoveryReady, nil
		}
		return format, RecoveryAlreadyRestored, nil
	}
	if e.State == RecoveryRestored || digest != e.AfterSHA || size != e.AfterSize {
		return format, RecoveryConflict, nil
	}
	if _, err := s.RecoveryArtifact(e); err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrRecoveryArtifact) {
			return format, RecoveryMissing, nil
		}
		return format, RecoveryMissing, err
	}
	return format, RecoveryReady, nil
}

// PreviewFormatRecovery reads the live book and verifies the snapshot
// against the exact source and destination versions.
func (s *Store) PreviewFormatRecovery(lib *calibre.Library, e RecoveryEntry) (RecoveryStatus, error) {
	_, status, err := s.inspectFormatRecovery(lib, e)
	return status, err
}

// RestoreFormat replaces only the recorded format. Even after preview, the
// worker verifies the live book and the exact staged file again.
func (s *Store) RestoreFormat(lib *calibre.Library, id string) (RecoveryStatus, error) {
	s.recoveryWork.Lock()
	defer s.recoveryWork.Unlock()
	e, err := s.LoadRecovery(lib, id)
	if err != nil {
		return RecoveryConflict, err
	}
	format, status, err := s.inspectFormatRecovery(lib, e)
	if err != nil {
		return status, err
	}
	switch status {
	case RecoveryAlreadyRestored:
	case RecoveryReady:
		if format.digest == e.OriginalSHA {
			// The file may already be in place from an interrupted restore,
			// with the database transaction still at the old size.
			if err := lib.ConfirmBatchReplacement(format.book, e.Format, e.OriginalSHA, e.OriginalSize); err != nil {
				return RecoveryConflict, err
			}
			break
		}
		if e.State == RecoveryPrepared {
			e.State = RecoveryApplied
			if err := s.UpdateRecovery(e); err != nil {
				return RecoveryReady, err
			}
		}
		path, err := s.RecoveryArtifact(e)
		if err != nil {
			return RecoveryMissing, err
		}
		dir, err := os.MkdirTemp(e.ArtifactRoot, ".restore-")
		if err != nil {
			return RecoveryReady, err
		}
		backup := filepath.Join(dir, "previous")
		keepBackup := false
		defer func() {
			if !keepBackup {
				_ = os.Remove(backup)
				_ = os.Remove(dir)
			}
		}()
		if err := lib.PutVerifiedBatchFormat(format.book, path, e.AfterSHA, backup, e.OriginalSHA, e.OriginalSize); err != nil {
			keepBackup = errors.Is(err, calibre.ErrBatchFormatRollback)
			if errors.Is(err, calibre.ErrBookChanged) {
				return RecoveryConflict, err
			}
			return RecoveryReady, err
		}
	default:
		return status, nil
	}
	e.State = RecoveryRestored
	return RecoveryAlreadyRestored, s.UpdateRecovery(e)
}

func (s *Store) commitFormatRecovery(lib *calibre.Library, id string) error {
	if id == "" {
		return nil
	}
	e, err := s.LoadRecovery(lib, id)
	if err != nil {
		return err
	}
	if e.State == RecoveryApplied || e.State == RecoveryDiscarded {
		return nil
	}
	e.State = RecoveryApplied
	return s.UpdateRecovery(e)
}
