//go:build !lite

package app

import (
	"context"
	"strings"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

func (t *readerTools) onQuestionEdit(before, text string) {
	t.question = text
	if text == before {
		return
	}
	t.parkedQuestion = false
	if t.pendingScope == "" && !t.automatic {
		return
	}
	// Selection events can precede the next frame. A full replacement
	// cancels implicit book access even if the two questions start alike.
	t.releaseAutomaticSource()
	scope := t.pendingScope
	variable := strings.HasPrefix(t.quickID, customQuickPrefix) || templateScope(before) != ""
	if t.replaceAll || strings.TrimSpace(text) == "" || variable && templateScope(text) != scope {
		t.clearMaterial()
		return
	}
	// Also handle replacements made without a selection event.
	old := []rune(before)
	k := min(4, len(old))
	if !variable && k > 0 && !strings.HasPrefix(text, string(old[:k])) && !strings.HasSuffix(text, string(old[len(old)-k:])) {
		t.clearMaterial()
	}
}

// A confirmation snapshots one read. Once dismissed, the next submit must
// resolve the current position again. A manually attached quote stays put.
func (t *readerTools) releaseAutomaticSource() {
	if !t.automatic || t.source.Locator == "" {
		return
	}
	scope := t.material.Scope
	if scope == readingai.Section {
		scope = readingai.Chapter
	}
	id, draft, mode, replace := t.quickID, t.quickText, t.mode, t.replaceAll
	narrowed, link := t.scopeNarrowed, t.link
	t.clearMaterial()
	t.quickID, t.quickText, t.mode, t.replaceAll = id, draft, mode, replace
	t.scopeNarrowed, t.link = narrowed, link
	t.pendingScope, t.explicitMode = scope, true
}

func (t *readerTools) dismissRequest() {
	t.pending = nil
	if !t.retry {
		t.releaseAutomaticSource()
	}
}

// Resolve only explicit material variables. Natural-language questions never
// cause an implicit book search. Conflicting variables fail in Expand.
func templateScope(text string) readingai.Scope {
	for _, chunk := range strings.Split(text, "{{")[1:] {
		key, _, ok := strings.Cut(chunk, "}}")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "selection":
			return readingai.Selection
		case "page", "page_content":
			return readingai.Page
		case "chapterText", "chapter_content":
			return readingai.Chapter
		case "read_content":
			return readingai.ReadSoFar
		case "book_content":
			return readingai.WholeBook
		}
	}
	return ""
}

// Single point of entry for Send, Retry and Enter.
// Read sources only for this submit. A completed local read is not a grant
// to send from another tab, a different draft or a changed connection.
func (r *bookReader) submitComposer() {
	r.resolveSubmission(r.finishComposer)
}

func (r *bookReader) resolveSubmission(readyToSend func()) {
	t := &r.tools
	if r.closed || r.closing || r.session == nil || t.panel != sectionAI || t.cancel != nil || t.pending != nil || t.confirmNew || t.shelf != "" || t.layout != nil || t.lookup.open || t.cloudPanel || t.confirmFile.Reference != "" {
		return
	}
	conf := r.a.connection(sectionAI)
	if !conf.Enabled {
		return
	}
	if strings.TrimSpace(t.question) == "" && (t.source.Locator == "" || t.mode == readingai.Ask) {
		t.message, t.bad = locales.ReadingComposeNoText(), true
		return
	}
	if t.bound != (readingstate.Key{}) && t.bound != r.positionKey() {
		t.message, t.bad = locales.ReadingReviewExpired(), true
		return
	}
	if t.inBook {
		if !r.bookAvailable() {
			t.message, t.bad = locales.ReadingBookExpired(), true
			return
		}
		if strings.Contains(t.question, "【"+locales.ReadingBookChapter()+"】") {
			t.message, t.bad = locales.ReadingBookMissingChapter(), true
			return
		}
		t.bound = r.positionKey()
		t.material = assistantMaterial{Scope: readingai.Document}
		t.access = readingai.TemplateAccess{}
		t.mode = readingai.Ask
		readyToSend()
		return
	}

	if !t.retry {
		t.releaseAutomaticSource()
	}
	ranges, ok := t.requiredRanges()
	if !ok {
		t.expiredLink()
		return
	}
	if len(ranges) > 0 {
		question, access, href, link, scope, eval := t.question, t.access, r.state.ActiveHref, t.link, t.pendingScope, r.evaluate
		job := r.startTool()
		r.a.run(func() {
			read := readingtext.RangesRead(job.ctx, eval, ranges)
			job.post(true, func(current *readerTools) {
				if current != &r.tools || current.panel != sectionAI || current.collapsed || current.question != question || current.access != access || current.link != link || current.pendingScope != scope || r.a.connection(sectionAI) != conf || href != r.state.ActiveHref {
					current.message, current.bad = locales.ReadingReviewExpired(), true
					return
				}
				if !read {
					current.expiredLink()
					return
				}
				r.prepareComposer(readyToSend)
			})
		})
		return
	}
	r.prepareComposer(readyToSend)
}

func (r *bookReader) prepareComposer(readyToSend func()) {
	t := &r.tools
	conf := r.a.connection(sectionAI)
	scope := t.pendingScope
	if scope == "" {
		if t.source.Locator == "" {
			t.bound = r.positionKey()
			t.material = assistantMaterial{Scope: readingai.Chat}
			t.mode, t.access = readingai.Ask, readingai.TemplateAccess{}
		}
		readyToSend()
		return
	}
	if r.evaluate == nil {
		t.message, t.bad = locales.ReadingNoText(), true
		return
	}
	question, access, href := t.question, t.access, r.state.ActiveHref
	ready := func(current *readerTools) {
		current.expanded = false
		current.automatic = true
		if current != &r.tools || current.panel != sectionAI || current.collapsed || current.question != question || current.pendingScope != scope || current.access != access || conf != r.a.connection(sectionAI) || (scope == readingai.Chapter && href != r.state.ActiveHref) {
			current.source = readingtext.Passage{}
			current.material = assistantMaterial{}
			current.lookup = bookLookup{}
			current.parts, current.allParts = nil, false
			current.message, current.bad = locales.ReadingReviewExpired(), true
			return
		}
		current.pendingScope = ""
		readyToSend()
	}
	switch scope {
	case readingai.ReadSoFar, readingai.WholeBook:
		if t.link.turnID != "" {
			if !t.reuseReadSources() {
				t.expiredLink()
				return
			}
			ready(t)
		} else {
			r.searchThen(ready)
		}
	case readingai.Page:
		r.fetchThen(scope, false, readingtext.ReadPage, ready)
	case readingai.Chapter, readingai.Selection:
		chapter := scope == readingai.Chapter
		index := 0
		if chapter {
			index = -1
		}
		r.fetchThen(scope, false, func(ctx context.Context, eval readingtext.Evaluate) ([]readingtext.Passage, error) {
			return readingtext.Read(ctx, eval, chapter, index)
		}, ready)
	}
}

func (r *bookReader) finishComposer() {
	t := &r.tools
	r.prepareQuestion()
	p := t.pending
	if p == nil {
		return
	}
	v := p.request.Preview()
	// A multi-request job or broader reading range is called out in one
	// compact line at the bottom, never in an automatic source editor.
	if v.Requests > 1 || t.scopeNarrowed || p.material.Scope == readingai.WholeBook || p.material.Scope == readingai.Section || p.material.Partial || t.source.Parts > 1 {
		p.inline = true
		return
	}
	r.sendQuestion()
}
