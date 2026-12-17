package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// TransferTarget is a destination and its readiness in the running app.
type TransferTarget struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Name    string   `json:"name"`
	State   string   `json:"state"`
	Reason  string   `json:"reason,omitempty"`
	Formats []string `json:"formats,omitempty"`
}

type TransferRequest struct {
	LibraryID string  `json:"library_id" jsonschema:"the current ID from get_library_context"`
	TargetID  string  `json:"target_id" jsonschema:"the destination ID from list_transfer_targets"`
	BookIDs   []int64 `json:"book_ids" jsonschema:"one to 100 distinct book IDs in the current library"`
	Format    string  `json:"format,omitempty" jsonschema:"preferred existing format, or omit to use the destination's preference"`
	RequestID string  `json:"request_id,omitempty" jsonschema:"an optional retry key; reuse with the same request to get its previous job in the current server"`
}

// TransferBookResult describes the outcome for one book in a transfer.
type TransferBookResult struct {
	BookID        int64  `json:"book_id"`
	Title         string `json:"title,omitempty"`
	Format        string `json:"format,omitempty"`
	State         string `json:"state" jsonschema:"confirmed, pending, unconfirmed, login_required, failed, duplicate, or skipped"`
	PreviousState string `json:"previous_state,omitempty" jsonschema:"for a duplicate WeRead upload: confirmed or pending"`
	Error         string `json:"error,omitempty"`
}

// TransferHost connects the jobs to the app's transfer providers.
type TransferHost interface {
	TransferTargets(ctx context.Context) ([]TransferTarget, error)
	SendBooks(ctx context.Context, request TransferRequest, report func(TransferBookResult)) error
}

var transferTools = []string{"list_transfer_targets", "send_books", "get_transfer_status"}

const (
	maxTransferBooks = 100
	maxTransferJobs  = 64
)

type transferTargets struct {
	Targets []TransferTarget `json:"targets"`
}

type transferStatus struct {
	JobID     string               `json:"job_id"`
	LibraryID string               `json:"library_id"`
	TargetID  string               `json:"target_id"`
	Target    string               `json:"target"`
	RequestID string               `json:"request_id,omitempty"`
	State     string               `json:"state"`
	Done      int                  `json:"done"`
	Total     int                  `json:"total"`
	Books     []TransferBookResult `json:"books"`
	Error     string               `json:"error,omitempty"`
}

// The server mutex protects jobs and their recorded outcomes.
type transferJob struct {
	in     TransferRequest
	status transferStatus
	cancel context.CancelFunc
}

func (j *transferJob) snapshot() transferStatus {
	out := j.status
	out.Books = slices.Clone(out.Books)
	return out
}

type transferJobID struct {
	JobID string `json:"job_id" jsonschema:"the ID returned by send_books"`
}

func (s *Server) addTransferTools() {
	sdk.AddTool(s.srv, readTool("list_transfer_targets", "Lists configured transfer destinations, their readiness and accepted formats. Use these IDs in send_books."), s.listTransferTargets)
	send := writeTool("send_books", "Starts sending books from the current library to the explicitly selected KOReader, BOOXDrop, or WeRead destination. Sends files to that destination. Check get_transfer_status for the per-book result and avoid resending pending or unconfirmed uploads.", true, false)
	send.Annotations.OpenWorldHint = boolp(true)
	sdk.AddTool(s.srv, send, s.sendBooks)
	sdk.AddTool(s.srv, readTool("get_transfer_status", "Reports progress and per-book results for a transfer job. Only confirmed means the destination acknowledged receipt."), s.getTransferStatus)
}

func (s *Server) listTransferTargets(ctx context.Context, _ *sdk.CallToolRequest, _ noIn) (*sdk.CallToolResult, transferTargets, error) {
	if !s.allowsChanges() {
		return nil, transferTargets{}, errReadOnly
	}
	targets, err := s.host.(TransferHost).TransferTargets(ctx)
	if targets == nil {
		targets = []TransferTarget{}
	}
	return nil, transferTargets{Targets: targets}, err
}

