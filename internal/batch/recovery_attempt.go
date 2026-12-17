package batch

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"dalibre/internal/calibre"
)

// RecoveryAttempt records one user-approved restore. The snapshots and
// live library remain authoritative if the attempt stopped before recording
// a result.
type RecoveryAttempt struct {
	ID                string
	Created, Finished time.Time
	Targets           []RecoveryAttemptTarget
}

type RecoveryAttemptTarget struct {
	EntryID                   string
	Keys                      []string
	Done                      bool
	Restored, Skipped, Failed int
}

type recoveryAttemptRecord struct {
	RecoveryAttempt
	LibraryRoot string
}

func (s *Store) StartRecoveryAttempt(lib *calibre.Library, batchID string, targets []RecoveryAttemptTarget) (string, error) {
	if lib == nil || batchID == "" || len(targets) == 0 {
		return "", calibre.ErrBookChanged
	}
	if err := s.initRecovery(); err != nil {
		return "", err
	}
	root, err := recoveryRealPath(lib.Root)
	if err != nil {
		return "", err
	}
	result := recoveryAttemptRecord{
		RecoveryAttempt: RecoveryAttempt{ID: rand.Text(), Created: time.Now()},
		LibraryRoot:     root,
	}
	seen := make(map[string]bool, len(targets))
	for _, t := range targets {
		if seen[t.EntryID] {
			return "", calibre.ErrBookChanged
		}
		seen[t.EntryID] = true
		e, err := s.LoadRecovery(lib, t.EntryID)
		if err != nil {
			return "", err
		}
		if e.BatchID != batchID || e.State == RecoveryDiscarded {
			return "", calibre.ErrBookChanged
		}
		result.Targets = append(result.Targets, RecoveryAttemptTarget{EntryID: t.EntryID, Keys: slices.Clone(t.Keys)})
	}
	data, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	_, err = s.db.Exec("INSERT INTO batch_recovery_attempts VALUES (?, ?, ?, ?, ?)",
		result.ID, LibraryKey(lib), batchID, result.Created.UnixNano(), data)
	if err != nil {
		return "", errors.Join(ErrRecoveryStorage, err)
	}
	return result.ID, nil
}

func (s *Store) readRecoveryAttempt(lib *calibre.Library, batchID, id string) (recoveryAttemptRecord, []byte, error) {
	var attempt recoveryAttemptRecord
	if lib == nil {
		return attempt, nil, calibre.ErrBookChanged
	}
	if err := s.initRecovery(); err != nil {
		return attempt, nil, err
	}
	root, err := recoveryRealPath(lib.Root)
	if err != nil {
		return attempt, nil, err
	}
	var raw []byte
	if err := s.db.QueryRow("SELECT payload FROM batch_recovery_attempts WHERE id = ? AND library = ? AND batch = ?",
		id, LibraryKey(lib), batchID).Scan(&raw); err != nil {
		return attempt, nil, err
	}
	if err := json.Unmarshal(raw, &attempt); err != nil {
		return attempt, nil, err
	}
	if !recoveryPathEqual(attempt.LibraryRoot, root) {
		return attempt, nil, calibre.ErrBookChanged
	}
	return attempt, raw, nil
}

func (s *Store) replaceRecoveryAttempt(attempt recoveryAttemptRecord, before []byte) error {
	data, err := json.Marshal(attempt)
	if err != nil {
		return err
	}
	result, err := s.db.Exec("UPDATE batch_recovery_attempts SET payload = ? WHERE id = ? AND payload = ?", data, attempt.ID, before)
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

// SaveRecoveryAttemptTarget saves one completed result without changing what
// the user selected. An already recorded result is idempotent.
func (s *Store) SaveRecoveryAttemptTarget(lib *calibre.Library, batchID, id string, index int, result RecoveryAttemptTarget) error {
	attempt, raw, err := s.readRecoveryAttempt(lib, batchID, id)
	if err != nil {
		return err
	}
	if index < 0 || index >= len(attempt.Targets) || !result.Done ||
		result.Restored < 0 || result.Skipped < 0 || result.Failed < 0 {
		return calibre.ErrBookChanged
	}
	target := &attempt.Targets[index]
	if result.EntryID != "" && result.EntryID != target.EntryID {
		return calibre.ErrBookChanged
	}
	if target.Done {
		if target.Restored == result.Restored && target.Skipped == result.Skipped && target.Failed == result.Failed {
			return nil
		}
		return calibre.ErrBookChanged
	}
	if !attempt.Finished.IsZero() {
		return calibre.ErrBookChanged
	}
	target.Done = true
	target.Restored, target.Skipped, target.Failed = result.Restored, result.Skipped, result.Failed
	return s.replaceRecoveryAttempt(attempt, raw)
}

func (s *Store) FinishRecoveryAttempt(lib *calibre.Library, batchID, id string) error {
	attempt, raw, err := s.readRecoveryAttempt(lib, batchID, id)
	if err != nil {
		return err
	}
	if !attempt.Finished.IsZero() {
		return nil
	}
	for _, item := range attempt.Targets {
		if !item.Done {
			return ErrRecoveryPending
		}
	}
	attempt.Finished = time.Now()
	return s.replaceRecoveryAttempt(attempt, raw)
}

func (s *Store) ListRecoveryAttempts(lib *calibre.Library, batchID string) ([]RecoveryAttempt, error) {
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
	query := "SELECT payload FROM batch_recovery_attempts WHERE library = ?"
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
	var attempts []RecoveryAttempt
	for rows.Next() {
		var raw []byte
		var record recoveryAttemptRecord
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &record); err != nil {
			return nil, err
		}
		if recoveryPathEqual(record.LibraryRoot, root) {
			attempts = append(attempts, record.RecoveryAttempt)
		}
	}
	return attempts, rows.Err()
}
