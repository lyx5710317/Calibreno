package app

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"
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
	Sources        []readingtext.Fragment
	Material       assistantMaterial
	Access         readingai.TemplateAccess
	Template       string          `json:",omitempty"`
	Generated      int64           `json:",omitempty"`
	Coverage       readingai.Scope `json:",omitempty"`
	Edited         bool            `json:",omitempty"`
	ChapterSummary bool            `json:",omitempty"`
	noteID         string          // derived locally once, never part of a saved conversation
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
	for i, turn := range wire.Turns {
		if len(turn.Sources) == 0 || len(turn.Sources) > readingai.MaxParts || strings.TrimSpace(turn.Answer) == "" {
			return assistantThread{}, false
		}
		for _, source := range turn.Sources {
			if !source.Valid() {
				return assistantThread{}, false
			}
		}
		wire.Turns[i].noteID = localAnswer(turn).Identity()
	}
	return wire.assistantThread, len(wire.Turns) > 0
}

func (turn assistantTurn) matches(sources []readingtext.Fragment, material assistantMaterial, access readingai.TemplateAccess) bool {
	return turn.Access == access && turn.Material == material && slices.Equal(turn.Sources, sources)
}

// The provider's history contract is scoped to the same material. Changing
// an excerpt starts a new context without removing previous replies on screen.
func (th assistantThread) history(sources []readingtext.Fragment, material assistantMaterial, access readingai.TemplateAccess) []readingai.Exchange {
	start := len(th.Turns)
	for start > 0 && len(th.Turns)-start < readingai.MaxTurns {
		turn := th.Turns[start-1]
		if !turn.matches(sources, material, access) {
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
	lookup              bookLookup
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
	retry               bool

	keep          bool
	thread        assistantThread
	item          readingstate.Item
	digest        []readingtext.Fragment
	scroll        ui.ScrollState
	focusQuestion bool
	expanded      bool
	reviewDetails bool
	showModes     bool
	explicitMode  bool
	freshSummary  bool

	shelf    readingstate.ItemKind
	entries  []readingstate.Item
	removing string
	saving   bool
}

func (t *readerTools) resetAssistant() {
	t.assistantState = assistantState{mode: readingai.Explain, keep: true, access: t.access}
	t.message, t.bad = "", false
}

// Use the same material check for the composer label and for the actual
// request. A visible conversation does not imply an attached context.
func (t *readerTools) canFollowUp() bool {
	turns := t.thread.Turns
	if len(turns) == 0 || t.source.Locator == "" || t.material.Scope.IsSearch() || t.allParts || t.freshSummary {
		return false
	}
	return turns[len(turns)-1].matches(t.turnSources(), t.activeMaterial(), t.access)
}

func (t *readerTools) turnSources() []readingtext.Fragment {
	if len(t.digest) != 0 {
		return t.digest
	}
	return []readingtext.Fragment{t.source.Reviewed()}
}

func (t *readerTools) clearMaterial() {
	t.source = readingtext.Passage{}
	t.parts, t.digest, t.preview = nil, nil, nil
	t.material = assistantMaterial{}
	t.lookup = bookLookup{}
	t.allParts, t.expanded, t.showModes = false, false, false
	t.message, t.bad = "", false
	t.mode = readingai.Ask
	t.retry = false
	t.explicitMode, t.freshSummary = false, false
}

func (t *readerTools) setSources(turn assistantTurn) {
	t.clearMaterial()
	if turn.Material.Scope.IsSearch() {
		// Past search results are visible with their answer but never
		// reused as the next question's implicit reading scope.
		return
	}
	t.material = turn.Material
	sources := turn.Sources
	t.source = readingtext.Restore(sources[0])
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
	if current.Material.Scope.IsSearch() {
		t.beginLookup()
		return
	}
	t.explicitMode = true
	t.focusQuestion = true
	t.scroll.Y = math.MaxFloat32
}

func (t *readerTools) addReply(v readingai.Preview, result readingai.Answer) {
	turn := assistantTurn{Generated: time.Now().UnixNano(), Exchange: readingai.Exchange{Mode: v.Mode, Question: v.Question, Answer: result.Text}, Sources: slices.Clone(result.Context)}
	if reviewed := t.preview; reviewed != nil {
		turn.Material, turn.Access, turn.Template = reviewed.material, reviewed.access, reviewed.template
		turn.Edited = reviewed.edited
		turn.ChapterSummary = v.Mode == readingai.Summarize && reviewed.material.Scope == readingai.Chapter &&
			reviewed.material.Href != "" && !reviewed.edited
	}
	if v.Requests > 1 {
		turn.Coverage = turn.Material.Scope
		turn.Material.Scope = readingai.Digest
	}
	turn.noteID = localAnswer(turn).Identity()
	t.thread.Version = threadVersion
	t.thread.Turns = append(t.thread.Turns, turn)
	query := t.lookup.query
	t.setSources(turn)
	if turn.Material.Scope.IsSearch() {
		// Only the editable search terms survive in this window. No hits,
		// whole-book permission or previous answer accompany a new search.
		t.lookup.query = query
	}
	t.question = ""
	if len(t.thread.Turns) == 1 || t.scroll.Y >= t.scroll.MaxY-1 {
		t.scroll.Y = math.MaxFloat32
	}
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
		item.Title = shortReadingTitle(t.question)
		payload = t.question
	case readingstate.Conversation:
		if len(t.thread.Turns) == 0 {
			return
		}
		thread := t.thread
		item = t.item
		first := thread.Turns[0]
		item.Title = shortReadingTitle(first.Question)
		if item.Title == "" {
			item.Title = shortReadingTitle(assistantMode(first.Mode) + " · " + first.Sources[0].Text)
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
			t.resetAssistant()
			t.item, t.thread, t.bound = item, thread, job.sessionKey
			t.setSources(thread.Turns[len(thread.Turns)-1])
			t.scroll.Y = math.MaxFloat32
		})
	})
}

