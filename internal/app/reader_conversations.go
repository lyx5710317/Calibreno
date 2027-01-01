//go:build !lite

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

func (turn assistantTurn) matches(sources []readingtext.Fragment, material assistantMaterial, access readingai.TemplateAccess) bool {
	return turn.Access == access && turn.Material == material && slices.Equal(turn.Sources, sources)
}

// The provider's history contract is scoped to the same material. Changing
// an excerpt starts a new context without removing previous replies on screen.
func (th assistantThread) history(sources []readingtext.Fragment, material assistantMaterial, access readingai.TemplateAccess) []readingai.Exchange {
	start := len(th.Turns)
	for start > 0 {
		turn := th.Turns[start-1]
		if !turn.matches(sources, material, access) {
			break
		}
		start--
		if turn.ContextStart || (turn.Material.Scope.IsSearch() && len(turn.ContextRanges) == 0) {
			break
		}
	}
	var recent []readingai.Exchange
	for _, turn := range th.Turns[start:] {
		recent = append(recent, turn.Exchange)
	}
	return recent
}

type assistantState struct {
	resumeTab           bool
	inBook              bool
	more, thinking      bool
	cloudPanel          bool
	cloudFiles          []readingstate.Upload
	confirmFile         readingstate.Upload
	replacing, checking bool
	lookup              bookLookup
	bound               readingstate.Key
	source              readingtext.Passage
	material            assistantMaterial
	access              readingai.TemplateAccess
	parts               []readingtext.Passage
	allParts            bool
	question            string
	quickID, quickText  string
	parkedQuestion      bool
	pendingScope        readingai.Scope
	link                followLink
	scopeNarrowed       bool
	automatic           bool
	replaceAll          bool
	layout              *promptLayoutEditor
	composerHeight      float32
	language, wordCount string
	mode                readingai.Mode
	pending             *pendingQuestion

	streaming, progress string
	retry               bool

	keep          bool
	thread        assistantThread
	item          readingstate.Item
	digest        []readingtext.Fragment
	scroll        ui.ScrollState
	focusQuestion bool
	expanded      bool

	showModes              bool
	showScope, showPrompts bool
	confirmNew             bool
	explicitMode           bool
	freshSummary           bool

	shelf    readingstate.ItemKind
	entries  []readingstate.Item
	removing string
}

func (t *readerTools) resetAssistant() {
	// History is a reader preference, not a property of the loaded thread.
	t.assistantState = assistantState{mode: readingai.Explain, keep: t.keep, access: t.access}
	t.message, t.bad = "", false
}

// Use the same material check for the composer label and for the actual
// request. A visible conversation does not imply an attached context.
func (t *readerTools) canFollowUp() bool {
	turns := t.thread.Turns
	if t.link.turnID != "" {
		return !t.link.chapter && t.linkedTurn() != nil && t.linkedTurn().Material.Scope == readingai.ReadSoFar
	}
	if len(turns) == 0 || t.source.Locator == "" && !dialogScope(t.material.Scope) || t.material.Scope.IsSearch() || t.allParts || t.freshSummary {
		return false
	}
	return turns[len(turns)-1].matches(t.turnSources(), t.activeMaterial(), t.access)
}

func (t *readerTools) turnSources() []readingtext.Fragment {
	if dialogScope(t.material.Scope) {
		return nil
	}
	if len(t.digest) != 0 {
		return t.digest
	}
	return []readingtext.Fragment{t.source.Reviewed()}
}

func (t *readerTools) clearMaterial() {
	t.source = readingtext.Passage{}
	t.parts, t.digest, t.pending = nil, nil, nil
	t.material = assistantMaterial{}
	t.lookup = bookLookup{}
	t.quickID, t.quickText, t.pendingScope = "", "", ""
	t.scopeNarrowed = false
	t.link = followLink{}
	t.automatic, t.replaceAll = false, false
	t.parkedQuestion = false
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
	if dialogScope(turn.Material.Scope) {
		t.inBook = turn.Material.Scope == readingai.Document
		t.access = readingai.TemplateAccess{}
		return
	}
	sources := turn.Sources
	t.source = readingtext.Restore(sources[0])
	if len(sources) > 1 {
		t.digest = sources
	}
}

func (turn assistantTurn) draftQuestion() string {
	if turn.Template != "" {
		return turn.Template
	}
	return turn.Question
}

func (t *readerTools) restartQuestion(index int) {
	current := t.thread.Turns[index]
	t.setSources(current)
	t.mode, t.question = current.Mode, current.draftQuestion()
	if current.Material.Scope.IsSearch() {
		// Re-asking never opens a search form or restores a whole-book grant.
		t.pendingScope = readingai.ReadSoFar
		t.scopeNarrowed = current.Material.Scope == readingai.WholeBook
		if t.question == "" {
			t.question = assistantMode(current.Mode)
		}
	}
	t.explicitMode = true
	t.focusQuestion = true
	t.scroll.Y = math.MaxFloat32
}

