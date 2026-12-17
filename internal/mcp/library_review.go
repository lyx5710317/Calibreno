package mcp

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"dalibre/internal/batch"
	"dalibre/internal/calibre"
)

// ImportBatchReader provides snapshots from the running app's import store.
// It never recovers or changes a batch while reading it.
type ImportBatchReader interface {
	ListImportBatches(ctx context.Context, lib *calibre.Library) ([]batch.Summary, error)
	GetImportBatch(ctx context.Context, lib *calibre.Library, id string) (*batch.Batch, error)
}

const (
	defaultReviewLimit = 25
	maxReviewLimit     = 100
	maxGroupBooks      = 100
	maxBatchCandidates = 25
)

var errReviewLibraryChanged = errors.New("the open library changed; call get_library_context again")

func (s *Server) addLibraryReviewTools() {
	sdk.AddTool(s.srv, readTool("scan_duplicate_formats", "Scans the open library for byte-identical files of the same format. Returns paginated groups of book IDs without changing books. Each call performs a fresh scan."), s.scanDuplicateFormats)
	if _, ok := s.host.(ImportBatchReader); ok {
		sdk.AddTool(s.srv, readTool("list_import_batches", "Lists saved import batches in the open library, newest first. Returns counts of pending, reviewed and completed work."), s.listImportBatches)
		sdk.AddTool(s.srv, readTool("get_import_batch", "Reads a saved import batch in the open library. Lists item states, book matches and missing metadata without modifying or recovering the batch."), s.getImportBatch)
	}
}

type libraryReviewInput struct {
	LibraryID string `json:"library_id" jsonschema:"the ID returned by get_library_context"`
	Offset    int    `json:"offset,omitempty" jsonschema:"the number of matching results to skip"`
	Limit     int    `json:"limit,omitempty" jsonschema:"maximum results from 1 to 100; defaults to 25"`
}

func (s *Server) reviewLibrary(ctx context.Context, in libraryReviewInput) (*calibre.Library, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if in.LibraryID == "" {
		return nil, errors.New("library_id is required; use get_library_context first")
	}
	if in.Offset < 0 || in.Limit < 0 || in.Limit > maxReviewLimit {
		return nil, fmt.Errorf("offset must be non-negative and limit must be from 1 to %d", maxReviewLimit)
	}
	lib, err := s.library()
	if err != nil {
		return nil, err
	}
	if err := checkLibraryID(lib, in.LibraryID); err != nil {
		return nil, err
	}
	return lib, nil
}

type reviewPage struct {
	Total      int `json:"total" jsonschema:"number of matching results"`
	NextOffset int `json:"next_offset,omitempty" jsonschema:"offset for the next page when present"`
}

func (in libraryReviewInput) page(total int) (start, end int, page reviewPage) {
	limit := in.Limit
	if limit == 0 {
		limit = defaultReviewLimit
	}
	start = min(in.Offset, total)
	end = start + min(limit, total-start)
	page.Total = total
	if end < total {
		page.NextOffset = end
	}
	return start, end, page
}

type duplicateScanIn struct {
	libraryReviewInput
	Format     string `json:"format,omitempty" jsonschema:"only return groups of this format, such as EPUB"`
	BookOffset int    `json:"book_offset,omitempty" jsonschema:"skip this many book IDs within each group; use with limit=1 to page a large group"`
}

type duplicateScanGroup struct {
	Format         string  `json:"format"`
	BookIDs        []int64 `json:"book_ids"`
	BookCount      int     `json:"book_count"`
	NextBookOffset int     `json:"next_book_offset,omitempty"`
}

type duplicateScanOut struct {
	reviewPage
	LibraryID  string               `json:"library_id"`
	Books      int                  `json:"books_scanned"`
	Files      int                  `json:"files_scanned"`
	Unreadable int                  `json:"files_unreadable"`
	Groups     []duplicateScanGroup `json:"groups"`
}

