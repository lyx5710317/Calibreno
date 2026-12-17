package mcp

import (
	"context"
	"errors"
	"path/filepath"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"dalibre/internal/calibre"
)

type libraryContext struct {
	Version           string            `json:"version"`
	LibraryOpen       bool              `json:"library_open"`
	LibraryID         string            `json:"library_id,omitempty"`
	LibraryName       string            `json:"library_name,omitempty"`
	AllowsChanges     bool              `json:"allows_changes"`
	ImportBatches     bool              `json:"import_batches"`
	AIMemoryAvailable bool              `json:"ai_memory_available,omitempty"`
	Conversion        ConversionOptions `json:"conversion"`
}

func (s *Server) getLibraryContext(ctx context.Context, _ *sdk.CallToolRequest, _ noIn) (*sdk.CallToolResult, libraryContext, error) {
	out := libraryContext{Version: s.version, AllowsChanges: s.allowsChanges()}
	_, out.ImportBatches = s.host.(ImportBatchReader)
	if lib := s.host.Library(); lib != nil {
		out.LibraryOpen = true
		out.LibraryID = lib.UUID()
		out.LibraryName = filepath.Base(lib.Root)
		grant := s.currentAIMemoryGrant()
		out.AIMemoryAvailable = out.LibraryID != "" && grant != nil && grant.library == lib && s.checkMemoryScope(ctx, grant) == nil
	}
	if converter, ok := s.host.(Converter); ok {
		var err error
		out.Conversion, err = converter.ConversionOptions(ctx)
		if err != nil {
			return nil, libraryContext{}, err
		}
	} else {
		out.Conversion.Reason = "Native conversion requires a running Calibreno app."
	}
	return nil, out, nil
}

func checkLibraryID(lib *calibre.Library, id string) error {
	if id != "" && lib.UUID() != id {
		return errors.New("the open library changed; call get_library_context and find the book again")
	}
	return nil
}
