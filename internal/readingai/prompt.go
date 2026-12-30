package readingai

import (
	"cmp"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"dalibre/internal/readingrecord"
)

type Scope = readingrecord.Scope
type TemplateAccess = readingrecord.TemplateAccess

const (
	Chat        = readingrecord.Chat
	Selection   = readingrecord.Selection
	Page        = readingrecord.Page
	Chapter     = readingrecord.Chapter
	ChapterPart = readingrecord.ChapterPart
	Section     = readingrecord.Section
	Digest      = readingrecord.Digest
	ReadSoFar   = readingrecord.ReadSoFar
	WholeBook   = readingrecord.WholeBook
)

type PromptContext struct {
	Title, Author, Chapter, Progress string
	AllSources                       string // localized reference to the numbered materials
	Language, WordCount              string // editable output preferences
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
	// Plain chat accepts literal text, including examples of template syntax.
	if c.Scope == Chat {
		return draft, "", nil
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
		if out.Len()+len(value) > MaxQuestion*utf8.UTFMax || !utf8.ValidString(value) {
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
	case "title", "book_title":
		return c.Title, nil
	case "author":
		return c.Author, nil
	case "language":
		return cmp.Or(strings.TrimSpace(c.Language), "简体中文"), nil
	case "word_count":
		return cmp.Or(strings.TrimSpace(c.WordCount), "500"), nil
	case "chapter", "chapter_title", "chapterNumber", "chapterCount":
		if !c.Access.Contents {
			return "", ErrPermission
		}
		switch name {
		case "chapter", "chapter_title":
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
	case "progress", "reading_progress":
		if !c.Access.Position {
			return "", ErrPermission
		}
		return c.Progress, nil
	case "selection":
		if c.Scope == Selection {
			return "[1]", nil
		}
	case "page", "page_content":
		if c.Scope == Page {
			return "[1]", nil
		}
	case "chapterText", "chapter_content":
		if c.Scope == Chapter {
			return cmp.Or(c.AllSources, "全部材料"), nil
		}
	case "read_content", "book_content":
		// Search only contributes the excerpts retained in the preview.
		// Never widen the search or imply that the whole text was sent.
		if name == "read_content" && c.Scope == ReadSoFar || name == "book_content" && c.Scope == WholeBook {
			return cmp.Or(c.AllSources, "筛选后的材料"), nil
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
	case scope == Chat:
		return []Mode{Ask}, nil
	case scope == Chapter || scope == ChapterPart || scope == Section || scope == Digest:
		return []Mode{Summarize, KeyPoints, Ask}, []Mode{Explain, Translate, CloseRead}
	case scope == Page || utf8.RuneCountInString(strings.TrimSpace(text)) > 120:
		return []Mode{Explain, Summarize, CloseRead}, []Mode{Translate, KeyPoints, Ask}
	default:
		return []Mode{Explain, Translate, CloseRead}, []Mode{Summarize, KeyPoints, Ask}
	}
}
