package mcp

import "slices"

// readTools are the tools every agent gets.
var readTools = []string{"get_library_context", "search_books", "get_book", "list_facets", "list_book_types", "preview_book_updates", "scan_duplicate_formats"}

// Group is a kind of tool, as Settings lists them.
type Group int

const (
	// ReadGroup searches and reads the library; agents always have it.
	ReadGroup Group = iota
	// ChangeGroup changes the library, while changes are allowed.
	ChangeGroup
	// SourceGroup is Get books' sources and the metadata plugins, while
	// changes are allowed.
	SourceGroup
	// PluginGroup writes, adds and tries plugins, while changes are
	// allowed.
	PluginGroup
	// ConversionGroup runs native conversion jobs while changes are allowed.
	ConversionGroup
	// ImportGroup inspects batches stored by the running app.
	ImportGroup
	// TransferGroup sends books when changes are allowed.
	TransferGroup
)

// Tools are the names of a group's tools, in the order Settings lists
// them.
func Tools(g Group) []string {
	switch g {
	case ChangeGroup:
		return slices.Clone(writeTools)
	case SourceGroup:
		return slices.Clone(sourceTools)
	case PluginGroup:
		return slices.Clone(pluginTools)
	case ConversionGroup:
		return slices.Clone(conversionTools)
	case ImportGroup:
		return []string{"list_import_batches", "get_import_batch"}
	case TransferGroup:
		return slices.Clone(transferTools)
	}
	return slices.Clone(readTools)
}
