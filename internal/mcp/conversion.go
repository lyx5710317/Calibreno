package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"dalibre/internal/bookconvert"
)

// ConversionOptions describes the native converter available to this host.
type ConversionOptions struct {
	Available bool                `json:"available"`
	Routes    map[string][]string `json:"routes,omitempty"`
	Reason    string              `json:"reason,omitempty"`
}

// ConversionRequest addresses an open library book and one of its formats.
type ConversionRequest struct {
	LibraryID    string `json:"library_id" jsonschema:"the ID returned by get_library_context"`
	BookID       int64  `json:"book_id" jsonschema:"the book ID in that library"`
	From         string `json:"from" jsonschema:"the source format of the book, such as MOBI"`
	To           string `json:"to" jsonschema:"a different format to add, such as EPUB; use EPUB for a PDF preview"`
	SourceLayout string `json:"source_layout,omitempty" jsonschema:"PDF only: horizontal or vertical-rtl"`
	PDFLanguage  string `json:"pdf_language,omitempty" jsonschema:"PDF only: auto, zh-Hant, or ja"`
	OCR          bool   `json:"ocr,omitempty" jsonschema:"PDF only: force recognition of scanned pages"`
	Pages        []int  `json:"pages,omitempty" jsonschema:"PDF preview only: up to 20 unique 1-based pages in ascending order; previews save recognition without adding a format"`
}

// Converter runs a native conversion while the app has the library open.
type Converter interface {
	ConversionOptions(ctx context.Context) (ConversionOptions, error)
	ConvertBook(ctx context.Context, request ConversionRequest, progress func(done, total int)) (bookconvert.Result, error)
}

var conversionTools = []string{"convert_book", "get_conversion_job", "cancel_conversion_job"}

const maxConversionJobs = 64

type conversionStatus struct {
	JobID     string              `json:"job_id"`
	State     string              `json:"state" jsonschema:"queued, running, cancelling, succeeded, failed, or cancelled"`
	LibraryID string              `json:"library_id"`
	BookID    int64               `json:"book_id"`
	From      string              `json:"from"`
	To        string              `json:"to"`
	Preview   bool                `json:"preview"`
	Done      int                 `json:"done"`
	Total     int                 `json:"total" jsonschema:"number of pages when known; zero when unavailable"`
	Result    *bookconvert.Result `json:"result,omitempty"`
	Error     string              `json:"error,omitempty"`
}

// conversionJob's state is guarded by the server mutex.
type conversionJob struct {
	status conversionStatus
	cancel context.CancelFunc
}

func (j *conversionJob) stop() {
	if j.cancel != nil {
		j.status.State = "cancelling"
		j.cancel()
	}
}

type conversionJobID struct {
	JobID string `json:"job_id" jsonschema:"the ID returned by convert_book"`
}

func (s *Server) addConversionTools() {
	convert := writeTool("convert_book", "Starts native conversion of a book in the open library. A full conversion adds a new format, keeping the original and existing formats. A PDF preview recognizes only the requested pages and saves their checkpoints. Use get_library_context for available routes and get_conversion_job for progress and results.", false, false)
	// An EPUB to AZW3 conversion can download its converter on first use.
	convert.Annotations.OpenWorldHint = boolp(true)
	sdk.AddTool(s.srv, convert, s.convertBook)
	sdk.AddTool(s.srv, readTool("get_conversion_job", "Gets the state, progress and result of a native conversion started by convert_book."), s.getConversionJob)
	sdk.AddTool(s.srv, writeTool("cancel_conversion_job", "Requests cancellation of a native conversion; previously saved PDF pages remain available.", false, true), s.cancelConversionJob)
}

func (s *Server) convertBook(ctx context.Context, _ *sdk.CallToolRequest, in ConversionRequest) (*sdk.CallToolResult, conversionStatus, error) {
	var out conversionStatus
	lib, err := s.changeable()
	if err != nil {
		return nil, out, err
	}
	if in.LibraryID == "" || in.BookID <= 0 {
		return nil, out, errors.New("library_id and a positive book_id are required")
	}
	if err := checkLibraryID(lib, in.LibraryID); err != nil {
		return nil, out, err
	}
	in.From = strings.ToUpper(strings.TrimSpace(in.From))
	in.To = strings.ToUpper(strings.TrimSpace(in.To))
	if len(in.Pages) > 0 && (in.From != "PDF" || in.To != "EPUB" || len(in.Pages) > 20) {
		return nil, out, errors.New("pages requires PDF to EPUB and accepts up to 20 pages")
	}
	converter := s.host.(Converter)
	opts, err := converter.ConversionOptions(ctx)
	if err != nil {
		return nil, out, err
	}
	if !opts.Available {
		return nil, out, fmt.Errorf("native conversion is unavailable: %s", opts.Reason)
	}
	if in.From == in.To || !slices.Contains(opts.Routes[in.From], in.To) {
		return nil, out, fmt.Errorf("unsupported conversion: %s to %s", in.From, in.To)
	}
	if err := ctx.Err(); err != nil {
		return nil, out, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.writable {
		return nil, out, errReadOnly
	}
	if s.converting != nil {
		return nil, out, errors.New("a native conversion is already running")
	}
	if s.transferring != nil {
		return nil, out, errors.New("a transfer is already running")
	}
	// The job outlives this tool call. Permission changes and explicit
	// cancellation can stop it.
	jobCtx, cancel := context.WithCancel(context.Background())
	out = conversionStatus{
		JobID: NewToken(), State: "queued", LibraryID: in.LibraryID,
		BookID: in.BookID, From: in.From, To: in.To, Preview: len(in.Pages) > 0,
	}
	job := &conversionJob{status: out, cancel: cancel}
	s.converting = job
	s.conversions = append(s.conversions, job)
	if len(s.conversions) > maxConversionJobs {
		s.conversions[0] = nil
		s.conversions = s.conversions[1:]
	}
	go s.runConversion(jobCtx, converter, job, in)
	return nil, out, nil
}

func (s *Server) runConversion(ctx context.Context, converter Converter, job *conversionJob, in ConversionRequest) {
	var result bookconvert.Result
	s.mu.Lock()
	err := ctx.Err()
	if err == nil {
		job.status.State = "running"
	}
	s.mu.Unlock()
	if err == nil {
		result, err = converter.ConvertBook(ctx, in, func(done, total int) {
			s.mu.Lock()
			job.status.Done, job.status.Total = done, total
			s.mu.Unlock()
		})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	job.cancel()
	job.cancel = nil
	s.converting = nil
	switch {
	case err == nil:
		job.status.State, job.status.Result = "succeeded", &result
	case errors.Is(err, context.Canceled):
		job.status.State = "cancelled"
	default:
		job.status.State, job.status.Error = "failed", err.Error()
	}
}

func (s *Server) getConversionJob(_ context.Context, _ *sdk.CallToolRequest, in conversionJobID) (*sdk.CallToolResult, conversionStatus, error) {
	return s.conversionJob(in.JobID, false)
}

func (s *Server) cancelConversionJob(_ context.Context, _ *sdk.CallToolRequest, in conversionJobID) (*sdk.CallToolResult, conversionStatus, error) {
	return s.conversionJob(in.JobID, true)
}

func (s *Server) conversionJob(id string, cancel bool) (*sdk.CallToolResult, conversionStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.writable {
		return nil, conversionStatus{}, errReadOnly
	}
	for _, job := range s.conversions {
		if job.status.JobID == id {
			if cancel {
				job.stop()
			}
			return nil, job.status, nil
		}
	}
	return nil, conversionStatus{}, errors.New("no conversion job with that ID in this server")
}
