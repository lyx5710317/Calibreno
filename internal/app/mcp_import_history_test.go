//go:build !lite

package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"dalibre/internal/batch"
	"dalibre/internal/mcp"
)

func TestMCPAddBooksRecordsSealedBatch(t *testing.T) {
	a := newTestApp(t)
	storeDir := t.TempDir()
	a.batchStore.Close()
	a.batchStore = batch.NewStore(storeDir)
	server := mcp.New(mcpHost{a: a}, "test", true)
	defer server.Close()
	ctx := context.Background()
	st, ct := sdk.NewInMemoryTransports()
	session, err := server.MCP().Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	client, err := sdk.NewClient(&sdk.Implementation{Name: "test-agent"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	dir := t.TempDir()
	bookPath := filepath.Join(dir, "New Story - Writer.txt")
	heldPath := filepath.Join(dir, "Dune - Frank Herbert.epub")
	badPath := filepath.Join(dir, "notes.md")
	for _, path := range []string{bookPath, heldPath, badPath} {
		if err := os.WriteFile(path, []byte("different bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	params := &sdk.CallToolParams{Name: "add_books", Arguments: map[string]any{
		"paths": []string{bookPath, heldPath, badPath},
	}}
	res, err := client.CallTool(ctx, params)
	if err != nil || res.IsError {
		t.Fatalf("add_books = %+v, %v", res, err)
	}
	var tool struct {
		Added      []mcp.Added
		Duplicates []mcp.Held
		Failed     []mcp.Failure
		Warnings   []string
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &tool); err != nil {
		t.Fatal(err)
	}
	if len(tool.Added) != 1 || len(tool.Duplicates) != 1 || tool.Duplicates[0].SameFile ||
		len(tool.Failed) != 1 || len(tool.Warnings) != 0 {
		t.Fatalf("unexpected tool outcome: %+v", tool)
	}
	a.batchStore.Close()
	reopened := batch.NewStore(storeDir)
	defer reopened.Close()
	library := batch.LibraryKey(a.lib)
	summaries, err := reopened.List(library)
	if err != nil || len(summaries) != 1 {
		t.Fatalf("persisted task summaries = %+v, %v", summaries, err)
	}
	summary := summaries[0]
	if !summary.RecordOnly || summary.Source != "MCP" || summary.Added != 1 ||
		summary.Skipped != 1 || summary.Failed != 1 || summary.Processed != 3 || summary.Pending() != 0 {
		t.Fatalf("unexpected task summary: %+v", summary)
	}

	stored, err := reopened.Load(library, summary.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !stored.RecordOnly || len(stored.Items) != 3 || stored.Items[0].Book.ID != tool.Added[0].ID ||
		stored.Items[0].Book.UUID == "" || stored.Items[1].Book.ID != tool.Duplicates[0].ID ||
		stored.Items[2].Path != badPath {
		t.Fatalf("unexpected recorded items: %+v", stored)
	}
	for _, item := range stored.Items {
		if item.Intent != nil {
			t.Fatal("an observational result unexpectedly became a write intent")
		}
	}
}
