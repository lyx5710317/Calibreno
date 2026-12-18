package app

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

// Keep citation maps local. Only Exchange enters a follow-up request.
// Chapter batches retain the summaries with their original CFIs.
type assistantTurn struct {
	readingai.Exchange
	Sources  []readingtext.Fragment
	Material assistantMaterial
	Access   readingai.TemplateAccess
	Template string `json:",omitempty"`
}

type assistantThread struct {
	Version int
	Turns   []assistantTurn
}

const threadVersion = 2

// Older threads shared a single citation map. Expand it in memory without
// rewriting the database. Never interpret newer records as editable threads.
func decodeThread(data []byte) (assistantThread, bool) {
	var wire struct {
		assistantThread
		Sources []readingtext.Fragment
	}
	if json.Unmarshal(data, &wire) != nil {
		return assistantThread{}, false
	}
	switch wire.Version {
	case 0:
		for i := range wire.Turns {
			if wire.Turns[i].Sources != nil {
				return assistantThread{}, false
			}
			wire.Turns[i].Sources = wire.Sources
		}
		wire.Version = threadVersion
	case threadVersion:
		if wire.Sources != nil {
			return assistantThread{}, false
		}
	default:
		return assistantThread{}, false
	}
	for _, turn := range wire.Turns {
		if len(turn.Sources) == 0 || len(turn.Sources) > readingai.MaxParts || strings.TrimSpace(turn.Answer) == "" {
			return assistantThread{}, false
		}
		for _, source := range turn.Sources {
			if !source.Valid() {
				return assistantThread{}, false
			}
		}
	}
	return wire.assistantThread, len(wire.Turns) > 0
}

// The provider's history contract is scoped to the same material. Changing
// an excerpt starts a new context without removing previous replies on screen.
func (th assistantThread) history(sources []readingtext.Fragment, material assistantMaterial, access readingai.TemplateAccess) []readingai.Exchange {
	start := len(th.Turns)
	for start > 0 && len(th.Turns)-start < readingai.MaxTurns {
		turn := th.Turns[start-1]
		if turn.Access != access || turn.Material != material || !slices.Equal(turn.Sources, sources) {
			break
		}
		start--
	}
	var recent []readingai.Exchange
	for _, turn := range th.Turns[start:] {
		recent = append(recent, turn.Exchange)
	}
	return recent
}

type assistantState struct {
	bound               readingstate.Key
	source              readingtext.Passage
	material            assistantMaterial
	access              readingai.TemplateAccess
	parts               []readingtext.Passage
	allParts            bool
	question            string
	mode                readingai.Mode
	preview             *questionPreview
	reviewIndex         int
	streaming, progress string

	keep          bool
	thread        assistantThread
	item          readingstate.Item
	digest        []readingtext.Fragment
	note          *assistantThread
	scroll        ui.ScrollState
	focusQuestion bool
	expanded      bool
	reviewDetails bool
	showModes     bool
	explicitMode  bool

	shelf    readingstate.ItemKind
	entries  []readingstate.Item
	removing string
	saving   bool
}

func (t *readerTools) resetAssistant() {
	t.assistantState = assistantState{mode: readingai.Explain, keep: true, access: t.access}
	t.message, t.bad = "", false
}

func (t *readerTools) clearMaterial() {
	t.source = readingtext.Passage{}
	t.parts, t.digest, t.preview = nil, nil, nil
	t.material = assistantMaterial{}
	t.allParts, t.expanded, t.showModes = false, false, false
	t.message, t.bad = "", false
	t.mode = readingai.Ask
	t.explicitMode = false
}

func (t *readerTools) setSources(turn assistantTurn) {
	t.clearMaterial()
	t.material = turn.Material
	sources := turn.Sources
	t.source = readingtext.Passage{Fragment: sources[0], Parts: 1}
	if len(sources) > 1 {
		t.digest = sources
	}
}

func (t *readerTools) restartQuestion(index int) {
	current := t.thread.Turns[index]
	t.setSources(current)
	t.mode, t.question = current.Mode, current.Question
	if current.Template != "" {
		t.question = current.Template
	}
	t.explicitMode = true
	t.focusQuestion = true
	t.scroll.Y = math.MaxFloat32
}

func (t *readerTools) addReply(v readingai.Preview, result readingai.Answer) {
	turn := assistantTurn{Exchange: readingai.Exchange{Mode: v.Mode, Question: v.Question, Answer: result.Text}, Sources: slices.Clone(result.Context)}
	if reviewed := t.preview; reviewed != nil {
		turn.Material, turn.Access, turn.Template = reviewed.material, reviewed.access, reviewed.template
	}
	if v.Requests > 1 {
		turn.Material.Scope = readingai.Digest
	}
	t.thread.Version = threadVersion
	t.thread.Turns = append(t.thread.Turns, turn)
	t.setSources(turn)
	t.question = ""
	if len(t.thread.Turns) == 1 || t.scroll.Y >= t.scroll.MaxY-1 {
		t.scroll.Y = math.MaxFloat32
	}
}

func shortAssistantTitle(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > 48 {
		return string(runes[:47]) + "…"
	}
	return text
}

func (r *bookReader) saveAssistantItem(kind readingstate.ItemKind, index int) {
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
			if index < 0 || index >= len(thread.Turns) {
				return
			}
			thread.Turns = []assistantTurn{thread.Turns[index]}
		} else {
			item = t.item
		}
		first := thread.Turns[0]
		item.Title = shortAssistantTitle(first.Question)
		if item.Title == "" {
			item.Title = shortAssistantTitle(assistantMode(first.Mode) + " · " + first.Sources[0].Text)
		}
		payload = thread
	default:
		return
	}
	store := r.a.readers.store
	job := r.startTool()
	t.saving = true
	// The payload holds only immutable completed turns or a prompt string.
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
		} else if ok {
			thread, ok = decodeThread(data)
		}
		job.post(true, func(t *readerTools) {
			if !ok {
				t.message, t.bad = locales.ReadingStorageError(), true
				return
			}
			if kind == readingstate.Prompt {
				t.question, t.focusQuestion = prompt, true
				if !t.allParts {
					t.mode = readingai.Ask
				}
				t.shelf, t.entries, t.removing = "", nil, ""
				return
			}
			if kind == readingstate.Note {
				t.note = &thread
				return
			}
			t.resetAssistant()
			t.item, t.thread, t.bound = item, thread, job.sessionKey
			t.setSources(thread.Turns[len(thread.Turns)-1])
			t.scroll.Y = math.MaxFloat32
		})
	})
}
