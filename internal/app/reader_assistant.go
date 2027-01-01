//go:build !lite

package app

import (
	"cmp"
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

type pendingQuestion struct {
	request    *readingai.Prepared
	document   documentTag
	started    time.Time
	connection settings.ReadingService
	session    readingstate.Key
	material   assistantMaterial
	access     readingai.TemplateAccess
	template   string
	edited     bool
	boundary   string
	inline     bool
	origins    []readingtext.Fragment
	ranges     []string
	shortened  bool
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
	if m.Scope == readingai.Document {
		return m
	}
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
		Language: cmp.Or(strings.TrimSpace(t.language), locales.ReadingComposeDefault()), WordCount: t.wordCount,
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

func (r *bookReader) stopAssistant() { r.assistantTools().stopAssistant() }

func (t *readerTools) stopAssistant() {
	t.checking = false
	sending := t.cancel != nil && t.pending != nil
	t.stop()
	t.pending = nil
	t.streaming, t.progress = "", ""
	if sending {
		t.message, t.bad = locales.ReadingStopped(), false
		t.retry = true
	}
}

func (r *bookReader) askSelection(id uint64) {
	if r.closed || r.closing || r.evaluate == nil || id == 0 {
		return
	}
	if r.tools.cancel != nil || r.assistantTools().cancel != nil || r.notes.editing() {
		if r.tools.collapsed {
			r.toggleTools(sectionAI)
		}
		r.tools.message, r.tools.bad = locales.ReadingSelectionBusy(), true
		return
	}
	r.history.selecting = true
	defer func() { r.history.selecting = false }()
	if r.tools.panel != sectionAI {
		r.toggleTools(sectionAI)
	}
	t := &r.tools
	// A selection is a standalone question. Never attach a whole-book
	// handle to an explanation or translation initiated by highlighting text.
	if t.inBook {
		if t.layout != nil || t.pending != nil || t.confirmNew {
			t.message, t.bad = locales.ReadingSelectionBusy(), true
			return
		}
		r.chooseBookMode(false)
	}
	if t.layout != nil {
		t.message, t.bad = locales.ReadingSelectionBusy(), true
		return
	}
	r.clearCloudActions()
	t.confirmNew, t.showPrompts, t.showScope = false, false, false
	// An old automatic chapter or search task must not become an instruction
	// for an unrelated passage. Preserve manually entered questions.
	if t.isQuickPrompt(t.quickID) && (t.pendingScope != "" || t.material.Scope != readingai.Selection) {
		r.parkDraft()
		t.question, t.explicitMode = "", false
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
	r.fetchThen(scope, summarize, read, nil)
}

func (r *bookReader) fetchThen(scope readingai.Scope, summarize bool, read func(context.Context, readingtext.Evaluate) ([]readingtext.Passage, error), ready func(*readerTools)) {
	eval := r.evaluate
	// A failed replacement or cancellation must never leave the previous
	// excerpt attached to a question written for the new selection.
	if r.tools.bound != (readingstate.Key{}) && r.tools.bound != r.positionKey() {
		r.tools.resetAssistant()
		r.tools.access = readingai.TemplateAccess{}
		if ready != nil {
			return
		}
	}
	mode, explicit := r.tools.mode, r.tools.explicitMode && r.tools.source.Locator == ""
	quickID, quickText, pending, link := r.tools.quickID, r.tools.quickText, r.tools.pendingScope, r.tools.link
	r.tools.clearMaterial()
	if ready != nil {
		r.tools.pendingScope, r.tools.link = pending, link
		r.tools.mode, r.tools.explicitMode = mode, true
	}
	if mode == readingai.Characters || mode == readingai.Outline || mode == readingai.Report {
		mode = readingai.Ask
	}
	if explicit {
		r.tools.quickID, r.tools.quickText = quickID, quickText
	}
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
			if !summarize && strings.TrimSpace(t.question) != "" {
				t.mode = readingai.Ask
			}
			// Splitting a long chapter changes the request count, not the
			// selected task or whether its answer is a chapter summary.
			if explicit && !summarize && (len(parts) == 1 || scope == readingai.Selection || mode == readingai.Summarize || mode == readingai.Ask) {
				t.mode, t.explicitMode = mode, true
			}
			if summarize {
				t.explicitMode, t.freshSummary = true, true
			}
			if len(parts) > 1 {
				t.parts, t.allParts = parts, scope == readingai.Chapter
			}
			t.expanded, t.focusQuestion = false, true
			t.shelf, t.entries, t.removing = "", nil, ""
			t.scroll.Y = math.MaxFloat32
			if ready != nil {
				ready(t)
			}
		})
	})
}

