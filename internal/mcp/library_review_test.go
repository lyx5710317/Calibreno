package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"dalibre/internal/batch"
	"dalibre/internal/calibre"
)

func TestScanDuplicateFormatsTool(t *testing.T) {
	lib := testLibrary(t)
	var ids []int64
	for _, book := range []struct {
		title, format, content string
	}{
		{"One", "epub", "same"}, {"One copy", "epub", "same"},
		{"Two", "pdf", "same"}, {"Two copy", "pdf", "same"},
		{"Different", "epub", "else"},
	} {
		f := filepath.Join(t.TempDir(), "book."+book.format)
		if err := os.WriteFile(f, []byte(book.content), 0o644); err != nil {
			t.Fatal(err)
		}
		id, err := lib.AddBook(calibre.NewBook{File: f, Metadata: calibre.Metadata{Title: book.title}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	s := New(&testHost{lib: lib}, "test", false)
	cs := connect(t, s)
	if names := toolNames(t, cs); !slices.Contains(names, "scan_duplicate_formats") || slices.Contains(names, "list_import_batches") {
		t.Fatalf("unexpected read-only tools: %s", names)
	}
	var out duplicateScanOut
	read := func(in map[string]any) {
		t.Helper()
		in["library_id"] = lib.UUID()
		out = duplicateScanOut{}
		if msg := call(t, cs, "scan_duplicate_formats", in, &out); msg != "" {
			t.Fatal(msg)
		}
	}
	read(map[string]any{"limit": 1})
	if out.LibraryID != lib.UUID() || out.Total != 2 || out.NextOffset != 1 || out.Books != 8 || out.Files != 8 || len(out.Groups) != 1 ||
		out.Groups[0].Format != "EPUB" || !slices.Equal(out.Groups[0].BookIDs, ids[:2]) {
		t.Fatalf("first page: %+v", out)
	}
	read(map[string]any{"limit": 1, "offset": 1, "book_offset": 1})
	if out.NextOffset != 0 || len(out.Groups) != 1 || out.Groups[0].Format != "PDF" || out.Groups[0].BookCount != 2 ||
		!slices.Equal(out.Groups[0].BookIDs, ids[3:4]) {
		t.Fatalf("second page: %+v", out)
	}
	read(map[string]any{"format": "pdf"})
	if out.Total != 1 || len(out.Groups) != 1 || out.Groups[0].Format != "PDF" {
		t.Fatalf("PDF groups: %+v", out)
	}
	for _, in := range []map[string]any{{"library_id": "another library"}, {"library_id": lib.UUID(), "limit": 101}} {
		if msg := call(t, cs, "scan_duplicate_formats", in, nil); msg == "" {
			t.Fatalf("invalid arguments accepted: %v", in)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := s.scanDuplicateFormats(ctx, nil, duplicateScanIn{libraryReviewInput: libraryReviewInput{LibraryID: lib.UUID()}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled scan: %v", err)
	}
}

type reviewTestHost struct {
	*testHost
	store *batch.Store
}

func (h *reviewTestHost) ListImportBatches(_ context.Context, lib *calibre.Library) ([]batch.Summary, error) {
	return h.store.List(batch.LibraryKey(lib))
}

func (h *reviewTestHost) GetImportBatch(_ context.Context, lib *calibre.Library, id string) (*batch.Batch, error) {
	return h.store.Load(batch.LibraryKey(lib), id)
}

func TestImportBatchReviewTools(t *testing.T) {
	lib := testLibrary(t)
	store := batch.NewStore("")
	t.Cleanup(store.Close)
	working := batch.New(batch.LibraryKey(lib), `D:\private-source\Imports`)
	working.Created = time.Now()
	item := batch.NewItem(`D:\private-source\review.epub`, batch.Review)
	item.Format = "EPUB"
	item.Problem, item.Detail = "compare", "attempted a private-source filename"
	item.Candidates = []batch.Candidate{{Book: batch.Reference{ID: 2, UUID: "book-uuid"}, ByISBN: true, Title: "Possible match"}}
	needs := batch.NewItem("/private-source/added.epub", batch.Added)
	needs.Book = batch.Reference{ID: 3, UUID: "another-book"}
	needs.NeedAuthor = true
	completed := batch.NewItem("/private-source/already.epub", batch.Added)
	working.Items = []batch.Item{item, needs, completed}
	done := batch.New(batch.LibraryKey(lib), "Earlier")
	done.Created = working.Created.Add(-time.Hour)
	done.Items = []batch.Item{completed}
	other := batch.New("uuid:other-library", "Elsewhere")
	for _, b := range []*batch.Batch{working, done, other} {
		if err := store.Save(b); err != nil {
			t.Fatal(err)
		}
	}

	cs := connect(t, New(&reviewTestHost{testHost: &testHost{lib: lib}, store: store}, "test", false))
	var summaries importBatchesOut
	if msg := call(t, cs, "list_import_batches", map[string]any{"library_id": lib.UUID(), "limit": 1}, &summaries); msg != "" {
		t.Fatal(msg)
	}
	if summaries.Total != 2 || summaries.NextOffset != 1 || len(summaries.Batches) != 1 || summaries.Batches[0].ID != working.ID ||
		summaries.Batches[0].Pending != 2 || summaries.Batches[0].Source != "Imports" {
		t.Fatalf("summaries: %+v", summaries)
	}
	summaries = importBatchesOut{}
	if msg := call(t, cs, "list_import_batches", map[string]any{"library_id": lib.UUID(), "pending_only": true}, &summaries); msg != "" {
		t.Fatal(msg)
	}
	if summaries.Total != 1 || len(summaries.Batches) != 1 || summaries.Batches[0].ID != working.ID {
		t.Fatalf("pending summaries: %+v", summaries)
	}

	var detail importBatchOut
	if msg := call(t, cs, "get_import_batch", map[string]any{"library_id": lib.UUID(), "batch_id": working.ID, "pending_only": true}, &detail); msg != "" {
		t.Fatal(msg)
	}
	if detail.Total != 2 || len(detail.Items) != 2 || detail.Items[0].Filename != "review.epub" || len(detail.Items[0].Candidates) != 1 ||
		detail.Items[0].Candidates[0].UUID != "book-uuid" || detail.Items[1].Book == nil ||
		detail.Items[1].Book.UUID != "another-book" || !slices.Equal(detail.Items[1].MetadataNeeded, []string{"authors"}) {
		t.Fatalf("detail: %+v", detail)
	}
	if asJSON, err := json.Marshal(detail); err != nil || strings.Contains(string(asJSON), "private-source") {
		t.Fatalf("path privacy: %s (%v)", asJSON, err)
	}
	if msg := call(t, cs, "get_import_batch", map[string]any{"library_id": lib.UUID(), "batch_id": other.ID}, nil); !strings.Contains(msg, "no import batch") {
		t.Fatalf("batch from another library: %q", msg)
	}
}
