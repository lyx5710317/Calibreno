package readingai

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Scope describes what the reader actually attached. A single chapter
// fragment and a summary must never grant the whole-chapter placeholder.
type Scope string

const (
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

type PromptContext struct {
	Title, Author, Chapter, Progress string
	AllSources                       string // localized reference to the numbered chapter materials
	Number, Count                    int
	Scope                            Scope
	Access                           TemplateAccess
}

var (
	ErrVariable     = errors.New("unknown or incomplete prompt variable")
	ErrMissingValue = errors.New("required prompt material is unavailable")
	ErrPermission   = errors.New("prompt metadata access is off")
)

// Expand performs a single pass. Inserted metadata cannot introduce a
// second placeholder. Text is already in sources, so refer to it once,
// even when the chapter is split into multiple provider requests.
func (c PromptContext) Expand(draft string) (string, string, error) {
	if !utf8.ValidString(draft) || utf8.RuneCountInString(draft) > MaxQuestion {
		return "", "", ErrInput
	}
	var out strings.Builder
	for {
		before, rest, found := strings.Cut(draft, "{{")
		out.WriteString(before)
		if !found {
			break
		}
		name, tail, closed := strings.Cut(rest, "}}")
		if !closed {
			return "", "", ErrVariable
		}
		name = strings.TrimSpace(name)
		value, err := c.value(name)
		if err != nil {
			return "", name, err
		}
		if strings.TrimSpace(value) == "" {
			return "", name, ErrMissingValue
		}
		if out.Len()+len(value) > MaxQuestion*utf8.UTFMax {
			return "", "", ErrInput
		}
		out.WriteString(value)
		draft = tail
	}
	if utf8.RuneCountInString(out.String()) > MaxQuestion {
		return "", "", ErrInput
	}
	return out.String(), "", nil
}

func (c PromptContext) value(name string) (string, error) {
	switch name {
	case "title":
		return c.Title, nil
	case "author":
		return c.Author, nil
	case "chapter", "chapterNumber", "chapterCount":
		if !c.Access.Contents {
			return "", ErrPermission
		}
		switch name {
		case "chapter":
			return c.Chapter, nil
		case "chapterNumber":
			if c.Number > 0 && c.Number <= c.Count {
				return strconv.Itoa(c.Number), nil
			}
		case "chapterCount":
			if c.Count > 0 {
				return strconv.Itoa(c.Count), nil
			}
		}
	case "progress":
		if !c.Access.Position {
			return "", ErrPermission
		}
		return c.Progress, nil
	case "selection":
		if c.Scope == Selection {
			return "[1]", nil
		}
	case "page":
		if c.Scope == Page {
			return "[1]", nil
		}
	case "chapterText":
		if c.Scope == Chapter {
			return c.AllSources, nil
		}
	default:
		return "", ErrVariable
	}
	return "", ErrMissingValue
}

// Recommendations only change the order of actions, never the selected
// mode, the evidence or the number of requests.
func RecommendedModes(scope Scope, text string) (primary, more []Mode) {
	switch {
	case scope == Chapter || scope == ChapterPart || scope == Section || scope == Digest:
		return []Mode{Summarize, KeyPoints, Ask}, []Mode{Explain, Translate, CloseRead}
	case scope == Page || utf8.RuneCountInString(strings.TrimSpace(text)) > 120:
		return []Mode{Explain, Summarize, CloseRead}, []Mode{Translate, KeyPoints, Ask}
	default:
		return []Mode{Explain, Translate, CloseRead}, []Mode{Summarize, KeyPoints, Ask}
	}
}