func (r *bookReader) prepareQuestion() {
	t := &r.tools
	if r.closed || r.closing || t.panel != sectionAI || t.cancel != nil || t.shelf != "" {
		return
	}
	t.message, t.bad = "", false
	t.pending = nil
	conf := r.a.connection(sectionAI)
	if !conf.Enabled || t.source.Locator == "" && !dialogScope(t.material.Scope) {
		t.message, t.bad = locales.ReadingNoText(), true
		return
	}
	if r.session == nil || t.bound != r.positionKey() {
		t.message, t.bad = locales.ReadingReviewExpired(), true
		return
	}
	material := t.activeMaterial()
	question := t.question
	if material.Scope == readingai.Document {
		if !t.inBook || !r.bookAvailable() {
			t.message, t.bad = locales.ReadingBookExpired(), true
			return
		}
		if t.source.Locator != "" {
			t.message, t.bad = locales.ReadingReviewExpired(), true
			return
		}
	} else {
		var ok bool
		question, ok = r.expandQuestion(material)
		if !ok {
			return
		}
	}
	ranges, valid := t.requiredRanges()
	if !valid {
		t.expiredLink()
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
			c = c.WithEffort(r.a.settings.ReadingEffort)
			switch {
			case material.Scope == readingai.Document:
				var prior []readingai.Exchange
				if !t.independentBookPrompt() {
					prior = t.thread.history(nil, material, readingai.TemplateAccess{})
				}
				request, err = r.history.document.Prepare(question, prior, r.a.settings.ReadingEffort)
			case material.Scope == readingai.Chat:
				request, err = c.PrepareChat(question, t.thread.history(nil, material, readingai.TemplateAccess{}))
			case material.Scope.IsSearch():
				origins = t.lookup.selected()
				request, err = c.PrepareEvidence(material.Scope, t.mode, question, origins)
				if err == nil && t.link.turnID != "" {
					history := t.thread.history(origins, material, t.access)
					if len(history) == 0 || t.link.chapter {
						t.expiredLink()
						return
					}
					request, err = request.WithHistory(history)
				}
			case t.allParts || t.link.chapter:
				if !t.allParts {
					origins = t.turnSources()
				} else {
					t.parts[t.source.Part] = t.source
					origins = make([]readingtext.Fragment, len(t.parts))
					for i, part := range t.parts {
						origins[i] = part.Reviewed()
						edited = edited || origins[i].Quote != ""
					}
				}
				request, err = c.PrepareChapterTurn(t.mode, question, origins)
				if err == nil && t.link.chapter {
					request, err = request.WithPriorContext(t.linkedTurn().Exchange)
				}
			default:
				origins = t.turnSources()
				edited = len(t.digest) == 0 && origins[0].Quote != ""
				var history []readingai.Exchange
				if !t.freshSummary {
					history = t.thread.history(origins, material, t.access)
				}
				request, err = c.PrepareTurn(t.mode, question, origins, history)
			}
		}
	}
	if err != nil {
		t.message, t.bad = assistantError(err), true
		return
	}
	if t.isQuickPrompt("reviewLast") {
		if !t.canReviewBookAnswer() {
			t.message, t.bad = locales.ReadingBookReviewLimit(), true
			return
		}
		request, err = request.ReviewLast(t.lastTurn().Exchange)
		if err != nil {
			t.message, t.bad = locales.ReadingBookReviewLimit(), true
			return
		}
	}
	var shortened bool
	if t.canFollowUp() && !t.freshSummary {
		if t.isQuickPrompt("shorter") {
			h := request.Preview().History
			if len(h) == 0 || h[len(h)-1] != t.lastTurn().Exchange {
				t.message, t.bad = locales.ReadingShortenLimit(), true
				return
			}
			request, shortened = request.ShortenLast()
		} else if !t.inBook && !material.Scope.IsSearch() && material.Scope != readingai.Digest {
			request, _ = request.FocusFollowUp()
		}
	}
	t.pending = &pendingQuestion{
		ranges: ranges, shortened: shortened,
		request: request, connection: conf, session: t.bound, material: material, access: t.access, edited: edited, boundary: t.lookup.hits.Boundary,
	}
	t.pending.origins = origins
	if material.Scope == readingai.Document && t.isQuickPrompt(t.quickID) {
		switch t.quickID {
		case "book", "people", "roles", "report", "timeline":
			t.pending.document.Preset = t.quickID
		}
	}
	if !t.inBook && question != t.question {
		t.pending.template = t.question
	}
	t.retry = false
}

