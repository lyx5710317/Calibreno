package mcp

import "dalibre/internal/calibre"

// ImportBatchRecorder is an optional host extension. It writes the results
// after add_books processes them. It does not authorize or replay imports.
type ImportBatchRecorder interface {
	ImportRecordWriter(lib *calibre.Library) func([]ImportRecordItem) error
}

type ImportRecordState string

const (
	ImportRecordAdded     ImportRecordState = "added"
	ImportRecordDuplicate ImportRecordState = "duplicate"
	ImportRecordHeld      ImportRecordState = "held"
	ImportRecordFailed    ImportRecordState = "failed"
)

type ImportRecordItem struct {
	File, Format, Detail, Problem string
	Book                          *calibre.Book
	State                         ImportRecordState
}
