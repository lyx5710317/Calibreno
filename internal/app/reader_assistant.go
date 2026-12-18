package app

import (
	"context"
	"errors"
	"fmt"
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

func (r *bookReader) readPassage(chapter bool, part int) {
	if r.evaluate == nil || r.tools.panel != sectionAI || r.tools.cancel != nil {
		return
	}
	eval := r.evaluate
	job := r.startTool()
	r.a.run(func() {
		ctx, cancel := context.WithTimeout(job.ctx, 5*time.Second)
		defer cancel()
		parts, err := readingtext.Read(ctx, eval, chapter, part)
		job.post(true, func(t *readerTools) {
			if errors.Is(err, readingtext.ErrTooLong) {
				t.message, t.bad = locales.ReadingChapterLimit(), true
				return
			}
			if err != nil || len(parts) == 0 {
				t.message, t.bad = locales.ReadingNoText(), true
				return
			}
			draft, mode := t.question, t.mode
			t.resetAssistant()
			t.source, t.chapter = parts[0], chapter
			if chapter {
				t.mode = readingai.Summarize
			}
			if len(parts) > 1 {
				t.parts = parts
				t.allParts = true
			}
			if part >= 0 && draft != "" {
				t.question, t.mode = draft, mode
			}
		})
	})
}

func (r *bookReader) reviewQuestion() {
	t := &r.tools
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
			case len(t.thread.Sources) > 0:
				request, err = c.PrepareTurn(t.mode, t.question, t.thread.Sources, t.thread.Turns)
			case t.allParts:
				t.parts[t.source.Part] = t.source
				fragments := make([]readingtext.Fragment, len(t.parts))
				for i, part := range t.parts {
					fragments[i] = part.Fragment
				}
				request, err = c.PrepareChapter(t.question, fragments)
			default:
				request, err = c.Prepare(t.mode, t.question, []readingtext.Fragment{t.source.Fragment})
			}
		}
	}
	if err != nil {
		t.message, t.bad = assistantError(err), true
		return
	}
	t.preview = &questionPreview{request: request, connection: conf}
	t.reviewIndex = 0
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
			v := request.Preview()
			t.thread.Sources = result.Context
			t.thread.Turns = append(t.thread.Turns, readingai.Exchange{Mode: v.Mode, Question: v.Question, Answer: result.Text})
			t.showTurn(len(t.thread.Turns) - 1)
			t.question, t.mode = "", readingai.Ask
			if t.keep {
				r.saveAssistantItem(readingstate.Conversation)
			}
		})
	})
}
