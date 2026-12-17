package batch

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"dalibre/internal/calibre"
)

type RecoveryKind string

const (
	RecoveryMetadata RecoveryKind = "metadata"
	RecoveryCover    RecoveryKind = "cover"
	RecoveryFormat   RecoveryKind = "format"
)

type RecoveryState string

const (
	RecoveryPrepared  RecoveryState = "prepared"
	RecoveryApplied   RecoveryState = "applied"
	RecoveryRestored  RecoveryState = "restored"
	RecoveryDiscarded RecoveryState = "discarded"
)

type RecoveryStatus string

const (
	RecoveryReady           RecoveryStatus = "ready"
	RecoveryAlreadyRestored RecoveryStatus = "restored"
	RecoveryConflict        RecoveryStatus = "conflict"
	RecoveryMissing         RecoveryStatus = "missing"
	RecoveryNotApplied      RecoveryStatus = "not_applied"
)

var (
	ErrRecoveryStorage  = errors.New("could not save the recovery snapshot")
	ErrRecoveryArtifact = errors.New("the recovery snapshot file has changed")
	ErrRecoveryPending  = errors.New("the recovery snapshot is still pending")
)

// RecoveryEntry is one book change. GroupID ties together changes made by
// one application of a batch. The preimage is immutable once indexed.
type RecoveryEntry struct {
	ID, GroupID, Library, LibraryRoot, BatchID, Title, Format string
	Book                                                      Reference
	Kind                                                      RecoveryKind
	State                                                     RecoveryState
	Created                                                   time.Time
	Payload                                                   json.RawMessage
	OriginalSHA, AfterSHA                                     string
	OriginalSize, AfterSize                                   int64
	ArtifactRoot, ArtifactName                                string
}

func recoveryRealPath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

