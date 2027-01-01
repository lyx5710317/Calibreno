package app

import (
	"encoding/json"
	"slices"
	"strings"

	"dalibre/internal/readingrecord"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

// Bind directory and progress values to the material, not the current
// live page. Only navigable TOC entries are counted. Duplicate targets
// have no unambiguous ordinal.
type assistantMaterial struct {
	Scope         readingrecord.Scope
	Href          string `json:",omitempty"`
	Number, Count int
	Progress      string
	Part, Parts   int
	Sample        bool `json:",omitempty"`
	Partial       bool `json:",omitempty"`
}

// This metadata belongs to the successful turn, not to its reusable context.
// In particular a chapter path must not change what counts as the same book.
type documentTag struct {
	Preset       string `json:",omitempty"`
	Chapter      string `json:",omitempty"`
	Locator      string `json:",omitempty"`
	DocumentHref string `json:",omitempty"`
}

// Keep citation maps local. Only Exchange enters a follow-up request.
// Chapter batches retain the summaries with their original CFIs.
type assistantTurn struct {
	readingrecord.Exchange
	documentTag
	Sources        []readingtext.Fragment
	Material       assistantMaterial
	Access         readingrecord.TemplateAccess
	Template       string              `json:",omitempty"`
	Generated      int64               `json:",omitempty"`
	Coverage       readingrecord.Scope `json:",omitempty"`
	Edited         bool                `json:",omitempty"`
	ChapterSummary bool                `json:",omitempty"`
	// ContextRanges contains only local range anchors needed to recheck
	// material from earlier turns. They are never included in notes or prompts.
	ContextRanges []string `json:",omitempty"`
	ContextStart  bool     `json:",omitempty"`
	noteID        string   // derived locally once, never part of a saved conversation
}

type assistantThread struct {
	Version int
	Turns   []assistantTurn
}

const (
	threadVersion = 2
	// Older builds must not reopen and rewrite a linked conversation while
	// silently dropping the range checks attached to its earlier answers.
	linkedThreadVersion   = 3
	documentThreadVersion = 4
)

// Chat has no book material or metadata grants. In particular, an empty
// source list on a reading turn must never turn it into a plain chat.
func dialogScope(scope readingrecord.Scope) bool {
	return scope == readingrecord.Chat || scope == readingrecord.Document
}

func (turn assistantTurn) validChat() bool {
	return readingstate.ValidDocumentContext(turn.Material.Scope, turn.Preset, turn.Chapter, turn.Locator, turn.DocumentHref) &&
		len(turn.ContextRanges) == 0 && dialogScope(turn.Material.Scope) && turn.Material == (assistantMaterial{Scope: turn.Material.Scope}) && len(turn.Sources) == 0 &&
		turn.Access == (readingrecord.TemplateAccess{}) && turn.Coverage == "" && !turn.Edited && !turn.ChapterSummary &&
		(turn.Template == "" || turn.Template == turn.Question) && turn.Exchange.ValidChat()
}

func (turn assistantTurn) validRecord() bool {
	if dialogScope(turn.Material.Scope) {
		return turn.validChat()
	}
	if turn.documentTag != (documentTag{}) || dialogScope(turn.Coverage) || len(turn.Sources) == 0 || len(turn.Sources) > readingtext.MaxParts || strings.TrimSpace(turn.Answer) == "" {
		return false
	}
	if len(turn.ContextRanges) > 64 {
		return false
	}
	for _, r := range turn.ContextRanges {
		if !readingtext.ValidLocator(r) {
			return false
		}
	}
	for _, source := range turn.Sources {
		if !source.Valid() {
			return false
		}
	}
	return true
}

// Older threads shared a single citation map. Expand it in memory without
// rewriting the database. Never interpret newer records as editable threads.
func decodeThread(data []byte) (assistantThread, bool) {
	var wire struct {
		assistantThread
		Sources []readingtext.Fragment
	}
	if json.Unmarshal(data, &wire) != nil {
		return assistantThread{}, false
	}
	switch wire.Version {
	case 0:
		for i := range wire.Turns {
			if wire.Turns[i].Sources != nil || dialogScope(wire.Turns[i].Material.Scope) {
				return assistantThread{}, false
			}
			wire.Turns[i].Sources = wire.Sources
		}
		wire.Version = threadVersion
	case threadVersion, linkedThreadVersion, documentThreadVersion:
		if wire.Sources != nil {
			return assistantThread{}, false
		}
	default:
		return assistantThread{}, false
	}
	for i, turn := range wire.Turns {
		if !turn.validRecord() || (wire.Version == documentThreadVersion) != (turn.Material.Scope == readingrecord.Document) {
			return assistantThread{}, false
		}
		wire.Turns[i].noteID = localAnswer(turn).Identity()
	}
	return wire.assistantThread, len(wire.Turns) > 0
}

// The adapter copies a single completed turn. No link to its conversation
// is required for offline use. Old notes also stored just one turn.
func localAnswer(h assistantTurn) readingstate.NoteData {
	m := h.Material
	// Validate the chat mode and grants before dropping those fields.
	if (dialogScope(m.Scope) && !h.validChat()) || dialogScope(h.Coverage) {
		return readingstate.NoteData{}
	}
	data := readingstate.NoteData{
		NoteVersion: 1, Sources: slices.Clone(h.Sources), Question: h.Question, Answer: h.Answer, Body: h.Answer,
		Scope: string(m.Scope), Part: m.Part, Parts: m.Parts, ChapterHref: m.Href, Template: h.Template,
		Preset: h.Preset, Chapter: h.Chapter, Locator: h.Locator, DocumentHref: h.DocumentHref,
		Summary: h.ChapterSummary, TemplateVersion: 1, Generated: h.Generated, Edited: h.Edited, Sample: m.Sample, Partial: m.Partial,
	}
	if h.Coverage != "" {
		data.Scope = string(h.Coverage)
	}
	return data
}

func decodeLocalNote(raw []byte, updated int64) (readingstate.NoteData, error) {
	var n readingstate.NoteData
	if json.Unmarshal(raw, &n) != nil {
		return n, readingstate.ErrInvalidNote
	}
	if n.NoteVersion == 0 {
		th, ok := decodeThread(raw)
		if !ok || len(th.Turns) != 1 || dialogScope(th.Turns[0].Material.Scope) {
			return n, readingstate.ErrInvalidNote
		}
		n = localAnswer(th.Turns[0])
		n.Created = updated
	}
	if !n.Valid() {
		return n, readingstate.ErrInvalidNote
	}
	return n, nil
}
