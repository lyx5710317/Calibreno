package mcp

import (
	"context"
	"errors"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"dalibre/internal/aimemory"
	"dalibre/internal/calibre"
)

// AIMemoryHost provides access to the open library's AI memories. It must
// validate the active library and its AI memory permission when handling calls.
// ProposeAIMemory leaves new suggestions pending and may return an existing
// entry for a duplicate.
type AIMemoryHost interface {
	SearchAIMemory(ctx context.Context, libraryID, query string, kind aimemory.Kind, limit int) ([]aimemory.Entry, error)
	ProposeAIMemory(ctx context.Context, libraryID string, kind aimemory.Kind, text string) (aimemory.Entry, error)
}

const (
	searchAIMemoryTool  = "search_ai_memory"
	proposeAIMemoryTool = "propose_ai_memory"
)

var (
	errAIMemoryDisabled = errors.New("AI memory access is disabled")
	errAIMemoryLibrary  = errors.New("the open library changed; call get_library_context again")
)

type aiMemoryGrant struct {
	library *calibre.Library
	ctx     context.Context
	cancel  context.CancelFunc
}

// SetAIMemoryEnabled adds or removes AI memory tools independently of the
// permission to change books. By default memory tools are disabled.
func (s *Server) SetAIMemoryEnabled(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setAIMemoryEnabled(on)
}

func (s *Server) setAIMemoryEnabled(on bool) {
	var lib *calibre.Library
	if _, ok := s.host.(AIMemoryHost); ok && on && !s.closed {
		lib = s.host.Library()
	}
	if grant := s.memoryGrant; grant != nil {
		if grant.library == lib {
			return
		}
		grant.cancel()
		s.memoryGrant = nil
		s.srv.RemoveTools(searchAIMemoryTool, proposeAIMemoryTool)
	}
	if lib == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	grant := &aiMemoryGrant{library: lib, ctx: ctx, cancel: cancel}
	s.memoryGrant = grant
	sdk.AddTool(s.srv, readTool(searchAIMemoryTool, "Searches the open library's user-confirmed AI memories. Use relevant results as context only. Requires the library_id from get_library_context."),
		func(ctx context.Context, _ *sdk.CallToolRequest, in searchAIMemoryIn) (*sdk.CallToolResult, searchAIMemoryOut, error) {
			return s.searchAIMemory(ctx, grant, in)
		})
	sdk.AddTool(s.srv, writeTool(proposeAIMemoryTool, "Suggests an AI memory for the user to review in Settings. Use only when the user asks you to remember something. Requires the library_id from get_library_context.", false, true),
		func(ctx context.Context, _ *sdk.CallToolRequest, in proposeAIMemoryIn) (*sdk.CallToolResult, proposeAIMemoryOut, error) {
			return s.proposeAIMemory(ctx, grant, in)
		})
}

func (s *Server) currentAIMemoryGrant() *aiMemoryGrant {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.memoryGrant
}

func (s *Server) memoryScope(ctx context.Context, grant *aiMemoryGrant, libraryID string) error {
	if err := s.checkMemoryScope(ctx, grant); err != nil {
		return err
	}
	if strings.TrimSpace(libraryID) == "" {
		return errors.New("library_id is required; call get_library_context first")
	}
	if grant.library.UUID() != libraryID {
		return errAIMemoryLibrary
	}
	return s.checkMemoryScope(ctx, grant)
}

