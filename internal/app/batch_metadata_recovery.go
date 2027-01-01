package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"dalibre/internal/batch"
	"dalibre/internal/calibre"
)

type metadataRecoveryRow struct {
	Key, Before, After, Current string
	Status                      batch.RecoveryStatus
}

// The display strings in a batch preview can collapse Unknown, unset
// values, dates and ordering metadata. Preserve the actual values here.
type recoveryFieldValue struct {
	Text   string
	List   []string
	Sort   string
	Number float64
	Date   time.Time
	Exists bool
}

type recoveryFieldChange struct {
	Before recoveryFieldValue
	After  recoveryFieldValue
}

type metadataRecoveryPayload struct {
	Fields     map[string]recoveryFieldChange
	Restored   []string
	BeforePath string
	AfterPath  string
}

type metadataRecoveryWriter struct {
	store *batch.Store
	group string
	batch string
}

func recoveryMetadataValue(m calibre.Metadata, titleSort, key string) recoveryFieldValue {
	switch key {
	case "title":
		return recoveryFieldValue{Text: m.Title, Sort: titleSort}
	case "authors":
		return recoveryFieldValue{List: slices.Clone(m.Authors), Sort: m.AuthorSort}
	case "publisher":
		return recoveryFieldValue{Text: m.Publisher}
	case "language":
		return recoveryFieldValue{List: slices.Clone(m.Languages)}
	case "tags":
		return recoveryFieldValue{List: slices.Clone(m.Tags)}
	case "series":
		return recoveryFieldValue{Text: m.Series, Number: m.SeriesIndex}
	case "pubdate":
		return recoveryFieldValue{Date: m.Pubdate}
	case "isbn":
		value, found := m.Identifiers["isbn"]
		return recoveryFieldValue{Text: value, Exists: found && strings.TrimSpace(value) != ""}
	case "description":
		return recoveryFieldValue{Text: m.Comments}
	default:
		return recoveryFieldValue{}
	}
}

func equalRecoveryMetadata(key string, a, b recoveryFieldValue) bool {
	// Calibre returns tags in database sort order. Recovery journals (including
	// older ones) preserve entry order. Author and language order is meaningful.
	if key == "tags" && !slices.Equal(a.List, b.List) {
		a.List, b.List = slices.Clone(a.List), slices.Clone(b.List)
		slices.Sort(a.List)
		slices.Sort(b.List)
	}
	return a.Text == b.Text && slices.Equal(a.List, b.List) && a.Sort == b.Sort &&
		a.Number == b.Number && a.Date.Equal(b.Date) && a.Exists == b.Exists
}

func assignRecoveryMetadata(m *calibre.Metadata, key string, value recoveryFieldValue) {
	switch key {
	case "title":
		m.Title = value.Text
	case "authors":
		m.Authors, m.AuthorSort = slices.Clone(value.List), value.Sort
	case "publisher":
		m.Publisher = value.Text
	case "language":
		m.Languages = slices.Clone(value.List)
	case "tags":
		m.Tags = slices.Clone(value.List)
	case "series":
		m.Series, m.SeriesIndex = value.Text, value.Number
	case "pubdate":
		m.Pubdate = value.Date
	case "isbn":
		if value.Exists {
			if m.Identifiers == nil {
				m.Identifiers = map[string]string{}
			}
			m.Identifiers["isbn"] = value.Text
		} else {
			delete(m.Identifiers, "isbn")
		}
	case "description":
		m.Comments = value.Text
	}
}

func showRecoveryMetadata(key string, v recoveryFieldValue) string {
	switch key {
	case "authors", "language", "tags":
		return strings.Join(v.List, ", ")
	case "series":
		if v.Text != "" {
			return v.Text + " · " + strconv.FormatFloat(v.Number, 'f', -1, 64)
		}
	case "pubdate":
		if !v.Date.IsZero() {
			return v.Date.Format("2006-01-02")
		}
	default:
		return v.Text
	}
	return ""
}

