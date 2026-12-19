package app

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingtext"
)

type bookLookup struct {
	open, whole, focus bool
	query              string
	hits               readingtext.Evidence
	include            []bool
	index              int
}

func (s *bookLookup) selected() []readingtext.Fragment {
	var picked []readingtext.Fragment
	for i, source := range s.hits.Sources {
		if s.include[i] {
			picked = append(picked, source)
		}
	}
	return picked
}

// The wider scope is a one-shot choice, including when repeating a
// previous question. Never attach a previous whole-book result implicitly.
func (t *readerTools) beginLookup() {
	query, mode := t.lookup.query, t.mode
	t.clearMaterial()
	t.lookup = bookLookup{open: true, focus: true, query: query}
	switch mode {
	case readingai.Characters, readingai.Outline, readingai.Report:
		t.mode = mode
	}
	t.scroll.Y = math.MaxFloat32
}

func (r *bookReader) searchBook() {
	t := &r.tools
	if r.closed || r.closing || t.panel != sectionAI || !t.lookup.open || t.cancel != nil || r.session == nil {
		return
	}
	query, whole, eval := t.lookup.query, t.lookup.whole, r.evaluate
	t.lookup.whole = false
	job := r.startTool()
	r.a.run(func() {
		ctx, cancel := context.WithTimeout(job.ctx, 45*time.Second)
		defer cancel()
		result, err := readingtext.Search(ctx, eval, query, whole)
		job.post(true, func(t *readerTools) {
			if err != nil || len(result.Sources) == 0 {
				t.bad = true
				switch {
				case errors.Is(err, readingtext.ErrSearchTerms):
					t.message = locales.ReadingLookupTerms()
				case err != nil:
					t.message = locales.ReadingLookupUnavailable()
				case result.Partial:
					t.message = locales.ReadingPartialHits() + " " + locales.ReadingNoHits()
				default:
					t.message = locales.ReadingNoHits()
				}
				return
			}
			s := &t.lookup
			s.open, s.hits, s.index = false, result, 0
			s.include = make([]bool, len(result.Sources))
			for i := range s.include {
				s.include[i] = true
			}
			scope := readingai.ReadSoFar
			if whole {
				scope = readingai.WholeBook
			}
			t.material = assistantMaterial{Scope: scope, Sample: strings.TrimSpace(query) == "", Partial: result.Partial}
			t.source = readingtext.Restore(result.Sources[0])
			t.bound = job.sessionKey
			t.expanded, t.explicitMode, t.focusQuestion = true, true, true
			if t.material.Sample && t.mode == readingai.Ask && strings.TrimSpace(t.question) == "" {
				t.mode = readingai.Outline
			}
			t.scroll.Y = math.MaxFloat32
		})
	})
}
