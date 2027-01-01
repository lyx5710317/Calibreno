package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

// A match is a local navigation aid, never material for a later prompt.
// Rebuild from the original answer on reopening a thread or an offline note.
// Neither the answer nor a stored note can supply a trusted locator.
type readerQuotes struct {
	key     readingstate.Key
	answers map[string]*quoteAnswer
	wanted  []*quoteAnswer
	scan    *quoteScan
}

type quoteAnswer struct {
	text           string
	candidates     []readingtext.Quote
	seen, checked  bool
	prefix, markup string
	links          []readingtext.Fragment
}

type quoteScan struct {
	cancel  context.CancelFunc
	answers []*quoteAnswer
}

func (q *readerQuotes) reset() {
	if q.scan != nil {
		q.scan.cancel()
	}
	*q = readerQuotes{}
}

// Collect only completed book replies actually rendered in the current pane.
// Both the unedited note body and its expanded original can use the same entry.
func (r *bookReader) renderBookAnswer(c *ui.Context, text string) {
	if r.session == nil || r.closed || r.closing || r.evaluate == nil || r.state.Status != readerReady {
		renderReadingAnswer(c, text, nil, nil)
		return
	}
	key := r.positionKey()
	q := &r.quotes
	if q.key != key || q.answers == nil {
		q.reset()
		q.key = key
		q.answers = make(map[string]*quoteAnswer)
	}
	a := q.answers[text]
	if a == nil {
		a = &quoteAnswer{text: text, candidates: readingtext.AnswerQuotes(text)}
		a.checked = len(a.candidates) == 0
		q.answers[text] = a
	}
	if !a.seen && !a.checked {
		q.wanted = append(q.wanted, a)
	}
	a.seen = true
	if len(a.links) == 0 {
		renderReadingAnswer(c, text, nil, nil)
		return
	}
	renderLinkedAnswer(c, text, a.markup, a.prefix, a.links, func(src readingtext.Fragment) {
		if !r.closed && !r.closing && r.positionKey() == key && r.quotes.answers[text] == a {
			r.visitQuote(src)
		}
	})
}

// Prioritize the newest reply. Batch nearby turns and deduplicate the same
// literal across them, so reopening history need not scan once per message.
func (r *bookReader) finishQuoteFrame() {
	q := &r.quotes
	if q.answers == nil {
		return
	}
	wanted := q.wanted
	q.wanted = nil
	if q.scan != nil {
		stillVisible := false
		for _, a := range q.scan.answers {
			stillVisible = stillVisible || a.seen
		}
		if !stillVisible {
			q.scan.cancel()
			q.scan = nil
		}
	}
	for text, a := range q.answers {
		if !a.seen {
			delete(q.answers, text)
		}
		a.seen = false
	}
	if len(q.answers) == 0 || r.closing || r.closed || r.positionKey() != q.key {
		q.reset()
		return
	}
	if q.scan != nil || len(wanted) == 0 {
		return
	}

	var terms []readingtext.Quote
	ids := make(map[string]int)
	job := &quoteScan{}
	for i := len(wanted) - 1; i >= 0; i-- {
		a := wanted[i]
		if len(terms)+len(a.candidates) > readingtext.MaxQuotes {
			break
		}
		for _, candidate := range a.candidates {
			key := candidate.Key()
			if _, found := ids[key]; !found {
				ids[key] = len(terms)
				terms = append(terms, candidate)
			}
		}
		job.answers = append(job.answers, a)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	job.cancel = cancel
	q.scan = job
	eval, key := r.evaluate, q.key
	r.a.run(func() {
		defer cancel()
		matches, err := readingtext.MatchQuotes(ctx, eval, terms)
		r.a.post(func() {
			if r.closed || r.closing || r.positionKey() != key || r.quotes.scan != job {
				return
			}
			r.quotes.scan = nil
			for _, a := range job.answers {
				if r.quotes.answers[a.text] != a {
					continue
				}
				// A failed or timed-out scan leaves ordinary text for this view.
				// Don't start an endless retry on every redraw.
				a.checked = true
				if err == nil {
					a.linkQuotes(ids, matches)
				}
			}
			if r.win != nil {
				r.win.Invalidate()
			}
		})
	})
}

// Only generate link destinations here. Existing [1] or Markdown supplied
// by a model must not become a link to a different passage by coincidence.
func (a *quoteAnswer) linkQuotes(ids map[string]int, matches map[int]readingtext.Fragment) {
	var b strings.Builder
	last := 0
	for _, candidate := range a.candidates {
		id, ok := ids[candidate.Key()]
		src, found := matches[id]
		if !ok || !found {
			continue
		}
		if last == 0 {
			a.prefix = "#book-" + rand.Text() + "-"
		}
		b.WriteString(a.text[last:candidate.End])
		a.links = append(a.links, src)
		fmt.Fprintf(&b, "[【%d】](%s%d)", len(a.links), a.prefix, len(a.links))
		last = candidate.End
	}
	if last != 0 {
		b.WriteString(a.text[last:])
		a.markup = readingMarkdown(b.String(), 0)
	}
}

func (r *bookReader) reportCitationError() {
	t := r.assistantTools()
	if r.tools.panel == sectionNotes {
		t = &r.tools
	} else if t.panel != sectionAI && !t.collapsed {
		return
	}
	t.message, t.bad = locales.ReadingNoCitation(), true
}

func (r *bookReader) visitQuote(src readingtext.Fragment) {
	if !src.Valid() || src.Range == "" {
		r.reportCitationError()
		return
	}
	if t := &r.tools; t.bad && t.message == locales.ReadingNoCitation() {
		t.message, t.bad = "", false
	}
	// The reader rechecks the exact range before it moves the viewport.
	args, _ := json.Marshal([]string{src.Locator, src.Range, src.Text})
	r.action("visitQuote(..." + string(args) + ")")
}
