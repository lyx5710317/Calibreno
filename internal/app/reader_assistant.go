package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingservice"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
	"dalibre/internal/settings"
)

type questionPreview struct {
	request    *readingai.Prepared
	connection settings.ReadingService
	session    readingstate.Key
	material   assistantMaterial
	access     readingai.TemplateAccess
	template   string
	edited     bool
	boundary   string
	origins    []readingtext.Fragment
}

// Bind directory and progress values to the material, not the current
// live page. Only navigable TOC entries are counted. Duplicate targets
// have no unambiguous ordinal.
type assistantMaterial struct {
	Scope         readingai.Scope
	Href          string `json:",omitempty"`
	Number, Count int
	Progress      string
	Part, Parts   int
	Sample        bool `json:",omitempty"`
	Partial       bool `json:",omitempty"`
}

func (r *bookReader) describeMaterial(scope readingai.Scope, source readingtext.Passage) assistantMaterial {
	m := assistantMaterial{Scope: scope, Href: source.Href}
	if scope == readingai.Chapter && source.SectionOnly {
		m.Scope = readingai.Section
	}
	if source.Fraction != nil {
		m.Progress = fmt.Sprintf("%d%%", int(math.Round(*source.Fraction*100)))
	}
	matches := 0
	for _, entry := range r.state.TOC {
		if entry.Href == "" {
			continue
		}
		m.Count++
		if entry.Href == source.Href {
			m.Number = m.Count
			matches++
		}
	}
	if matches != 1 {
		m.Number = 0
	}
	return m
}

func (t *readerTools) activeMaterial() assistantMaterial {
	m := t.material
	if t.source.Parts > 1 && !t.allParts {
		m.Part, m.Parts = t.source.Part+1, t.source.Parts
		if m.Scope == readingai.Chapter {
			m.Scope = readingai.ChapterPart
		}
	}
	return m
}

func (r *bookReader) expandQuestion(m assistantMaterial) (string, bool) {
	t := &r.tools
	ctx := readingai.PromptContext{
		Title: r.book.Title, Author: strings.Join(r.book.Authors, ", "),
		Chapter: t.source.Chapter, Number: m.Number, Count: m.Count, Progress: m.Progress,
		Scope: m.Scope, Access: t.access, AllSources: locales.ReadingAllSources(),
	}
	question, variable, err := ctx.Expand(t.question)
	if err == nil {
		return question, true
	}
	t.bad = true
	switch err {
	case readingai.ErrPermission:
		t.message = locales.ReadingVariableAccess()
	case readingai.ErrMissingValue:
		t.message = locales.ReadingVariableMissing()
	case readingai.ErrVariable:
		t.message = locales.ReadingVariableInvalid()
	default:
		t.message = assistantError(err)
	}
	if variable != "" && utf8.RuneCountInString(variable) < 32 {
		t.message += "  {{" + variable + "}}"
	}
	return "", false
}

func (r *bookReader) stopAssistant() {
	sending := r.tools.cancel != nil && r.tools.preview != nil
	r.stopTool()
	r.tools.preview = nil
	r.tools.streaming, r.tools.progress = "", ""
	if sending {
		r.tools.message, r.tools.bad = locales.ReadingStopped(), false
		r.tools.retry = true
	}
}

func (r *bookReader) askSelection(id uint64) {
	if r.closed || r.closing || r.evaluate == nil || id == 0 {
		return
	}
	if r.tools.cancel != nil || r.notes.editing() {
		if r.tools.collapsed {
			r.toggleTools(sectionAI)
		}
		r.tools.message, r.tools.bad = locales.ReadingSelectionBusy(), true
		return
	}
	if r.tools.panel != sectionAI {
		r.toggleTools(sectionAI)
	}
	// The page has already frozen the selected text and its locator.
	r.focusReaderControls()
	r.fetchMaterial(readingai.Selection, false, func(ctx context.Context, eval readingtext.Evaluate) ([]readingtext.Passage, error) {
		return readingtext.TakeSelection(ctx, eval, id)
	})
}

func (r *bookReader) readPassage(chapter bool, part int) {
	if r.evaluate == nil || r.tools.panel != sectionAI || r.tools.cancel != nil {
		return
	}
	scope := readingai.Selection
	if chapter {
		scope = readingai.Chapter
	}
	r.fetchMaterial(scope, false, func(ctx context.Context, evaluate readingtext.Evaluate) ([]readingtext.Passage, error) {
		return readingtext.Read(ctx, evaluate, chapter, part)
	})
}

func (r *bookReader) readVisiblePage() {
	if r.evaluate == nil || r.tools.panel != sectionAI || r.tools.cancel != nil {
		return
	}
	r.fetchMaterial(readingai.Page, false, readingtext.ReadPage)
}

