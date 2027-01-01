//go:build !lite

package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

// The review action references the entire book. Don't offer it for a
// chapter-only reply or attach it to a different book or conversation.
func (t *readerTools) canReviewBookAnswer() bool {
	last := t.lastTurn()
	return t.inBook && last != nil && last.Material.Scope == readingai.Document && last.Chapter == "" && t.canFollowUp()
}

// A standalone full-book reading should not copy mistakes from earlier answers.
// Only exact, unedited presets opt out of the conversation for this one turn.
func (t *readerTools) independentBookPrompt() bool {
	switch t.quickID {
	case "timeline", "report", "book", "roles":
		return t.inBook && t.isQuickPrompt(t.quickID)
	}
	return false
}

// A chapter prompt is editable. Never silently substitute the page currently
// on screen for a chapter the reader named or selected before turning a page.
func (t *readerTools) chapterDraft() bool {
	switch t.quickID {
	case "chapter", "foreshadow", "annotate":
		return t.inBook && t.isQuickPrompt(t.quickID)
	}
	return false
}

func (r *bookReader) currentChapterPreset() bool {
	t := &r.tools
	return t.chapterDraft() && r.evaluate != nil && r.state.ActiveHref != "" && t.question != bookPrompt(t.quickID, "") &&
		t.question == r.documentPrompt(t.quickID)
}

// The book is already connected. Read one local snapshot on Send so neither
// later chapters nor earlier answers appear in the chapter-only request.
func (r *bookReader) sendBookChapter(p *pendingQuestion) {
	href, eval, book := r.state.ActiveHref, r.evaluate, r.history.document
	job := r.startTool()
	r.a.run(func() {
		ctx, cancel := context.WithTimeout(job.ctx, 5*time.Second)
		defer cancel()
		parts, err := readingtext.Read(ctx, eval, true, -1)
		job.post(true, func(t *readerTools) {
			if t.pending != p {
				return
			}
			if t != &r.tools || t.panel != sectionAI || t.collapsed || !r.currentChapterPreset() ||
				t.question != p.request.Preview().Question || r.state.ActiveHref != href ||
				!r.bookAvailable() || r.history.document != book || p.connection != r.a.connection(sectionAI) {
				t.pending = nil
				t.bad, t.message = true, locales.ReadingReviewExpired()
				return
			}
			chapter := r.documentChapter()
			if err != nil || len(parts) == 0 || parts[0].SectionOnly || parts[0].Href != href ||
				!readingstate.ValidDocumentContext(p.material.Scope, t.quickID, chapter, parts[0].Locator, href) {
				t.pending = nil
				t.bad, t.message = true, locales.ReadingNoText()
				if errors.Is(err, readingtext.ErrTooLong) {
					t.message = locales.ReadingChapterLimit()
				}
				return
			}
			text := make([]string, len(parts))
			for i, part := range parts {
				text[i] = part.Text
			}
			request, err := p.request.WithBookChapter(strings.Join(text, "\n"))
			if err != nil {
				t.pending = nil
				t.bad, t.message = true, assistantError(err)
				return
			}
			p.request = request
			p.document = documentTag{Preset: t.quickID, Chapter: chapter, Locator: parts[0].Locator, DocumentHref: href}
			r.dispatchQuestion(p)
		})
	})
}