func recoveryPathEqual(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// CheckLibrary guards against a cloned metadata.db with the same UUID in
// another directory. The original book can move within this library.
func (e RecoveryEntry) CheckLibrary(lib *calibre.Library) error {
	if lib == nil || LibraryKey(lib) != e.Library {
		return calibre.ErrBookChanged
	}
	root, err := recoveryRealPath(lib.Root)
	if err != nil {
		return err
	}
	if !recoveryPathEqual(root, e.LibraryRoot) {
		return calibre.ErrBookChanged
	}
	return nil
}

// SetRecoveryDirectory changes where future original files are stored. The
// existing index is not moved, and remembers each file's original location.
func (s *Store) SetRecoveryDirectory(path string) error {
	if path != "" {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		// A persisted choice can be on an offline volume. Keep the preference
		// so that a failed snapshot never falls back to the system drive.
		if info, err := os.Stat(absolute); err == nil && !info.IsDir() {
			return errors.New("recovery storage is not a directory")
		}
		path = absolute
	}
	s.recoveryMu.Lock()
	s.recoveryDir = path
	s.recoveryMu.Unlock()
	return nil
}

// RecoveryDirectory returns the selected directory. An empty string uses the
// application's default recovery folder.
func (s *Store) RecoveryDirectory() string {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	return s.recoveryDir
}

func (s *Store) initRecovery() error {
	if err := s.init(); err != nil {
		return err
	}
	s.recoveryOnce.Do(func() {
		_, s.recoveryErr = s.db.Exec(`
			CREATE TABLE IF NOT EXISTS batch_recovery (
			    id TEXT PRIMARY KEY,
			    library TEXT NOT NULL,
			    library_root TEXT NOT NULL,
			    batch TEXT NOT NULL,
			    created INTEGER NOT NULL,
			    payload BLOB NOT NULL
			);
			CREATE INDEX IF NOT EXISTS batch_recovery_scope
			ON batch_recovery(library, library_root, batch, created);
			CREATE TABLE IF NOT EXISTS batch_recovery_attempts (
			    id TEXT PRIMARY KEY,
			    library TEXT NOT NULL,
			    batch TEXT NOT NULL,
			    created INTEGER NOT NULL,
			    payload BLOB NOT NULL
			);
			CREATE INDEX IF NOT EXISTS batch_recovery_attempts_scope
			ON batch_recovery_attempts(library, batch, created);
		`)
	})
	return s.recoveryErr
}

// CreateRecovery persists a verified preimage before a caller changes the
// library. When source is supplied it must resolve to a file in the library.
func (s *Store) CreateRecovery(lib *calibre.Library, e RecoveryEntry, source string) (RecoveryEntry, error) {
	if err := s.initRecovery(); err != nil {
		return RecoveryEntry{}, errors.Join(ErrRecoveryStorage, err)
	}
	if lib == nil || e.BatchID == "" || e.Book.UUID == "" ||
		(e.Kind != RecoveryMetadata && e.Kind != RecoveryCover && e.Kind != RecoveryFormat) ||
		(e.Kind == RecoveryFormat && (source == "" || e.Format == "" || e.AfterSHA == "")) {
		return RecoveryEntry{}, calibre.ErrBookChanged
	}
	book, err := e.Book.Book(lib)
	if err != nil {
		return RecoveryEntry{}, err
	}
	e.LibraryRoot, err = recoveryRealPath(lib.Root)
	if err != nil {
		return RecoveryEntry{}, err
	}
	e.ID, e.Library, e.Created, e.State = rand.Text(), LibraryKey(lib), time.Now(), RecoveryPrepared
	e.ArtifactRoot, e.ArtifactName = "", ""
	if e.GroupID == "" {
		e.GroupID = e.ID
	}
	if e.Title == "" {
		e.Title = book.Title
	}
	var artifact string
	if source != "" {
		artifact, err = s.captureOriginal(lib, &e, source)
		if err != nil {
			return RecoveryEntry{}, errors.Join(ErrRecoveryStorage, err)
		}
	}
	data, err := json.Marshal(e)
	if err == nil {
		_, err = s.db.Exec("INSERT INTO batch_recovery VALUES (?, ?, ?, ?, ?, ?)",
			e.ID, e.Library, e.LibraryRoot, e.BatchID, e.Created.UnixNano(), data)
	}
	if err != nil {
		if artifact != "" {
			_ = os.Remove(artifact)
		}
		return RecoveryEntry{}, errors.Join(ErrRecoveryStorage, err)
	}
	return e, nil
}

func (s *Store) captureOriginal(lib *calibre.Library, e *RecoveryEntry, source string) (string, error) {
	source, err := lib.ResolveLibraryFile(source)
	if err != nil {
		return "", err
	}
	dir := s.RecoveryDirectory()
	if dir == "" {
		dir = filepath.Join(s.root, "recovery")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
	} else {
		info, err := os.Stat(dir)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", errors.New("recovery storage is not a directory")
		}
	}
	dir, err = recoveryRealPath(dir)
	if err != nil {
		return "", err
	}
	if relative, err := filepath.Rel(e.LibraryRoot, dir); err == nil && filepath.IsLocal(relative) {
		return "", errors.New("recovery storage must be outside the book library")
	}
	ext := strings.ToLower(filepath.Ext(source))
	if e.Kind == RecoveryFormat && !strings.EqualFold(ext, "."+e.Format) {
		return "", calibre.ErrBookChanged
	}
	e.ArtifactRoot, e.ArtifactName = dir, e.ID+ext
	in, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return "", err
	}
	defer os.Remove(out.Name())
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, h), in)
	var syncErr error
	if copyErr == nil {
		syncErr = out.Sync()
	}
	if err := errors.Join(copyErr, syncErr, out.Close()); err != nil {
		return "", err
	}
	digest := hex.EncodeToString(h.Sum(nil))
	if e.OriginalSHA != "" && (e.OriginalSHA != digest || (e.OriginalSize >= 0 && e.OriginalSize != n)) {
		return "", calibre.ErrBookChanged
	}
	e.OriginalSHA, e.OriginalSize = digest, n
	path := filepath.Join(dir, e.ArtifactName)
	return path, os.Rename(out.Name(), path)
}

// UpdateRecovery records the actual result without allowing the indexed
// preimage, library or artifact path to be changed.
func (s *Store) UpdateRecovery(e RecoveryEntry) error {
	if err := s.initRecovery(); err != nil {
		return err
	}
	var raw []byte
	if err := s.db.QueryRow("SELECT payload FROM batch_recovery WHERE id = ?", e.ID).Scan(&raw); err != nil {
		return err
	}
	var saved RecoveryEntry
	if err := json.Unmarshal(raw, &saved); err != nil {
		return err
	}
	if saved.State != RecoveryPrepared && (saved.State != RecoveryApplied || e.State != RecoveryRestored) && saved.State != e.State {
		return calibre.ErrBookChanged
	}
	switch e.State {
	case RecoveryPrepared, RecoveryApplied, RecoveryRestored:
	default:
		return calibre.ErrBookChanged
	}
	saved.State = e.State
	// An application may discover the actual result after the write, such
	// as cover re-encoding or a subset of fields that passed a conflict check.
	if e.AfterSHA != "" {
		saved.AfterSHA, saved.AfterSize = e.AfterSHA, e.AfterSize
	}
	if e.Payload != nil {
		saved.Payload = e.Payload
	}
	return s.replaceRecovery(saved, raw)
}

