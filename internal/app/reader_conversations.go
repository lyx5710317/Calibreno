package app

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
)

// Only this structure is persisted for a chat or note. A chapter batch
// retains its summaries and original CFIs, never the entire chapter.
type assistantThread struct {
	Sources []readingai.Fragment
	Turns   []readingai.Exchange
}

type assistantState struct {
	source              passage
	chapter             bool
	parts               []passage
	allParts            bool
	question            string
	mode                readingai.Mode
	preview             *questionPreview
	reviewIndex         int
	streaming, progress string

	keep   bool
	thread assistantThread
	item   readingstate.Item
	turn   int
	answer readingai.Answer
	isNote bool

	shelf    readingstate.ItemKind
	entries  []readingstate.Item
	removing string
	saving   bool
}

func (t *readerTools) resetAssistant() {
	t.assistantState = assistantState{mode: readingai.Explain, keep: true}
	t.message, t.bad = "", false
}

func decodePassages(raw string, part int) ([]passage, bool) {
	if raw == "" || len(raw) > 2<<20 {
		return nil, false
	}
	var parts []passage
	if part == -1 {
		if strings.HasPrefix(raw, "{") {
			var problem struct{ TooLong bool }
			_ = json.Unmarshal([]byte(raw), &problem)
			return nil, problem.TooLong
		}
		if json.Unmarshal([]byte(raw), &parts) != nil || len(parts) > readingai.MaxParts {
			return nil, false
		}
	} else {
		var p passage
		if json.Unmarshal([]byte(raw), &p) != nil || p.Part != part || p.Parts <= part {
			return nil, false
		}
		parts = []passage{p}
	}
	for i, p := range parts {
		if (part == -1 && (p.Part != i || p.Parts != len(parts))) || !validSource(p.Fragment) {
			return nil, false
		}
	}
	return parts, false
}

func validSource(f readingai.Fragment) bool {
	return strings.HasPrefix(f.Locator, "epubcfi(") && strings.HasSuffix(f.Locator, ")") &&
		strings.TrimSpace(f.Text) != "" && utf8.RuneCountInString(f.Text) <= readingai.MaxText
}

func (t *readerTools) showTurn(index int) {
	t.parts, t.allParts = nil, false
	t.source = passage{Fragment: t.thread.Sources[0], Parts: 1}
	t.turn = index
	t.answer = readingai.ResolveAnswer(t.thread.Turns[index].Answer, t.thread.Sources)
}

func (t *readerTools) restartQuestion() {
	current := t.thread.Turns[t.turn]
	sources := t.thread.Sources
	t.resetAssistant()
	t.source = passage{Fragment: sources[0], Parts: 1}
	t.mode, t.question = current.Mode, current.Question
	// Keep the same digest and numbering when re-asking about a long chapter.
	if len(sources) > 1 {
		t.thread.Sources = sources
	}
}

func shortAssistantTitle(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > 48 {
		return string(runes[:47]) + "…"
	}
	return text
}

func (r *bookReader) saveAssistantItem(kind readingstate.ItemKind) {
	t := &r.tools
	if t.cancel != nil {
		return
	}
	var item readingstate.Item
	var payload any
	switch kind {
	case readingstate.Prompt:
		if strings.TrimSpace(t.question) == "" || utf8.RuneCountInString(t.question) > readingai.MaxQuestion {
			t.message, t.bad = locales.ReadingLimits(), true
			return
		}
		item.Title = shortAssistantTitle(t.question)
		payload = t.question
	case readingstate.Note, readingstate.Conversation:
		if len(t.thread.Turns) == 0 {
			return
		}
		thread := t.thread
		if kind == readingstate.Note {
			thread.Turns = []readingai.Exchange{thread.Turns[t.turn]}
		} else {
			item = t.item
		}
		first := thread.Turns[0]
		item.Title = shortAssistantTitle(first.Question)
		if item.Title == "" {
			item.Title = shortAssistantTitle(assistantMode(first.Mode) + " · " + thread.Sources[0].Text)
		}
		payload = thread
	default:
		return
	}
	store := r.a.readers.store
	job := r.startTool()
	t.saving = true
	r.a.run(func() {
		data, err := json.Marshal(payload)
		var saved readingstate.Item
		// Closing the sidebar after a completed reply must not undo a save.
		if err == nil {
			saved, err = store.SaveItem(context.Background(), job.sessionKey, kind, item, data)
		}
		job.post(true, func(t *readerTools) {
			t.saving = false
			if err != nil {
				t.message, t.bad = locales.ReadingStorageError(), true
				if kind == readingstate.Conversation {
					t.message = locales.ReadingSaveFailed()
				}
				return
			}
			if kind == readingstate.Conversation {
				t.item = saved
				return
			}
			t.message = locales.ReadingSaved()
		})
	})
}

func (r *bookReader) browseAssistant(kind readingstate.ItemKind) {
	store := r.a.readers.store
	job := r.startTool()
	r.a.run(func() {
		items, err := store.ListItems(job.ctx, job.sessionKey, kind)
		job.post(true, func(t *readerTools) {
			if err != nil {
				t.message, t.bad = locales.ReadingStorageError(), true
				return
			}
			t.shelf, t.entries, t.removing = kind, items, ""
		})
	})
}

func (r *bookReader) removeAssistant(item readingstate.Item) {
	kind := r.tools.shelf
	store := r.a.readers.store
	job := r.startTool()
	r.a.run(func() {
		err := store.DeleteItem(job.ctx, job.sessionKey, kind, item)
		job.post(true, func(t *readerTools) {
			if err != nil {
				t.message, t.bad = locales.ReadingStorageError(), true
				return
			}
			if item.ID == t.item.ID {
				t.resetAssistant()
			}
			r.browseAssistant(kind)
		})
	})
}

func (th assistantThread) valid() bool {
	if len(th.Turns) == 0 || len(th.Sources) == 0 || len(th.Sources) > readingai.MaxParts {
		return false
	}
	for _, s := range th.Sources {
		if !validSource(s) {
			return false
		}
	}
	for _, turn := range th.Turns {
		if strings.TrimSpace(turn.Answer) == "" {
			return false
		}
	}
	return true
}

func (r *bookReader) openAssistantItem(item readingstate.Item) {
	kind := r.tools.shelf
	store := r.a.readers.store
	job := r.startTool()
	r.a.run(func() {
		data, err := store.LoadItem(job.ctx, job.sessionKey, kind, item)
		var thread assistantThread
		var prompt string
		ok := err == nil
		if kind == readingstate.Prompt {
			ok = ok && json.Unmarshal(data, &prompt) == nil && strings.TrimSpace(prompt) != ""
		} else {
			ok = ok && json.Unmarshal(data, &thread) == nil && thread.valid()
		}
		job.post(true, func(t *readerTools) {
			if !ok {
				t.message, t.bad = locales.ReadingStorageError(), true
				return
			}
			if kind == readingstate.Prompt {
				t.question = prompt
				if !t.allParts {
					t.mode = readingai.Ask
				}
				t.shelf, t.entries, t.removing = "", nil, ""
				return
			}
			t.resetAssistant()
			t.item, t.thread, t.isNote = item, thread, kind == readingstate.Note
			t.mode = readingai.Ask
			t.showTurn(len(thread.Turns) - 1)
		})
	})
}