func (w *metadataRecoveryWriter) prepareMetadata(lib *calibre.Library, b *calibre.Book, before calibre.Metadata, after *calibre.Metadata, keys []string) (batch.RecoveryEntry, error) {
	if w == nil {
		return batch.RecoveryEntry{}, nil
	}
	resolved, err := lib.PreviewRecoveryMetadata(*after)
	if err != nil {
		return batch.RecoveryEntry{}, err
	}
	*after = resolved
	wantPath, err := lib.CheckRecoveryMetadataWrite(b, resolved)
	if err != nil {
		return batch.RecoveryEntry{}, err
	}
	titleSort := b.Sort
	if before.Title != after.Title {
		titleSort = calibre.TitleSort(after.Title)
	}
	fields := make(map[string]recoveryFieldChange, len(keys))
	for _, key := range keys {
		old := recoveryMetadataValue(before, b.Sort, key)
		next := recoveryMetadataValue(resolved, titleSort, key)
		if !equalRecoveryMetadata(key, old, next) {
			fields[key] = recoveryFieldChange{Before: old, After: next}
		}
	}
	if len(fields) == 0 {
		return batch.RecoveryEntry{}, nil
	}
	payload, err := json.Marshal(metadataRecoveryPayload{Fields: fields, BeforePath: b.Path, AfterPath: wantPath})
	if err != nil {
		return batch.RecoveryEntry{}, err
	}
	return w.store.CreateRecovery(lib, batch.RecoveryEntry{
		GroupID: w.group, BatchID: w.batch, Title: b.Title, Book: batch.Ref(b),
		Kind: batch.RecoveryMetadata, Payload: payload,
	}, "")
}

func (w *metadataRecoveryWriter) settleMetadata(lib *calibre.Library, entry batch.RecoveryEntry) error {
	if entry.ID == "" {
		return nil
	}
	payload, err := readMetadataRecoveryPayload(entry)
	if err != nil {
		return err
	}
	book, metadata, err := readRecoveryBookMetadata(lib, entry)
	if err != nil {
		return err
	}
	for key, change := range payload.Fields {
		actual := recoveryMetadataValue(metadata, book.Sort, key)
		if !equalRecoveryMetadata(key, actual, change.After) {
			// An unrelated edit or normalization not verified here is a
			// conflict, never a new after-value that recovery can overwrite.
			return fmt.Errorf("check saved metadata for recovery: %w", calibre.ErrBookChanged)
		}
		change.After = actual
		payload.Fields[key] = change
	}
	entry.Payload, err = json.Marshal(payload)
	if err != nil {
		return err
	}
	entry.State = batch.RecoveryApplied
	return errors.Join(w.store.UpdateRecovery(entry), lib.CheckRecoveryMetadataResult(book, payload.AfterPath))
}

func readMetadataRecoveryPayload(entry batch.RecoveryEntry) (metadataRecoveryPayload, error) {
	var p metadataRecoveryPayload
	err := json.Unmarshal(entry.Payload, &p)
	if err == nil && len(p.Fields) == 0 {
		err = errors.New("recovery snapshot has no metadata fields")
	}
	for key := range p.Fields {
		if key == "cover" || !slices.Contains(batchFields, key) {
			err = errors.New("unknown field in recovery snapshot")
			break
		}
	}
	return p, err
}

func readRecoveryBookMetadata(lib *calibre.Library, entry batch.RecoveryEntry) (*calibre.Book, calibre.Metadata, error) {
	if err := entry.CheckLibrary(lib); err != nil {
		return nil, calibre.Metadata{}, err
	}
	b, err := lib.BookByUUID(entry.Book.UUID)
	if err != nil {
		return nil, calibre.Metadata{}, err
	}
	details, err := lib.Details(b)
	if err != nil {
		return nil, calibre.Metadata{}, err
	}
	return b, b.Metadata(details), nil
}

func metadataRecoveryRows(entry batch.RecoveryEntry, p metadataRecoveryPayload, book *calibre.Book, current calibre.Metadata) []metadataRecoveryRow {
	out := make([]metadataRecoveryRow, 0, len(p.Fields))
	for _, key := range batchFields {
		change, ok := p.Fields[key]
		if !ok {
			continue
		}
		value := recoveryMetadataValue(current, book.Sort, key)
		status := batch.RecoveryConflict
		switch {
		case entry.State == batch.RecoveryRestored || slices.Contains(p.Restored, key):
			status = batch.RecoveryAlreadyRestored
		case entry.State == batch.RecoveryDiscarded:
			status = batch.RecoveryMissing
		case equalRecoveryMetadata(key, value, change.Before):
			status = batch.RecoveryAlreadyRestored
			if entry.State == batch.RecoveryPrepared {
				status = batch.RecoveryNotApplied
			}
		case equalRecoveryMetadata(key, value, change.After):
			status = batch.RecoveryReady
			if entry.State == batch.RecoveryPrepared && book.Path != p.AfterPath {
				status = batch.RecoveryConflict
			}
		}
		out = append(out, metadataRecoveryRow{
			Key: key, Before: showRecoveryMetadata(key, change.Before), After: showRecoveryMetadata(key, change.After),
			Current: showRecoveryMetadata(key, value), Status: status,
		})
	}
	return out
}