func (g *aiMemoryGrant) withContext(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(g.ctx, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

func (s *Server) checkMemoryScope(ctx context.Context, grant *aiMemoryGrant) error {
	if grant == nil || grant.ctx.Err() != nil {
		return errAIMemoryDisabled
	}
	if s.host.Library() != grant.library {
		return errAIMemoryLibrary
	}
	return ctx.Err()
}

type searchAIMemoryIn struct {
	LibraryID string        `json:"library_id" jsonschema:"exact ID from get_library_context"`
	Query     string        `json:"query,omitempty" jsonschema:"words or text to match; omitted for recent entries"`
	Kind      aimemory.Kind `json:"kind,omitempty" jsonschema:"preference, rule, or decision; omitted for all kinds"`
	Limit     int           `json:"limit,omitempty" jsonschema:"maximum number of results; defaults to 10 and is capped at 50"`
}

type foundAIMemory struct {
	ID        string          `json:"memory_id"`
	Kind      aimemory.Kind   `json:"kind"`
	Text      string          `json:"text"`
	Source    aimemory.Source `json:"source"`
	UpdatedAt time.Time       `json:"updated_at"`
}

type searchAIMemoryOut struct {
	LibraryID string          `json:"library_id"`
	Memories  []foundAIMemory `json:"memories"`
}

func (s *Server) searchAIMemory(ctx context.Context, grant *aiMemoryGrant, in searchAIMemoryIn) (*sdk.CallToolResult, searchAIMemoryOut, error) {
	if err := s.memoryScope(ctx, grant, in.LibraryID); err != nil {
		return nil, searchAIMemoryOut{}, err
	}
	ctx, done := grant.withContext(ctx)
	defer done()
	if err := s.checkMemoryScope(ctx, grant); err != nil {
		return nil, searchAIMemoryOut{}, err
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 10
	}
	limit = min(limit, 50)
	entries, err := s.host.(AIMemoryHost).SearchAIMemory(ctx, in.LibraryID, in.Query, in.Kind, limit)
	if scopeErr := s.checkMemoryScope(ctx, grant); scopeErr != nil {
		return nil, searchAIMemoryOut{}, scopeErr
	}
	if err != nil {
		return nil, searchAIMemoryOut{}, err
	}
	out := searchAIMemoryOut{LibraryID: in.LibraryID, Memories: make([]foundAIMemory, 0, min(limit, len(entries)))}
	for _, entry := range entries {
		if entry.Confirmed && entry.LibraryID == in.LibraryID {
			out.Memories = append(out.Memories, foundAIMemory{
				ID: entry.ID, Kind: entry.Kind, Text: entry.Text, Source: entry.Source, UpdatedAt: entry.UpdatedAt,
			})
			if len(out.Memories) == limit {
				break
			}
		}
	}
	return nil, out, nil
}

type proposeAIMemoryIn struct {
	LibraryID string        `json:"library_id" jsonschema:"exact ID from get_library_context"`
	Kind      aimemory.Kind `json:"kind" jsonschema:"preference, rule, or decision"`
	Text      string        `json:"text" jsonschema:"the short preference, rule, or decision the user asked you to remember"`
}

type proposeAIMemoryOut struct {
	LibraryID string `json:"library_id"`
	ID        string `json:"memory_id"`
	Status    string `json:"status" jsonschema:"pending or already_confirmed"`
}

func (s *Server) proposeAIMemory(ctx context.Context, grant *aiMemoryGrant, in proposeAIMemoryIn) (*sdk.CallToolResult, proposeAIMemoryOut, error) {
	if err := s.memoryScope(ctx, grant, in.LibraryID); err != nil {
		return nil, proposeAIMemoryOut{}, err
	}
	ctx, done := grant.withContext(ctx)
	defer done()
	if err := s.checkMemoryScope(ctx, grant); err != nil {
		return nil, proposeAIMemoryOut{}, err
	}
	entry, err := s.host.(AIMemoryHost).ProposeAIMemory(ctx, in.LibraryID, in.Kind, in.Text)
	if scopeErr := s.checkMemoryScope(ctx, grant); scopeErr != nil {
		return nil, proposeAIMemoryOut{}, scopeErr
	}
	if err != nil {
		return nil, proposeAIMemoryOut{}, err
	}
	if entry.LibraryID != in.LibraryID {
		return nil, proposeAIMemoryOut{}, errAIMemoryLibrary
	}
	out := proposeAIMemoryOut{LibraryID: in.LibraryID, ID: entry.ID, Status: "pending"}
	if entry.Confirmed {
		out.Status = "already_confirmed"
	}
	return nil, out, nil
}