func (s *Server) scanDuplicateFormats(ctx context.Context, req *sdk.CallToolRequest, in duplicateScanIn) (*sdk.CallToolResult, duplicateScanOut, error) {
	if in.BookOffset < 0 {
		return nil, duplicateScanOut{}, errors.New("book_offset must be non-negative")
	}
	lib, err := s.reviewLibrary(ctx, in.libraryReviewInput)
	if err != nil {
		return nil, duplicateScanOut{}, err
	}
	scan, cancel := context.WithCancel(ctx)
	defer cancel()
	var lastProgress time.Time
	report, err := lib.ScanDuplicates(scan, func(done, total int) {
		if s.host.Library() != lib {
			cancel()
			return
		}
		if req == nil || req.Session == nil || req.Params == nil || (done != total && time.Since(lastProgress) < time.Second) {
			return
		}
		if token := req.Params.GetProgressToken(); token != nil {
			lastProgress = time.Now()
			_ = req.Session.NotifyProgress(ctx, &sdk.ProgressNotificationParams{
				ProgressToken: token, Progress: float64(done), Total: float64(total),
			})
		}
	})
	if s.host.Library() != lib {
		return nil, duplicateScanOut{}, errReviewLibraryChanged
	}
	if err != nil {
		return nil, duplicateScanOut{}, err
	}

	format := strings.ToUpper(strings.TrimSpace(in.Format))
	groups := report.Groups
	if format != "" {
		groups = groups[:0]
		for _, group := range report.Groups {
			if group.Format == format {
				groups = append(groups, group)
			}
		}
	}
	start, end, page := in.page(len(groups))
	out := duplicateScanOut{reviewPage: page, LibraryID: in.LibraryID,
		Books: report.BooksScanned, Files: report.FilesScanned, Unreadable: len(report.Unreadable),
		Groups: make([]duplicateScanGroup, 0, end-start)}
	for _, group := range groups[start:end] {
		first := min(in.BookOffset, len(group.BookIDs))
		last := first + min(maxGroupBooks, len(group.BookIDs)-first)
		match := duplicateScanGroup{Format: group.Format, BookCount: len(group.BookIDs), BookIDs: group.BookIDs[first:last]}
		if last < len(group.BookIDs) {
			match.NextBookOffset = last
		}
		out.Groups = append(out.Groups, match)
	}
	return nil, out, ctx.Err()
}

type importBatchesIn struct {
	libraryReviewInput
	PendingOnly bool `json:"pending_only,omitempty" jsonschema:"only batches with waiting, review, missing metadata, or failed items"`
}

type importBatchIn struct {
	importBatchesIn
	BatchID string `json:"batch_id" jsonschema:"the ID returned by list_import_batches"`
}

type importBatchSummary struct {
	ID          string `json:"batch_id"`
	Source      string `json:"source,omitempty" jsonschema:"source name without an absolute path"`
	CreatedAt   string `json:"created_at"`
	Files       int    `json:"files" jsonschema:"total supported files; excludes unsupported entries"`
	Processed   int    `json:"processed"`
	Pending     int    `json:"pending"`
	Waiting     int    `json:"waiting"`
	Review      int    `json:"review"`
	Metadata    int    `json:"needs_metadata"`
	Added       int    `json:"added"`
	Formats     int    `json:"supplemented"`
	Replaced    int    `json:"replaced"`
	Duplicates  int    `json:"duplicates"`
	Skipped     int    `json:"skipped"`
	Failed      int    `json:"failed"`
	Unsupported int    `json:"unsupported"`
	Enriched    int    `json:"enriched"`
}

func summarizeImportBatch(b batch.Summary) importBatchSummary {
	return importBatchSummary{ID: b.ID, Source: displayFilename(b.Source), CreatedAt: b.Created.Format(time.RFC3339Nano),
		Files: b.Files, Processed: b.Processed, Pending: b.Pending(), Waiting: b.Waiting, Review: b.Review, Metadata: b.Metadata,
		Added: b.Added, Formats: b.Formats, Replaced: b.Replaced, Duplicates: b.Duplicates, Skipped: b.Skipped,
		Failed: b.Failed, Unsupported: b.Unsupported, Enriched: b.Enriched}
}