func (s *Store) replaceRecovery(e RecoveryEntry, previous []byte) error {
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	result, err := s.db.Exec("UPDATE batch_recovery SET payload = ? WHERE id = ? AND payload = ?", data, e.ID, previous)
	if err != nil {
		return errors.Join(ErrRecoveryStorage, err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return calibre.ErrBookChanged
	}
	return nil
}

func (s *Store) ListRecovery(lib *calibre.Library, batchID string) ([]RecoveryEntry, error) {
	if lib == nil {
		return nil, calibre.ErrBookChanged
	}
	if err := s.initRecovery(); err != nil {
		return nil, err
	}
	root, err := recoveryRealPath(lib.Root)
	if err != nil {
		return nil, err
	}
	query := "SELECT payload FROM batch_recovery WHERE library = ?"
	args := []any{LibraryKey(lib)}
	if batchID != "" {
		query += " AND batch = ?"
		args = append(args, batchID)
	}
	rows, err := s.db.Query(query+" ORDER BY created DESC, id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []RecoveryEntry
	for rows.Next() {
		var raw []byte
		var e RecoveryEntry
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &e); err != nil {
			return nil, err
		}
		if recoveryPathEqual(e.LibraryRoot, root) {
			entries = append(entries, e)
		}
	}
	return entries, rows.Err()
}

func (s *Store) LoadRecovery(lib *calibre.Library, id string) (RecoveryEntry, error) {
	e, _, err := s.readRecovery(lib, id)
	return e, err
}

func (s *Store) readRecovery(lib *calibre.Library, id string) (RecoveryEntry, []byte, error) {
	var e RecoveryEntry
	if err := s.initRecovery(); err != nil {
		return e, nil, err
	}
	var raw []byte
	if err := s.db.QueryRow("SELECT payload FROM batch_recovery WHERE id = ?", id).Scan(&raw); err != nil {
		return e, nil, err
	}
	if err := json.Unmarshal(raw, &e); err != nil {
		return e, nil, err
	}
	return e, raw, e.CheckLibrary(lib)
}

func recoveryArtifactPath(e RecoveryEntry) (string, error) {
	if e.ArtifactName == "" || e.ArtifactRoot == "" || e.State == RecoveryDiscarded {
		return "", os.ErrNotExist
	}
	if !filepath.IsAbs(e.ArtifactRoot) || !filepath.IsLocal(e.ArtifactName) ||
		filepath.Base(e.ArtifactName) != e.ArtifactName ||
		e.ID == "" || e.ArtifactName != e.ID+filepath.Ext(e.ArtifactName) {
		return "", ErrRecoveryArtifact
	}
	dir, err := recoveryRealPath(e.ArtifactRoot)
	if err != nil {
		return "", err
	}
	if !recoveryPathEqual(dir, e.ArtifactRoot) {
		return "", ErrRecoveryArtifact
	}
	return filepath.Join(dir, e.ArtifactName), nil
}

// RecoveryArtifact verifies the stored copy before it may be used to write
// into the library. The restore backend rechecks the exact staged bytes.
func (s *Store) RecoveryArtifact(e RecoveryEntry) (string, error) {
	path, err := recoveryArtifactPath(e)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() != e.OriginalSize {
		return "", ErrRecoveryArtifact
	}
	digest, n, err := calibre.FileFingerprint(path)
	if err != nil {
		return "", err
	}
	if n != e.OriginalSize || digest != e.OriginalSHA {
		return "", ErrRecoveryArtifact
	}
	return path, nil
}

// LockRecoveryWrite serializes an application-level recovery operation with
// restoring a format or discarding a snapshot. Defer the returned unlock.
// The operation must not call RestoreFormat, DiscardRecovery or CancelRecovery.
func (s *Store) LockRecoveryWrite() func() {
	s.recoveryWork.Lock()
	return s.recoveryWork.Unlock
}

// DiscardRecovery releases one settled snapshot. It never removes a batch,
// task history, the current library file, or any other snapshot.
func (s *Store) DiscardRecovery(lib *calibre.Library, id string) error {
	return s.discardRecovery(lib, id, false)
}

// CancelRecovery discards a preimage when the caller has established that
// no library write was performed.
func (s *Store) CancelRecovery(lib *calibre.Library, id string) error {
	return s.discardRecovery(lib, id, true)
}

func (s *Store) discardRecovery(lib *calibre.Library, id string, prepared bool) error {
	s.recoveryWork.Lock()
	defer s.recoveryWork.Unlock()
	e, raw, err := s.readRecovery(lib, id)
	if err != nil {
		return err
	}
	if e.State == RecoveryDiscarded {
		return nil
	}
	if prepared && e.State != RecoveryPrepared ||
		!prepared && e.State != RecoveryApplied && e.State != RecoveryRestored {
		return ErrRecoveryPending
	}
	if e.ArtifactName != "" {
		path, err := recoveryArtifactPath(e)
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return err
		case !info.Mode().IsRegular():
			return ErrRecoveryArtifact
		default:
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	e.State, e.Payload = RecoveryDiscarded, nil
	e.OriginalSize, e.ArtifactName, e.ArtifactRoot = 0, "", ""
	return s.replaceRecovery(e, raw)
}
