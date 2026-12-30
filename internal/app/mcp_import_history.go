//go:build !lite

package app

import (
	"dalibre/internal/batch"
	"dalibre/internal/calibre"
	"dalibre/internal/mcp"
)

// ImportRecordWriter captures the request's library before add_books
// processes files. The recorded batch is a result, not a retry queue.
func (h mcpHost) ImportRecordWriter(lib *calibre.Library) func([]mcp.ImportRecordItem) error {
	if lib == nil || h.a.batchStore == nil {
		return nil
	}
	b := batch.New(batch.LibraryKey(lib), "MCP")
	b.RecordOnly = true
	return func(records []mcp.ImportRecordItem) error {
		for _, result := range records {
			var state batch.State
			switch result.State {
			case mcp.ImportRecordAdded:
				state = batch.Added
			case mcp.ImportRecordDuplicate:
				state = batch.Duplicate
			case mcp.ImportRecordHeld:
				state = batch.Skipped
			case mcp.ImportRecordFailed:
				state = batch.Failed
			default:
				continue
			}
			item := batch.NewItem(result.File, state)
			item.Problem, item.Detail = result.Problem, result.Detail
			if result.Format != "" {
				item.Format = result.Format
			}
			if result.Book != nil {
				item.Book = batch.Ref(result.Book)
				item.Metadata.Title = result.Book.Title
			}
			b.Items = append(b.Items, item)
		}
		if len(b.Items) == 0 {
			return nil
		}
		if err := h.a.batchStore.Save(b); err != nil {
			return err
		}
		h.a.post(func() {
			if h.a.lib == lib {
				h.a.refreshBatchHistory()
			}
		})
		return nil
	}
}