func previewBatchMetadataRecovery(store *batch.Store, lib *calibre.Library, entry batch.RecoveryEntry) ([]metadataRecoveryRow, error) {
	if entry.Kind == batch.RecoveryCover {
		row, err := previewBatchCoverRecovery(store, lib, entry)
		return []metadataRecoveryRow{row}, err
	}
	p, err := readMetadataRecoveryPayload(entry)
	if err != nil {
		return nil, err
	}
	book, current, err := readRecoveryBookMetadata(lib, entry)
	if err != nil {
		return nil, err
	}
	// Do not report valid SQL values as safe to restore when the associated
	// book directory has been left in an unknown state.
	if _, err := lib.CheckRecoveryMetadataWrite(book, current); err != nil {
		return nil, err
	}
	return metadataRecoveryRows(entry, p, book, current), nil
}

func restoreBatchMetadataRecovery(store *batch.Store, lib *calibre.Library, entry batch.RecoveryEntry, selected []string) ([]metadataRecoveryRow, error) {
	unlock := store.LockRecoveryWrite()
	defer unlock()
	entry, err := store.LoadRecovery(lib, entry.ID)
	if err != nil {
		return nil, err
	}
	if entry.Kind == batch.RecoveryCover {
		return restoreBatchCoverRecovery(store, lib, entry, selected)
	}
	p, err := readMetadataRecoveryPayload(entry)
	if err != nil {
		return nil, err
	}
	book, current, err := readRecoveryBookMetadata(lib, entry)
	if err != nil {
		return nil, err
	}
	rows := metadataRecoveryRows(entry, p, book, current)
	var changed []string
	var titleSort *string
	for _, row := range rows {
		if row.Status != batch.RecoveryReady || !slices.Contains(selected, row.Key) {
			continue
		}
		old := p.Fields[row.Key].Before
		assignRecoveryMetadata(&current, row.Key, old)
		if row.Key == "title" {
			titleSort = &old.Sort
		}
		changed = append(changed, row.Key)
	}
	if len(changed) == 0 {
		return rows, nil
	}
	expectedPath, err := lib.CheckRecoveryMetadataWrite(book, current)
	if err != nil {
		return rows, err
	}
	if err := lib.UpdateRecoveryMetadataChecked(book, current, titleSort); err != nil {
		return rows, err
	}
	book, current, err = readRecoveryBookMetadata(lib, entry)
	if err != nil {
		return rows, err
	}
	for _, key := range changed {
		if equalRecoveryMetadata(key, recoveryMetadataValue(current, book.Sort, key), p.Fields[key].Before) {
			p.Restored = append(p.Restored, key)
		}
	}
	entry.Payload, err = json.Marshal(p)
	if err != nil {
		return rows, err
	}
	entry.State = batch.RecoveryApplied
	if len(p.Restored) == len(p.Fields) {
		entry.State = batch.RecoveryRestored
	}
	err = errors.Join(store.UpdateRecovery(entry), lib.CheckRecoveryMetadataResult(book, expectedPath))
	return metadataRecoveryRows(entry, p, book, current), err
}

func (w *metadataRecoveryWriter) writeCover(lib *calibre.Library, b *calibre.Book, stamp string, data []byte) (bool, error) {
	before, err := lib.RecoveryCover(b)
	if err != nil {
		return false, err
	}
	if before.SHA != stamp {
		return false, calibre.ErrBookChanged
	}
	imageBytes, err := calibre.PrepareRecoveryCover(data)
	if err != nil {
		return false, err
	}
	return w.replaceCover(lib, b, before, imageBytes, false)
}

func (w *metadataRecoveryWriter) replaceCover(lib *calibre.Library, b *calibre.Book, before calibre.RecoveryCoverState, imageBytes []byte, repair bool) (bool, error) {
	digest, size := coverBytesFingerprint(imageBytes)
	if digest == before.SHA && size == before.Size {
		return false, nil
	}
	entry, err := w.store.CreateRecovery(lib, batch.RecoveryEntry{
		GroupID: w.group, BatchID: w.batch, Title: b.Title, Book: batch.Ref(b), Kind: batch.RecoveryCover,
		OriginalSHA: before.SHA, OriginalSize: before.Size, AfterSHA: digest, AfterSize: size,
	}, before.Path)
	if err != nil {
		return false, err
	}
	update := lib.UpdateRecoveryCover
	if repair {
		update = lib.RestoreRecoveryCover
	}
	if err := update(b, before, imageBytes); err != nil {
		return false, err
	}
	fresh, err := lib.BookByUUID(entry.Book.UUID)
	if err != nil {
		return true, err
	}
	after, err := lib.RecoveryCover(fresh)
	if err != nil {
		return true, err
	}
	if after.SHA != entry.AfterSHA || after.Size != entry.AfterSize {
		return true, calibre.ErrBookChanged
	}
	entry.State = batch.RecoveryApplied
	return true, errors.Join(w.store.UpdateRecovery(entry), lib.CheckRecoveryCoverResult(fresh))
}