func (t *readerTools) addReply(v readingai.Preview, result readingai.Answer) {
	turn := assistantTurn{Generated: time.Now().UnixNano(), Exchange: readingai.Exchange{Mode: v.Mode, Question: v.Question, Answer: result.Text}, Sources: slices.Clone(result.Context)}
	if reviewed := t.pending; reviewed != nil {
		turn.Material, turn.Access, turn.Template = reviewed.material, reviewed.access, reviewed.template
		turn.documentTag = reviewed.document
		turn.Edited = reviewed.edited
		turn.ContextStart = len(v.History) == 0
		// Standalone book presets omit earlier turns for this one request.
		// Keep the conversation available for subsequent free-form questions.
		if turn.Material.Scope == readingai.Document && (len(v.Sources) > 0 || reviewed.document.Preset != "") && len(t.thread.Turns) > 0 {
			turn.ContextStart = false
		}
		turn.ContextRanges = slices.Clone(reviewed.ranges)
		turn.ChapterSummary = v.Mode == readingai.Summarize && reviewed.material.Scope == readingai.Chapter &&
			reviewed.material.Href != "" && !reviewed.edited
	}
	if v.Requests > 1 {
		turn.Coverage = turn.Material.Scope
		turn.Material.Scope = readingai.Digest
	}
	turn.noteID = localAnswer(turn).Identity()
	if turn.Material.Scope == readingai.Document {
		t.thread.Version = documentThreadVersion
	} else if len(turn.ContextRanges) > 0 {
		t.thread.Version = linkedThreadVersion
	} else if t.thread.Version != linkedThreadVersion {
		t.thread.Version = threadVersion
	}
	t.thread.Turns = append(t.thread.Turns, turn)
	query := t.lookup.query
	continueRead := t.link.turnID != "" && !t.link.chapter && turn.Material.Scope == readingai.ReadSoFar
	t.setSources(turn)
	if continueRead {
		t.link = followLink{turnID: turn.noteID, generated: turn.Generated}
		t.pendingScope, t.explicitMode = readingai.ReadSoFar, true
	}
	if turn.Material.Scope.IsSearch() {
		// Only the editable search terms survive in this window. No hits,
		// whole-book permission or previous answer accompany a new search.
		t.lookup.query = query
	}
	t.question = ""
	t.followIfAtEnd()
}

func (t *readerTools) followIfAtEnd() {
	if t.scroll.Y >= t.scroll.MaxY-1 {
		t.scroll.Y = math.MaxFloat32
	}
}

func (r *bookReader) saveAssistantItem(kind readingstate.ItemKind) {
	t := r.assistantTools()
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
		for _, turn := range thread.Turns {
			if !turn.validRecord() {
				return
			}
		}
		if item.ID == "" {
			item.Title = conversationTitle(first.Question)
		}
		if item.Title == "" && len(first.Sources) > 0 {
			item.Title = shortReadingTitle(assistantMode(first.Mode) + " · " + first.Sources[0].Text)
		}
		payload = thread
	default:
		return
	}
	store := r.a.readers.store
	account, book := r.history.account, t.inBook
	access := r.a.access(sectionAI)
	remember := r.supportsAttachedBook()
	job := r.startFor(t)
	t.saving = true
	// The payload holds only immutable completed turns or a prompt string.
	r.a.run(func() {
		data, err := json.Marshal(payload)
		var saved readingstate.Item
		// Closing the sidebar after a completed reply must not undo a save.
		if err == nil {
			saved, err = store.SaveItem(context.Background(), job.sessionKey, kind, item, data)
			if err == nil && kind == readingstate.Conversation && remember {
				if account == "" {
					if client, e := access.bookClient(); e == nil {
						account = client.BookAccount()
					}
				}
				_ = store.RememberDialog(context.Background(), job.sessionKey, account, book, saved)
			}
		}
		job.post(true, func(t *readerTools) {
			t.saving = false
			t.followIfAtEnd()
			if err != nil {
				t.message, t.bad = locales.ReadingStorageError(), true
				if kind == readingstate.Conversation {
					t.message = locales.ReadingSaveFailed()
				}
				return
			}
			if kind == readingstate.Conversation {
				// A draft can be parked while the same conversation is
				// reopened and extended. Advance the revision and its turns
				// together, leaving the unsent question and material intact.
				if item.ID != "" {
					for i := range r.drafts {
						d := &r.drafts[i]
						if d.item == item {
							d.item, d.thread = saved, t.thread
							d.thread.Turns = slices.Clip(d.thread.Turns)
						}
					}
				}
				t.item = saved
				return
			}
			r.invalidateQuickPrompts()
			t.message = locales.ReadingSaved()
		})
	})
}

func (r *bookReader) browseAssistant(kind readingstate.ItemKind) {
	store := r.a.readers.store
	job := r.startFor(r.assistantTools())
	r.a.run(func() {
		items, err := store.ListItems(job.ctx, job.sessionKey, kind)
		var labels map[string]readingstate.ConversationLabel
		if err == nil && kind == readingstate.Conversation {
			labels, err = store.ConversationLabels(job.ctx, job.sessionKey)
		}
		job.post(true, func(t *readerTools) {
			if err != nil {
				t.message, t.bad = locales.ReadingStorageError(), true
				return
			}
			if kind == readingstate.Conversation && r.supportsAttachedBook() {
				items = slices.DeleteFunc(items, func(it readingstate.Item) bool { return labels[it.ID].Document != t.inBook })
			}
			t.shelf, t.entries, t.removing = kind, items, ""
			if kind == readingstate.Conversation {
				r.history.menu = readerListMenu{}
				r.history.labels = labels
				r.history.renaming = ""
			}
		})
	})
}