// The adapter copies a single completed turn. No link to its conversation
// is required for offline use. Old notes also stored just one turn.
func localAnswer(h assistantTurn) readingstate.NoteData {
	m := h.Material
	data := readingstate.NoteData{
		NoteVersion: 1, Sources: slices.Clone(h.Sources), Question: h.Question, Answer: h.Answer, Body: h.Answer,
		Scope: string(m.Scope), Part: m.Part, Parts: m.Parts, ChapterHref: m.Href, Template: h.Template,
		Summary: h.ChapterSummary, TemplateVersion: 1, Generated: h.Generated, Edited: h.Edited, Sample: m.Sample, Partial: m.Partial,
	}
	if h.Coverage != "" {
		data.Scope = string(h.Coverage)
	}
	return data
}

func decodeLocalNote(raw []byte, updated int64) (readingstate.NoteData, error) {
	var n readingstate.NoteData
	if json.Unmarshal(raw, &n) != nil {
		return n, readingstate.ErrInvalidNote
	}
	if n.NoteVersion == 0 {
		th, ok := decodeThread(raw)
		if !ok || len(th.Turns) != 1 {
			return n, readingstate.ErrInvalidNote
		}
		n = localAnswer(th.Turns[0])
		n.Created = updated
	}
	if !n.Valid() {
		return n, readingstate.ErrInvalidNote
	}
	return n, nil
}

func (r *bookReader) noteFromAnswer(h assistantTurn) {
	if len(h.Sources) == 0 || r.tools.bound != r.positionKey() || !r.enterNotes() {
		return
	}
	r.newNote(localAnswer(h))
	if h.Material.Scope.IsSearch() && h.Question == "" && r.notes.draft != nil {
		r.notes.draft.item.Title = assistantMode(h.Mode) + " · " + h.Material.label()
	}
}

// Deliberately re-read the active chapter. Never silently replace an
// unsent question, re-use saved grants or send on opening a summary.
func (r *bookReader) regenerateSummary() {
	b := r.notes.opened
	if b == nil || !b.data.Summary || b.key != r.positionKey() || r.notes.editing() || r.tools.cancel != nil {
		return
	}
	if b.data.ChapterHref != r.state.ActiveHref {
		r.tools.message, r.tools.bad = locales.ReadingSummaryGoFirst(), true
		return
	}
	if r.parked != nil && (r.parked.question != "" || r.parked.preview != nil || r.parked.source.Locator != "" && r.parked.expanded) {
		r.tools.message, r.tools.bad = locales.ReadingNoteBusy(), true
		return
	}
	r.toggleTools(sectionAI)
	t := &r.tools
	t.question = b.data.Template
	if t.question == "" {
		t.question = b.data.Question
	}
	r.fetchMaterial(readingai.Chapter, true, func(ctx context.Context, eval readingtext.Evaluate) ([]readingtext.Passage, error) {
		parts, err := readingtext.Read(ctx, eval, true, -1)
		if err == nil && (len(parts) == 0 || parts[0].Href != b.data.ChapterHref || parts[0].SectionOnly) {
			return nil, readingtext.ErrNoText
		}
		return parts, err
	})
}
