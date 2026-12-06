package taskhistory

import (
	"database/sql"
	"encoding/json"
)

const (
	KindOPDS       = "opds"
	KindConversion = "conversion"
	LocalScope     = "local-conversion"
)

// Activity describes a download or conversion without storing access
// credentials or a remote acquisition URL. Key identifies the exact source
// and requested format even before a book exists in the local library.
type Activity struct {
	Key           string
	LibraryRootID string
	Phase         string
	SourcePath    string
	OutputPath    string
	Workspace     string
	IntentUUID    string
	InputDigest   string
	ProgressDone  int64
	ProgressTotal int64
	Options       json.RawMessage
}

func isActivity(kind string) bool {
	return kind == KindOPDS || kind == KindConversion
}

func writeActivity(tx *sql.Tx, jobID string, index int, a *Activity) error {
	if a == nil {
		return nil
	}
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`
		INSERT INTO task_activities (job_id, position, payload) VALUES (?, ?, ?)
		ON CONFLICT(job_id, position) DO UPDATE SET payload = excluded.payload
	`, jobID, index, string(data))
	return err
}