func (s *Server) sendBooks(ctx context.Context, _ *sdk.CallToolRequest, in TransferRequest) (*sdk.CallToolResult, transferStatus, error) {
	var out transferStatus
	lib, err := s.changeable()
	if err != nil {
		return nil, out, err
	}
	if in.LibraryID == "" || in.TargetID == "" || len(in.BookIDs) == 0 || len(in.BookIDs) > maxTransferBooks {
		return nil, out, errors.New("library_id, target_id and one to 100 book_ids are required")
	}
	if len(in.RequestID) > 128 {
		return nil, out, errors.New("request_id must be no longer than 128 bytes")
	}
	ids := make(map[int64]bool, len(in.BookIDs))
	for _, id := range in.BookIDs {
		if id <= 0 || ids[id] {
			return nil, out, errors.New("book_ids must be distinct positive IDs")
		}
		ids[id] = true
	}
	in.Format = strings.ToUpper(strings.TrimSpace(in.Format))
	if err := checkLibraryID(lib, in.LibraryID); err != nil {
		return nil, out, err
	}
	s.mu.Lock()
	saved, err := s.transferRetry(in)
	s.mu.Unlock()
	if saved.JobID != "" || err != nil {
		return nil, saved, err
	}

	host := s.host.(TransferHost)
	targets, err := host.TransferTargets(ctx)
	if err != nil {
		return nil, out, err
	}
	if err := ctx.Err(); err != nil {
		return nil, out, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if saved, err := s.transferRetry(in); saved.JobID != "" || err != nil {
		return nil, saved, err
	}
	if s.transferring != nil || s.converting != nil {
		return nil, out, errors.New("a transfer or conversion is already running")
	}
	index := slices.IndexFunc(targets, func(target TransferTarget) bool { return target.ID == in.TargetID })
	if index < 0 {
		return nil, out, errors.New("transfer target changed; call list_transfer_targets again")
	}
	target := targets[index]
	if target.State != "ready" {
		if target.Reason != "" {
			return nil, out, fmt.Errorf("%s: %s (%s)", target.Name, target.State, target.Reason)
		}
		return nil, out, fmt.Errorf("%s: %s", target.Name, target.State)
	}
	if in.Format != "" && len(target.Formats) > 0 && !slices.Contains(target.Formats, in.Format) {
		return nil, out, fmt.Errorf("%s does not accept %s", target.Name, in.Format)
	}
	jobCtx, cancel := context.WithCancel(context.Background())
	out = transferStatus{
		JobID: NewToken(), LibraryID: in.LibraryID, TargetID: target.ID, Target: target.Name,
		RequestID: in.RequestID, State: "queued", Total: len(in.BookIDs), Books: []TransferBookResult{},
	}
	job := &transferJob{in: in, status: out, cancel: cancel}
	s.transferring = job
	s.transfers = append(s.transfers, job)
	if len(s.transfers) > maxTransferJobs {
		s.transfers[0] = nil
		s.transfers = s.transfers[1:]
	}
	go s.runTransfer(jobCtx, host, job)
	return nil, out, nil
}

// transferRetry is called with the server mutex held, before rechecking
// readiness and again before scheduling a transfer.
func (s *Server) transferRetry(in TransferRequest) (transferStatus, error) {
	if !s.writable {
		return transferStatus{}, errReadOnly
	}
	for _, job := range s.transfers {
		if in.RequestID != "" && job.in.RequestID == in.RequestID {
			if job.in.LibraryID != in.LibraryID || job.in.TargetID != in.TargetID ||
				job.in.Format != in.Format || !slices.Equal(job.in.BookIDs, in.BookIDs) {
				return transferStatus{}, errors.New("request_id already names a different transfer")
			}
			return job.snapshot(), nil
		}
	}
	return transferStatus{}, nil
}

func (s *Server) runTransfer(ctx context.Context, host TransferHost, job *transferJob) {
	s.mu.Lock()
	err := ctx.Err()
	if err == nil {
		job.status.State = "running"
	}
	s.mu.Unlock()
	missing := make(map[int64]bool, len(job.in.BookIDs))
	for _, id := range job.in.BookIDs {
		missing[id] = true
	}
	if err == nil {
		err = host.SendBooks(ctx, job.in, func(book TransferBookResult) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if missing[book.BookID] {
				delete(missing, book.BookID)
				job.status.Books = append(job.status.Books, book)
				job.status.Done++
			}
		})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	job.cancel()
	job.cancel = nil
	s.transferring = nil
	if err != nil {
		job.status.Error = err.Error()
	}
	for _, id := range job.in.BookIDs {
		if missing[id] {
			job.status.Books = append(job.status.Books, TransferBookResult{BookID: id, State: "skipped", Error: job.status.Error})
		}
	}
	job.status.Done = len(job.status.Books)
	job.status.State = transferOutcome(job.status.Books, err)
}

func transferOutcome(books []TransferBookResult, err error) string {
	count := map[string]int{}
	for _, b := range books {
		count[b.State]++
		if b.State == "duplicate" && b.PreviousState == "pending" {
			count["pending"]++
		}
	}
	switch {
	case count["confirmed"] == len(books):
		return "succeeded"
	case count["confirmed"] > 0:
		return "partial"
	case count["pending"] > 0 || count["unconfirmed"] > 0:
		return "pending"
	case count["login_required"] > 0:
		return "login_required"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case count["duplicate"] == len(books):
		return "duplicate"
	default:
		return "failed"
	}
}

func (s *Server) getTransferStatus(_ context.Context, _ *sdk.CallToolRequest, in transferJobID) (*sdk.CallToolResult, transferStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.writable {
		return nil, transferStatus{}, errReadOnly
	}
	for _, job := range s.transfers {
		if job.status.JobID == in.JobID {
			return nil, job.snapshot(), nil
		}
	}
	return nil, transferStatus{}, errors.New("no transfer job with that ID in this server")
}
