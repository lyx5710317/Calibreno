package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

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
}

func (r *bookReader) stopAssistant() {
	r.stopTool()
	r.tools.preview = nil
	r.tools.streaming, r.tools.progress = "", ""
}

func (r *bookReader) askSelection(id uint64) {
	if r.closed || r.closing || r.evaluate == nil || id == 0 {
		return
	}
	if r.tools.cancel != nil {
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
	r.fetchMaterial(false, func(ctx context.Context, eval readingtext.Evaluate) ([]readingtext.Passage, error) {
		return readingtext.TakeSelection(ctx, eval, id)
	})
}

func (r *bookReader) readPassage(chapter bool, part int) {
	if r.evaluate == nil || r.tools.panel != sectionAI || r.tools.cancel != nil {
		return
	}
	r.fetchMaterial(chapter, func(ctx context.Context, evaluate readingtext.Evaluate) ([]readingtext.Passage, error) {
		return readingtext.Read(ctx, evaluate, chapter, part)
	})
}

func (r *bookReader) fetchMaterial(chapter bool, read func(context.Context, readingtext.Evaluate) ([]readingtext.Passage, error)) {
	eval := r.evaluate
	// A failed replacement or cancellation must never leave the previous
	// excerpt attached to a question written for the new selection.
	r.tools.clearMaterial()
	job := r.startTool()
	r.a.run(func() {
		ctx, cancel := context.WithTimeout(job.ctx, 5*time.Second)
		defer cancel()
		parts, err := read(ctx, eval)
		job.post(true, func(t *readerTools) {
			if errors.Is(err, readingtext.ErrTooLong) {
				t.message, t.bad = locales.ReadingChapterLimit(), true
				return
			}
			if err != nil || len(parts) == 0 {
				t.message, t.bad = locales.ReadingNoText(), true
				return
			}
			t.source, t.chapter = parts[0], chapter
			t.mode = readingai.Explain
			if strings.TrimSpace(t.question) != "" {
				t.mode = readingai.Ask
			}
			if chapter {
				t.mode = readingai.Summarize
			}
			if len(parts) > 1 {
				t.parts, t.allParts = parts, true
			}
			t.expanded, t.focusQuestion = true, true
			t.shelf, t.entries, t.note, t.removing = "", nil, nil, ""
			t.scroll.Y = math.MaxFloat32
		})
	})
}

func (r *bookReader) reviewQuestion() {
	t := &r.tools
	if t.panel != sectionAI || t.cancel != nil || t.note != nil || t.shelf != "" {
		return
	}
	t.message, t.bad = "", false
	t.preview = nil
	conf := r.a.connection(sectionAI)
	if !conf.Enabled || t.source.Locator == "" {
		t.message, t.bad = locales.ReadingNoText(), true
		return
	}
	var request *readingai.Prepared
	ep, err := readingservice.New(conf.Endpoint, conf.Local)
	if err == nil {
		c, e := readingai.New(ep, "", conf.Model)
		err = e
		if e == nil {
			switch {
			case t.allParts:
				t.parts[t.source.Part] = t.source
				fragments := make([]readingtext.Fragment, len(t.parts))
				for i, part := range t.parts {
					fragments[i] = part.Fragment
				}
				request, err = c.PrepareChapter(t.question, fragments)
			default:
				sources := t.digest
				if len(sources) == 0 {
					sources = []readingtext.Fragment{t.source.Fragment}
				}
				request, err = c.PrepareTurn(t.mode, t.question, sources, t.thread.history(sources))
			}
		}
	}
	if err != nil {
		t.message, t.bad = assistantError(err), true
		return
	}
	t.preview = &questionPreview{request: request, connection: conf}
	t.reviewIndex, t.reviewDetails = 0, false
}

func (r *bookReader) sendQuestion() {
	t := &r.tools
	if t.preview == nil || t.cancel != nil || t.panel != sectionAI {
		return
	}
	access := r.a.access(sectionAI)
	if !access.config.Enabled || access.config != t.preview.connection {
		t.preview = nil
		t.message, t.bad = locales.AiChanged(), true
		return
	}
	request := t.preview.request
	t.streaming, t.progress = "", ""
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
					job.post(false, func(t *readerTools) { t.progress = fmt.Sprintf("%d / %d", step, total) })
				})
			}
		}
		job.post(true, func(t *readerTools) {
			t.preview = nil
			t.streaming, t.progress = "", ""
			if err != nil {
				t.message, t.bad = assistantError(err), true
				return
			}
			t.addReply(request.Preview(), result)
			if t.keep {
				r.saveAssistantItem(readingstate.Conversation, 0)
			}
		})
	})
}