func displayFilename(path string) string {
	path = strings.TrimRight(path, `/\`)
	return path[strings.LastIndexAny(path, `/\`)+1:]
}

type importBatchesOut struct {
	reviewPage
	LibraryID string               `json:"library_id"`
	Batches   []importBatchSummary `json:"batches"`
}

func (s *Server) listImportBatches(ctx context.Context, _ *sdk.CallToolRequest, in importBatchesIn) (*sdk.CallToolResult, importBatchesOut, error) {
	lib, err := s.reviewLibrary(ctx, in.libraryReviewInput)
	if err != nil {
		return nil, importBatchesOut{}, err
	}
	batches, err := s.host.(ImportBatchReader).ListImportBatches(ctx, lib)
	if s.host.Library() != lib {
		return nil, importBatchesOut{}, errReviewLibraryChanged
	}
	if err != nil {
		return nil, importBatchesOut{}, err
	}
	if in.PendingOnly {
		filtered := make([]batch.Summary, 0, len(batches))
		for _, b := range batches {
			if b.Pending() > 0 {
				filtered = append(filtered, b)
			}
		}
		batches = filtered
	}
	start, end, page := in.page(len(batches))
	out := importBatchesOut{reviewPage: page, LibraryID: in.LibraryID, Batches: make([]importBatchSummary, 0, end-start)}
	for _, b := range batches[start:end] {
		out.Batches = append(out.Batches, summarizeImportBatch(b))
	}
	return nil, out, ctx.Err()
}

type importBookRef struct {
	ID   int64  `json:"book_id"`
	UUID string `json:"book_uuid,omitempty"`
}

type importCandidate struct {
	importBookRef
	ByISBN    bool   `json:"matched_by_isbn"`
	Title     string `json:"title"`
	Publisher string `json:"publisher,omitempty"`
	Published string `json:"published,omitempty"`
}

type importBatchItem struct {
	ID             string            `json:"item_id"`
	Filename       string            `json:"filename,omitempty"`
	Format         string            `json:"format,omitempty"`
	State          batch.State       `json:"state"`
	Title          string            `json:"title,omitempty"`
	Authors        []string          `json:"authors,omitempty"`
	Publisher      string            `json:"publisher,omitempty"`
	Book           *importBookRef    `json:"book,omitempty"`
	Problem        string            `json:"problem,omitempty" jsonschema:"saved problem category"`
	MetadataNeeded []string          `json:"metadata_needed,omitempty"`
	Candidates     []importCandidate `json:"candidates,omitempty"`
	CandidateCount int               `json:"candidate_count,omitempty" jsonschema:"total candidates; at most the first 25 are returned"`
}

func summarizeImportItem(i *batch.Item) importBatchItem {
	item := importBatchItem{ID: i.ID, Filename: displayFilename(i.Path), Format: i.Format, State: i.State,
		Title: i.Metadata.Title, Authors: i.Metadata.Authors, Publisher: i.Metadata.Publisher,
		Problem: i.Problem, CandidateCount: len(i.Candidates)}
	if i.Book.ID > 0 {
		item.Book = &importBookRef{ID: i.Book.ID, UUID: i.Book.UUID}
	}
	if i.NeedsMetadata() {
		for _, field := range []struct {
			name string
			need bool
		}{{"title", i.NeedTitle}, {"authors", i.NeedAuthor}, {"publisher", i.NeedPublisher}, {"languages", i.NeedLanguage}} {
			if field.need {
				item.MetadataNeeded = append(item.MetadataNeeded, field.name)
			}
		}
	}
	for _, c := range i.Candidates[:min(maxBatchCandidates, len(i.Candidates))] {
		match := importCandidate{importBookRef: importBookRef{ID: c.Book.ID, UUID: c.Book.UUID}, ByISBN: c.ByISBN, Title: c.Title, Publisher: c.Publisher}
		if !c.Pubdate.IsZero() {
			match.Published = c.Pubdate.Format(time.DateOnly)
		}
		item.Candidates = append(item.Candidates, match)
	}
	return item
}

type importBatchOut struct {
	reviewPage
	LibraryID string             `json:"library_id"`
	Batch     importBatchSummary `json:"batch"`
	Items     []importBatchItem  `json:"items"`
}

func (s *Server) getImportBatch(ctx context.Context, _ *sdk.CallToolRequest, in importBatchIn) (*sdk.CallToolResult, importBatchOut, error) {
	if strings.TrimSpace(in.BatchID) == "" {
		return nil, importBatchOut{}, errors.New("batch_id is required")
	}
	lib, err := s.reviewLibrary(ctx, in.libraryReviewInput)
	if err != nil {
		return nil, importBatchOut{}, err
	}
	b, err := s.host.(ImportBatchReader).GetImportBatch(ctx, lib, in.BatchID)
	if s.host.Library() != lib {
		return nil, importBatchOut{}, errReviewLibraryChanged
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, importBatchOut{}, errors.New("no import batch with that ID in this library")
	}
	if err != nil {
		return nil, importBatchOut{}, err
	}
	items := make([]*batch.Item, 0, len(b.Items))
	for n := range b.Items {
		item := &b.Items[n]
		if !in.PendingOnly || item.State == batch.Waiting || item.State == batch.Review || item.State == batch.Failed || item.NeedsMetadata() {
			items = append(items, item)
		}
	}
	start, end, page := in.page(len(items))
	out := importBatchOut{reviewPage: page, LibraryID: in.LibraryID, Batch: summarizeImportBatch(b.Summary()), Items: make([]importBatchItem, 0, end-start)}
	for _, item := range items[start:end] {
		out.Items = append(out.Items, summarizeImportItem(item))
	}
	return nil, out, ctx.Err()
}
