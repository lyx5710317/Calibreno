// Package readingrecord defines the data shared by the assistant and the
// offline decoder for saved notes. It has no client or service dependencies.
package readingrecord

import (
	"strings"
	"unicode/utf8"
)

type Mode string

const (
	Ask         Mode = "ask"
	MaxQuestion      = 2000
)

type Exchange struct {
	Mode     Mode   `json:"mode"`
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// ValidChatQuestion enforces the same text limit for live and saved chats.
func ValidChatQuestion(question string) bool {
	return strings.TrimSpace(question) != "" && utf8.ValidString(question) && utf8.RuneCountInString(question) <= MaxQuestion
}

// ValidChat checks the conversation text shared by the offline decoder and
// the client. Callers must also check the enclosing turn's scope and sources.
func (e Exchange) ValidChat() bool {
	return e.Mode == Ask && ValidChatQuestion(e.Question) && strings.TrimSpace(e.Answer) != "" && utf8.ValidString(e.Answer)
}

// Scope describes what the reader actually attached. A single chapter
// fragment and a summary must never grant the whole-chapter placeholder.
type Scope string

const (
	Chat        Scope = "chat"
	Document    Scope = "document"
	Selection   Scope = "selection"
	Page        Scope = "page"
	Chapter     Scope = "chapter"
	ChapterPart Scope = "chapter_part"
	Section     Scope = "section"
	Digest      Scope = "digest"
	ReadSoFar   Scope = "read_so_far"
	WholeBook   Scope = "whole_book"
)

func (s Scope) IsSearch() bool { return s == ReadSoFar || s == WholeBook }

// TemplateAccess is local to the reader. Neither this type nor the table
// of contents, position key or locator is part of a provider request.
type TemplateAccess struct {
	Contents bool
	Position bool
}
