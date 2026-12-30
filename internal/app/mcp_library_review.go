//go:build !lite

package app

import (
	"context"
	"errors"

	"dalibre/internal/batch"
	"dalibre/internal/calibre"
)

// importReviewStore captures the batch store and key for the exact library
// selected by the MCP call. These reads do not run import recovery.
func (h mcpHost) importReviewStore(ctx context.Context, lib *calibre.Library) (*batch.Store, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	var store *batch.Store
	var key string
	if !h.a.onMain(ctx, func() {
		if !h.a.loading && lib != nil && h.a.lib == lib {
			store, key = h.a.batchStore, h.a.batchKey
		}
	}) {
		return nil, "", ctx.Err()
	}
	if store == nil || key == "" {
		return nil, "", errors.New("the import batches are unavailable for the current library; check get_library_context again")
	}
	return store, key, ctx.Err()
}

func (h mcpHost) ListImportBatches(ctx context.Context, lib *calibre.Library) ([]batch.Summary, error) {
	store, key, err := h.importReviewStore(ctx, lib)
	if err != nil {
		return nil, err
	}
	rows, err := store.ListContext(ctx, key)
	if err != nil {
		return nil, err
	}
	return rows, ctx.Err()
}

func (h mcpHost) GetImportBatch(ctx context.Context, lib *calibre.Library, id string) (*batch.Batch, error) {
	store, key, err := h.importReviewStore(ctx, lib)
	if err != nil {
		return nil, err
	}
	record, err := store.LoadContext(ctx, key, id)
	if err != nil {
		return nil, err
	}
	return record, ctx.Err()
}