func (r *bookReader) fetchMaterial(scope readingai.Scope, summarize bool, read func(context.Context, readingtext.Evaluate) ([]readingtext.Passage, error)) {
	eval := r.evaluate
	// A failed replacement or cancellation must never leave the previous
	// excerpt attached to a question written for the new selection.
	if r.tools.bound != (readingstate.Key{}) && r.tools.bound != r.positionKey() {
		r.tools.resetAssistant()
		r.tools.access = readingai.TemplateAccess{}
	}
	r.tools.clearMaterial()
	job := r.startTool()
	r.a.run(func() {
		ctx, cancel := context.WithTimeout(job.ctx, 5*time.Second)
		defer cancel()
		parts, err := read(ctx, eval)
		job.post(true, func(t *readerTools) {
			if scope == readingai.Page && (err != nil || len(parts) == 0) {
				t.message, t.bad = locales.ReadingPageUnavailable(), true
				return
			}
			if errors.Is(err, readingtext.ErrTooLong) {
				t.message, t.bad = locales.ReadingChapterLimit(), true
				if scope == readingai.Selection {
					t.message = locales.ReadingLimits()
				}
				return
			}
			if err != nil || len(parts) == 0 {
				t.message, t.bad = locales.ReadingNoText(), true
				return
			}
			t.bound = job.sessionKey
			t.source, t.material = parts[0], r.describeMaterial(scope, parts[0])
			t.mode = readingai.Explain
			if scope == readingai.Chapter {
				t.mode = readingai.Summarize
			}
			if !summarize && (len(parts) == 1 || scope == readingai.Selection) && strings.TrimSpace(t.question) != "" {
				t.mode = readingai.Ask
			}
			if summarize {
				t.explicitMode, t.freshSummary = true, true
			}
			if len(parts) > 1 {
				t.parts, t.allParts = parts, scope == readingai.Chapter
			}
			t.expanded, t.focusQuestion = true, true
			t.shelf, t.entries, t.removing = "", nil, ""
			t.scroll.Y = math.MaxFloat32
		})
	})
}

func (r *bookReader) reviewQuestion() {
	t := &r.tools
	if r.closed || r.closing || t.panel != sectionAI || t.cancel != nil || t.shelf != "" {
		return
	}
	t.message, t.bad, t.retry = "", false, false
	t.preview = nil
	conf := r.a.connection(sectionAI)
	if !conf.Enabled || t.source.Locator == "" {
		t.message, t.bad = locales.ReadingNoText(), true
		return
	}
	if r.session == nil || t.bound != r.positionKey() {
		t.message, t.bad = locales.ReadingReviewExpired(), true
		return
	}
	material := t.activeMaterial()
	question, ok := r.expandQuestion(material)
	if !ok {
		return
	}
	var request *readingai.Prepared
	var origins []readingtext.Fragment
	edited := false
	ep, err := readingservice.New(conf.Endpoint, conf.Local)
	if err == nil {
		c, e := readingai.New(ep, "", conf.Model)
		err = e
		if e == nil {
			switch {
			case material.Scope.IsSearch():
				origins = t.lookup.selected()
				request, err = c.PrepareEvidence(material.Scope, t.mode, question, origins)
			case t.allParts:
				t.parts[t.source.Part] = t.source
				fragments := make([]readingtext.Fragment, len(t.parts))
				for i, part := range t.parts {
					fragments[i] = part.Reviewed()
					edited = edited || fragments[i].Quote != ""
				}
				request, err = c.PrepareChapter(question, fragments)
			default:
				sources := t.turnSources()
				edited = len(t.digest) == 0 && sources[0].Quote != ""
				var history []readingai.Exchange
				if !t.freshSummary {
					history = t.thread.history(sources, material, t.access)
				}
				request, err = c.PrepareTurn(t.mode, question, sources, history)
			}
		}
	}
	if err != nil {
		t.message, t.bad = assistantError(err), true
		return
	}
	t.preview = &questionPreview{
		request: request, connection: conf, session: t.bound, material: material, access: t.access, edited: edited, boundary: t.lookup.hits.Boundary,
	}
	t.preview.origins = origins
	if question != t.question {
		t.preview.template = t.question
	}
	t.reviewIndex, t.reviewDetails = 0, false
}

func (r *bookReader) sendQuestion() {
	t := &r.tools
	if t.preview == nil || t.cancel != nil || t.panel != sectionAI {
		return
	}
	if r.closed || r.closing || r.positionKey() != t.preview.session || t.activeMaterial() != t.preview.material || t.access != t.preview.access {
		t.preview = nil
		t.message, t.bad = locales.ReadingReviewExpired(), true
		return
	}
	access := r.a.access(sectionAI)
	if !access.config.Enabled || access.config != t.preview.connection {
		t.preview = nil
		t.message, t.bad = locales.AiChanged(), true
		return
	}
	request := t.preview.request
	limited, boundary, eval := t.preview.material.Scope == readingai.ReadSoFar, t.preview.boundary, r.evaluate
	t.streaming, t.progress = "", ""
	job := r.startTool()
	r.a.run(func() {
		if job.ctx.Err() != nil {
			return
		}
		if limited && !readingtext.WithinReadBoundary(job.ctx, eval, boundary) {
			job.post(true, func(t *readerTools) {
				t.beginLookup()
				t.message, t.bad = locales.ReadingLookupMoved(), true
			})
			return
		}
		_, key, err := access.credentials()
		var result readingai.Answer
		if err == nil {
			var prepared *readingai.Prepared
			prepared, err = request.WithKey(key)
			if err == nil {
				// Coalesce token updates so a fast stream cannot flood the UI.
				var pending strings.Builder
				var last time.Time
				result, err = prepared.SendWithProgress(job.ctx, func(s string) {
					pending.WriteString(s)
					if time.Since(last) < 60*time.Millisecond {
						return
					}
					delta := pending.String()
					pending.Reset()
					last = time.Now()
					job.post(false, func(t *readerTools) { t.streaming += delta })
				}, func(step, total int) {
					job.post(false, func(t *readerTools) {
						if step == total {
							t.progress = locales.ReadingMerging()
						} else {
							t.progress = fmt.Sprintf("%s %d / %d", locales.ReadingSummarizing(), step, total-1)
						}
					})
				})
			}
		}
		job.post(true, func(t *readerTools) {
			t.streaming, t.progress = "", ""
			if err != nil {
				t.preview = nil
				t.retry = true
				t.message, t.bad = assistantError(err), true
				return
			}
			t.addReply(request.Preview(), result)
			if t.keep {
				r.saveAssistantItem(readingstate.Conversation)
			}
		})
	})
}