func (r *bookReader) removeAssistant(item readingstate.Item) {
	kind := r.tools.shelf
	store := r.a.readers.store
	job := r.startTool()
	r.tools.saving = true
	r.a.run(func() {
		err := store.DeleteItem(job.ctx, job.sessionKey, kind, item)
		job.post(true, func(t *readerTools) {
			t.saving = false
			if err != nil {
				t.message, t.bad = locales.ReadingStorageError(), true
				return
			}
			if item.ID == t.item.ID {
				r.parkDraft()
				book := t.inBook
				t.resetAssistant()
				t.inBook = book
				t.access = readingai.TemplateAccess{}
			}
			if kind == readingstate.Conversation {
				delete(r.history.positions, item.ID)
				for i := range r.drafts {
					if r.drafts[i].item.ID == item.ID {
						r.drafts[i].item = readingstate.Item{}
						r.drafts[i].thread = assistantThread{}
					}
				}
			}
			if kind == readingstate.Prompt {
				r.invalidateQuickPrompts()
			}
			r.browseAssistant(kind)
		})
	})
}

func (r *bookReader) openAssistantItem(item readingstate.Item) {
	r.openAssistantItemKind(r.tools.shelf, item)
}

func (r *bookReader) openAssistantItemKind(kind readingstate.ItemKind, item readingstate.Item) {
	if kind == readingstate.Conversation && item.ID == r.tools.item.ID {
		r.tools.shelf, r.tools.entries, r.tools.removing = "", nil, ""
		return
	}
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
				scope := templateScope(prompt)
				if scope == t.material.Scope && t.source.Locator != "" && !t.automatic {
					scope = ""
				}
				r.fillPrompt(t, customQuickPrefix+item.ID, prompt, readingai.Ask, scope)
				t.shelf, t.entries, t.removing = "", nil, ""
				return
			}
			r.parkDraft()
			t.resetAssistant()
			t.access = readingai.TemplateAccess{}
			t.item, t.thread, t.bound = item, thread, job.sessionKey
			t.setSources(thread.Turns[len(thread.Turns)-1])
			if t.inBook && !r.bookAvailable() {
				r.resumeDialog(false)
			}
			account, book := r.history.account, t.inBook
			if t.keep && account != "" {
				r.a.run(func() { _ = store.RememberDialog(context.Background(), job.sessionKey, account, book, item) })
			}
			t.scroll.Y = math.MaxFloat32
			if y, ok := r.history.positions[item.ID]; ok {
				t.scroll.Y = y
			}
		})
	})
}

// Save a copy without navigating away from the answer. A duplicate is
// opened, never updated with the old AI output.
func (r *bookReader) saveAnswer(h assistantTurn) {
	t := &r.tools
	if t.panel != sectionAI || t.cancel != nil || t.bound != r.positionKey() || !h.validRecord() {
		return
	}
	data := localAnswer(h)
	if _, found := r.notes.byID[data.Identity()]; found {
		r.noteFromAnswer(h)
		return
	}
	title := strings.TrimSpace(data.Question)
	if data.Preset != "" {
		title = conversationTitle(data.Question)
	}
	if title == "" && len(data.Sources) > 0 {
		title = assistantMode(h.Mode) + " · " + data.Sources[0].Text
	}
	if h.ChapterSummary && len(data.Sources) > 0 && data.Sources[0].Chapter != "" {
		title = data.Sources[0].Chapter
	}
	item := readingstate.Item{Title: shortReadingTitle(title)}
	job, store := r.startTool(), r.a.readers.store
	t.saving = true
	r.a.run(func() {
		saved, err := store.SaveNote(context.Background(), job.sessionKey, item, data)
		job.post(true, func(t *readerTools) {
			t.saving = false
			t.followIfAtEnd()
			if err != nil {
				t.message, t.bad = noteError(err), true
			} else {
				if r.notes.byID == nil {
					r.notes.byID = map[string]readingstate.Item{}
				}
				r.notes.byID[saved.ID] = saved
			}
			r.refreshNotes()
		})
	})
}

func (r *bookReader) noteFromAnswer(h assistantTurn) {
	if !h.validRecord() || r.tools.bound != r.positionKey() || !r.enterNotes() {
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
	if r.parked != nil && (r.parked.cancel != nil || r.parked.question != "" || r.parked.pending != nil || r.parked.source.Locator != "" && r.parked.expanded) {
		r.tools.message, r.tools.bad = locales.ReadingNoteBusy(), true
		return
	}
	r.history.selecting = true
	defer func() { r.history.selecting = false }()
	r.toggleTools(sectionAI)
	if r.tools.inBook {
		r.chooseBookMode(false)
	}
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