func coverBytesFingerprint(data []byte) (string, int64) {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), int64(len(data))
}

func previewBatchCoverRecovery(store *batch.Store, lib *calibre.Library, entry batch.RecoveryEntry) (metadataRecoveryRow, error) {
	row := metadataRecoveryRow{Key: "cover", Status: batch.RecoveryConflict}
	if entry.State == batch.RecoveryRestored {
		row.Status = batch.RecoveryAlreadyRestored
		return row, nil
	}
	if entry.State == batch.RecoveryDiscarded {
		row.Status = batch.RecoveryMissing
		return row, nil
	}
	book, _, err := readRecoveryBookMetadata(lib, entry)
	if err != nil {
		return row, err
	}
	cover, err := lib.RecoveryCoverFile(book)
	if err != nil {
		return row, err
	}
	row.Before = coverRecoveryLabel(entry.OriginalSHA, entry.OriginalSize)
	row.After = coverRecoveryLabel(entry.AfterSHA, entry.AfterSize)
	row.Current = coverRecoveryLabel(cover.SHA, cover.Size)
	before := cover.SHA == entry.OriginalSHA && cover.Size == entry.OriginalSize
	after := cover.SHA == entry.AfterSHA && cover.Size == entry.AfterSize
	switch {
	case before && book.HasCover == (entry.OriginalSHA != ""):
		row.Status = batch.RecoveryAlreadyRestored
		if entry.State == batch.RecoveryPrepared {
			row.Status = batch.RecoveryNotApplied
		}
	case before || after:
		if entry.OriginalSHA != "" {
			if _, err := store.RecoveryArtifact(entry); err != nil {
				row.Status = batch.RecoveryMissing
				return row, nil
			}
		}
		row.Status = batch.RecoveryReady
	}
	return row, nil
}

func coverRecoveryLabel(digest string, size int64) string {
	if digest == "" {
		return ""
	}
	return humanSize(size) + " · " + digest[:min(12, len(digest))]
}

func restoreBatchCoverRecovery(store *batch.Store, lib *calibre.Library, entry batch.RecoveryEntry, selected []string) ([]metadataRecoveryRow, error) {
	row, err := previewBatchCoverRecovery(store, lib, entry)
	if err != nil || row.Status != batch.RecoveryReady || !slices.Contains(selected, "cover") {
		return []metadataRecoveryRow{row}, err
	}
	var data []byte
	if entry.OriginalSHA != "" {
		artifact, err := store.RecoveryArtifact(entry)
		if err != nil {
			return []metadataRecoveryRow{row}, err
		}
		data, err = os.ReadFile(artifact)
		if err != nil {
			return []metadataRecoveryRow{row}, err
		}
		if hash, size := coverBytesFingerprint(data); hash != entry.OriginalSHA || size != entry.OriginalSize {
			return []metadataRecoveryRow{row}, batch.ErrRecoveryArtifact
		}
	}
	book, _, err := readRecoveryBookMetadata(lib, entry)
	if err != nil {
		return []metadataRecoveryRow{row}, err
	}
	current, err := lib.RecoveryCoverFile(book)
	if err != nil {
		return []metadataRecoveryRow{row}, err
	}
	before := current.SHA == entry.OriginalSHA && current.Size == entry.OriginalSize
	after := current.SHA == entry.AfterSHA && current.Size == entry.AfterSize
	if !before && !after {
		return []metadataRecoveryRow{row}, calibre.ErrBookChanged
	}
	if err := lib.RestoreRecoveryCover(book, current, data); err != nil {
		return []metadataRecoveryRow{row}, err
	}
	book, err = lib.BookByUUID(entry.Book.UUID)
	if err != nil {
		return []metadataRecoveryRow{row}, err
	}
	now, err := lib.RecoveryCover(book)
	if err != nil {
		return []metadataRecoveryRow{row}, err
	}
	if now.SHA != entry.OriginalSHA || now.Size != entry.OriginalSize {
		return []metadataRecoveryRow{row}, calibre.ErrBookChanged
	}
	row.Status, row.Current = batch.RecoveryAlreadyRestored, coverRecoveryLabel(now.SHA, now.Size)
	entry.State = batch.RecoveryRestored
	return []metadataRecoveryRow{row}, errors.Join(store.UpdateRecovery(entry), lib.CheckRecoveryCoverResult(book))
}
