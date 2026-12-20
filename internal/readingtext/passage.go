// Package readingtext reads an explicitly requested selection, visible page or section
// from the reader. It has no provider, credential or network dependencies.
package readingtext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	MaxText     = 8000 // Unicode code points in one passage
	MaxParts    = 32   // maximum excerpts in one frozen snapshot
	maxResponse = 2 << 20
)

var (
	ErrNoText  = errors.New("missing or invalid reader passage")
	ErrTooLong = errors.New("reader section exceeds the snapshot limit")
)

// Fragment also defines the on-disk field names used in saved citations.
type Fragment struct {
	Chapter, Locator, Text string
	Section                int    `json:",omitempty"` // 1-based spine index, local only
	Range                  string `json:",omitempty"` // original text range for optional local annotation
	Quote                  string `json:",omitempty"` // original excerpt when Text was edited or summarized
}

func (f Fragment) Valid() bool {
	return ValidLocator(f.Locator) && (f.Range == "" || ValidLocator(f.Range)) && utf8.RuneCountInString(f.Quote) <= MaxText &&
		strings.TrimSpace(f.Text) != "" && utf8.ValidString(f.Text) && utf8.RuneCountInString(f.Text) <= MaxText
}

func ValidLocator(s string) bool {
	return strings.HasPrefix(s, "epubcfi(/") && strings.HasSuffix(s, ")") && len(s) <= 16384 && !strings.ContainsAny(s, "\x00\r\n")
}

// Restore keeps a saved source tied to its original text when a reader
// edits it again in a follow-up or reopens an earlier question.
func Restore(f Fragment) Passage {
	original := f.Quote
	if original == "" {
		original = f.Text
	}
	return Passage{Fragment: f, Parts: 1, original: original}
}

// Reviewed keeps the location and original excerpt local. Only Text is
// passed to the model. Changing the draft cannot change the book quote.
func (p Passage) Reviewed() Fragment {
	f := p.Fragment
	if p.original != "" {
		f.Quote = ""
		if f.Text != p.original {
			f.Quote = p.original
		}
	}
	return f
}

type Passage struct {
	original string
	Fragment
	Part, Parts int
	// Local-only snapshot data, excluded from Fragment and the model payload.
	Href        string
	Fraction    *float64
	SectionOnly bool
}

type Evaluate func(context.Context, string) (any, error)

// Read takes a single snapshot. A part of -1 requests the current section
// in full. Selection part zero captures all parts in one read so later
// review never depends on the live selection.
func Read(ctx context.Context, evaluate Evaluate, chapter bool, part int) ([]Passage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if evaluate == nil || part < 0 && (!chapter || part != -1) {
		return nil, ErrNoText
	}
	return read(ctx, evaluate, fmt.Sprintf("globalThis.calibrenoReader?.passage(%t,%d)", chapter, part), part, !chapter && part == 0)
}

// ReadPage never falls back to the selected text or a whole section.
// The current viewport must fit a single reviewable request.
func ReadPage(ctx context.Context, evaluate Evaluate) ([]Passage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if evaluate == nil {
		return nil, ErrNoText
	}
	parts, err := read(ctx, evaluate, "globalThis.calibrenoReader?.visiblePage()", 0, false)
	if err == nil && parts[0].Parts != 1 {
		return nil, ErrNoText
	}
	return parts, err
}

// TakeSelection only accepts a single-use snapshot captured by a click in
// the reading viewport, before layout or keyboard focus can change.
func TakeSelection(ctx context.Context, evaluate Evaluate, id uint64) ([]Passage, error) {
	if id == 0 || evaluate == nil {
		return nil, ErrNoText
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return read(ctx, evaluate, fmt.Sprintf("globalThis.calibrenoReader?.takeSelection(%d)", id), 0, true)
}

func read(ctx context.Context, evaluate Evaluate, script string, part int, selection bool) ([]Passage, error) {
	v, err := evaluate(ctx, script)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	raw, _ := v.(string)
	if selection && strings.HasPrefix(strings.TrimSpace(raw), "[") {
		return decode(raw, -1)
	}
	parts, err := decode(raw, part)
	if selection && err == nil && parts[0].Parts != 1 {
		return nil, ErrNoText // an incomplete snapshot cannot be paged safely
	}
	return parts, err
}

func decode(raw string, part int) ([]Passage, error) {
	if raw == "" || len(raw) > maxResponse || !utf8.ValidString(raw) {
		return nil, ErrNoText
	}
	var parts []Passage
	if part == -1 {
		if strings.HasPrefix(strings.TrimSpace(raw), "{") {
			var problem struct{ TooLong bool }
			if json.Unmarshal([]byte(raw), &problem) == nil && problem.TooLong {
				return nil, ErrTooLong
			}
			return nil, ErrNoText
		}
		// Bound the array while decoding. An array of empty objects can
		// otherwise expand far beyond the bridge byte limit.
		dec := json.NewDecoder(strings.NewReader(raw))
		if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
			return nil, ErrNoText
		}
		for dec.More() {
			if len(parts) == MaxParts {
				return nil, ErrTooLong
			}
			p := Passage{Part: -1} // a missing part must not look like part zero
			if dec.Decode(&p) != nil {
				return nil, ErrNoText
			}
			parts = append(parts, p)
		}
		if end, err := dec.Token(); err != nil || end != json.Delim(']') || len(parts) == 0 || strings.TrimSpace(raw[dec.InputOffset():]) != "" {
			return nil, ErrNoText
		}
	} else {
		p := struct {
			Passage
			TooLong bool
		}{Passage: Passage{Part: -1}}
		if json.Unmarshal([]byte(raw), &p) != nil {
			return nil, ErrNoText
		}
		if p.TooLong {
			return nil, ErrTooLong
		}
		if p.Part != part || p.Parts <= part {
			return nil, ErrNoText
		}
		parts = []Passage{p.Passage}
	}
	for i, p := range parts {
		parts[i].original = p.Text
		parts[i].Quote = ""
		if !p.Valid() || (p.Fraction != nil && (*p.Fraction < 0 || *p.Fraction > 1)) {
			return nil, ErrNoText
		}
		if part == -1 && (p.Part != i || p.Parts != len(parts) || p.Chapter != parts[0].Chapter ||
			p.Href != parts[0].Href || p.SectionOnly != parts[0].SectionOnly) {
			return nil, ErrNoText
		}
	}
	return parts, nil
}
