//go:build !lite

package app

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"dalibre/internal/batch"
	"dalibre/internal/calibre"
)

func TestMCPImportBatchLibraryScope(t *testing.T) {
	a := newTestApp(t)
	host := mcpHost{a}
	ctx := context.Background()
	before := host.Library()
	work := batch.New(a.batchKey, "Imported books")
	item := batch.NewItem("source.epub", batch.Waiting)
	item.Intent = &batch.Intent{Action: batch.AddBook, UUID: "uncommitted"}
	work.Items = []batch.Item{item}
	if err := a.batchStore.Save(work); err != nil {
		t.Fatal(err)
	}
	if list, err := host.ListImportBatches(ctx, before); err != nil || len(list) != 1 || list[0].ID != work.ID {
		t.Fatalf("import batches: %v (%v)", list, err)
	}
	if detail, err := host.GetImportBatch(ctx, before, work.ID); err != nil || detail.Items[0].Intent == nil {
		t.Fatalf("read unexpectedly recovered the batch: %v (%v)", detail, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := host.ListImportBatches(cancelled, before); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled query: %v", err)
	}

	root := filepath.Join(t.TempDir(), "Other library")
	lib, err := calibre.Create(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := lib.Close(); err != nil {
		t.Fatal(err)
	}
	a.openLibrary(root)
	after := host.Library()
	if after == nil || after == before || after.Root != root {
		t.Fatal("test did not switch libraries")
	}
	if _, err := host.GetImportBatch(ctx, before, work.ID); err == nil {
		t.Fatal("read retained authority over the old library")
	}
	if _, err := host.GetImportBatch(ctx, after, work.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("batch from another library: %v", err)
	}
}