func (r *bookReader) sendQuestion() {
	t := &r.tools
	if t.pending == nil || t.cancel != nil || t.panel != sectionAI {
		return
	}
	if r.closed || r.closing || r.positionKey() != t.pending.session || t.activeMaterial() != t.pending.material || t.access != t.pending.access {
		t.pending = nil
		t.message, t.bad = locales.ReadingReviewExpired(), true
		return
	}
	if conf := r.a.connection(sectionAI); !conf.Enabled || conf != t.pending.connection {
		t.pending = nil
		t.message, t.bad = locales.AiChanged(), true
		return
	}
	p := t.pending
	if p.material.Scope == readingai.Document && (!t.inBook || !r.bookAvailable()) {
		t.pending = nil
		t.message, t.bad = locales.ReadingBookExpired(), true
		return
	}
	if p.material.Scope == readingai.Document && t.chapterDraft() {
		if !r.currentChapterPreset() {
			t.pending = nil
			t.bad, t.message = true, locales.ReadingReviewExpired()
			return
		}
		r.sendBookChapter(p)
		return
	}
	if len(p.ranges) > 0 || p.material.Scope == readingai.ReadSoFar {
		r.checkQuestionBoundary(p)
		return
	}
	r.dispatchQuestion(p)
}

// Return to the UI thread after the last renderer check. A reader can
// switch tabs, leave the chapter or change settings while this is pending.
func (r *bookReader) checkQuestionBoundary(p *pendingQuestion) {
	t := &r.tools
	eval, href, link, question := r.evaluate, r.state.ActiveHref, t.link, t.question
	job := r.startTool()
	r.a.run(func() {
		var read bool
		if len(p.ranges) > 0 {
			read = readingtext.RangesRead(job.ctx, eval, p.ranges)
		} else {
			read = readingtext.WithinReadBoundary(job.ctx, eval, p.boundary)
		}
		job.post(true, func(current *readerTools) {
			if current.pending != p {
				return
			}
			if current != &r.tools || current.panel != sectionAI || current.collapsed || current.link != link || current.question != question || r.state.ActiveHref != href || current.activeMaterial() != p.material || current.access != p.access || r.a.connection(sectionAI) != p.connection {
				current.dismissRequest()
				current.message, current.bad = locales.ReadingReviewExpired(), true
				return
			}
			if !read {
				if len(p.ranges) > 0 {
					current.expiredLink()
					return
				}
				if current.automatic {
					current.dismissRequest()
				} else {
					current.beginLookup()
				}
				current.message, current.bad = locales.ReadingLookupMoved(), true
				return
			}
			r.dispatchQuestion(p)
		})
	})
}

func (r *bookReader) dispatchQuestion(p *pendingQuestion) {
	t := &r.tools
	access := r.a.access(sectionAI)
	request := p.request
	t.streaming, t.progress = "", ""
	p.started = time.Now()
	job := r.startTool()
	r.a.run(func() {
		if job.ctx.Err() != nil {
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
						status, combine := locales.ReadingSummarizing(), locales.ReadingMerging()
						if t.mode == readingai.Ask {
							status, combine = locales.ReadingQuickAnalyze(), locales.ReadingQuickCombine()
						}
						if step == total {
							t.progress = combine
						} else {
							t.progress = fmt.Sprintf("%s %d / %d", status, step, total-1)
						}
					})
				})
			}
		}
		job.post(true, func(t *readerTools) {
			t.streaming, t.progress = "", ""
			if err != nil {
				t.pending = nil
				t.retry = true
				t.message, t.bad = assistantError(err), true
				if t.inBook && errors.Is(err, readingservice.Status(400)) {
					t.message = locales.ReadingBookServiceError()
				}
				return
			}
			t.addReply(request.Preview(), result)
			r.unreadReply = r.tools.panel != sectionAI
			if t.keep {
				r.saveAssistantItem(readingstate.Conversation)
			}
		})
	})
}
