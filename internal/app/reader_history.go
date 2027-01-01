//go:build !lite

package app

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
	"dalibre/internal/settings"
)

type readerHistory struct {
	menu          readerListMenu
	document      *readingai.BookFile
	linkedKey     readingstate.Key
	linkedService settings.ReadingService
	account       string
	selecting     bool
	desiredMode   *bool
	link          readingstate.Upload
	checkFailed   bool
	recheckBook   bool
	copied        string
	copiedUntil   time.Time

	quick                  promptQuickCache
	query, renaming, title string
	positions              map[string]float32
	labels                 map[string]readingstate.ConversationLabel
	scroll                 ui.ScrollState
}

func (t *readerTools) hasDraft() bool {
	return strings.TrimSpace(t.question) != "" || t.retry || t.lookup.open || t.expanded || (t.source.Locator != "" && !t.canFollowUp())
}

func (r *bookReader) parkDraft() {
	t := r.assistantTools()
	if t.item.ID != "" {
		if r.history.positions == nil {
			r.history.positions = map[string]float32{}
		}
		r.history.positions[t.item.ID] = t.scroll.Y
	}
	if !t.hasDraft() {
		return
	}
	draft := t.assistantState
	draft.more, draft.thinking, draft.cloudPanel, draft.replacing, draft.checking = false, false, false, false, false
	draft.confirmFile = readingstate.Upload{}
	draft.cloudFiles = nil
	// A draft can coexist with its live conversation (Ask again, templates).
	// Keep editable excerpts independent and append turns on a fresh slice.
	draft.parts = slices.Clone(draft.parts)
	draft.thread.Turns = slices.Clip(draft.thread.Turns)
	draft.shelf, draft.entries, draft.removing = "", nil, ""
	draft.confirmNew, draft.showScope, draft.showPrompts = false, false, false
	draft.layout, draft.parkedQuestion, draft.showModes = nil, false, false
	draft.access, draft.pending = readingai.TemplateAccess{}, nil
	draft.lookup.whole = false
	if draft.pendingScope == readingai.WholeBook {
		draft.pendingScope = readingai.ReadSoFar
		draft.scopeNarrowed = true
	}
	if draft.automatic && draft.material.Scope.IsSearch() {
		draft.scopeNarrowed = draft.scopeNarrowed || draft.material.Scope == readingai.WholeBook
		draft.pendingScope = readingai.ReadSoFar
		draft.automatic = false
		draft.source = readingtext.Passage{}
		draft.material = assistantMaterial{}
		draft.lookup = bookLookup{}
	}
	if draft.material.Scope.IsSearch() {
		temp := readerTools{assistantState: draft}
		temp.beginLookup()
		// Rebuilding the search cannot waive review of a failed request.
		temp.retry = draft.retry
		draft = temp.assistantState
	}
	r.drafts = append(r.drafts, draft)
}

func (r *bookReader) newConversation() {
	t := &r.tools
	if t.cancel != nil || t.panel != sectionAI {
		return
	}
	if t.hasDraft() && !t.confirmNew {
		t.shelf, t.entries, t.confirmNew = "", nil, true
		return
	}
	r.parkDraft()
	book := t.inBook
	t.resetAssistant()
	t.inBook = book
	t.focusQuestion, t.access = true, readingai.TemplateAccess{}
}

func (r *bookReader) restoreDraft(index int) {
	if index < 0 || index >= len(r.drafts) || r.tools.cancel != nil {
		return
	}
	draft := r.drafts[index]
	draft.resumeTab = false
	r.drafts = slices.Delete(r.drafts, index, index+1)
	r.parkDraft()
	t := &r.tools
	r.clearCloudActions()
	draft.keep = t.keep
	t.assistantState = draft
	t.focusQuestion, t.message, t.bad = true, "", false
	if t.inBook && !r.bookAvailable() {
		r.resumeDialog(false)
	}
}

func (r *bookReader) renameConversation(item readingstate.Item) {
	h, t := &r.history, &r.tools
	if t.cancel != nil || t.shelf != readingstate.Conversation || item.ID != h.renaming {
		return
	}
	title := shortReadingTitle(h.title)
	if title == "" {
		return
	}
	store := r.a.readers.store
	job := r.startTool()
	t.saving = true
	r.a.run(func() {
		data, err := store.LoadItem(job.ctx, job.sessionKey, readingstate.Conversation, item)
		if err == nil {
			item.Title = title
			item, err = store.SaveItem(job.ctx, job.sessionKey, readingstate.Conversation, item, data)
		}
		job.post(true, func(t *readerTools) {
			t.saving = false
			if err != nil {
				t.message, t.bad = locales.ReadingStorageError(), true
				return
			}
			if t.item.ID == item.ID {
				t.item = item
			}
			for i := range r.drafts {
				if r.drafts[i].item.ID == item.ID {
					r.drafts[i].item = item
				}
			}
			h.renaming = ""
			r.browseAssistant(readingstate.Conversation)
		})
	})
}

// Recognize built-ins only on an exact match. Titles never require an API call.
func conversationTitle(question string) string {
	q := strings.TrimSpace(question)
	if q == "" {
		return ""
	}
	if q == locales.ReadingBookPromptTimeline() {
		return locales.ReadingBookTimeline()
	}
	if q == locales.ReadingBookPromptReview() {
		return locales.ReadingBookReviewLast()
	}
	if q == locales.ReadingBookPromptReport() {
		return locales.ReadingBookReport()
	}
	if q == locales.ReadingBookPromptWhole() || q == "请在 500 字以内总结全书。说明核心主题、主线、关键转折与结局，结合不同章节的原文举例并注明章名。" {
		return locales.ReadingBookTitle()
	}
	chapter := ""
	if line, _, ok := strings.Cut(q, "\n"); ok {
		chapter, _ = strings.CutPrefix(line, locales.ReadingBookChapter()+" · ")
	}
	for _, id := range quickHome {
		if q == bookPrompt(id, chapter) {
			if chapter != "" {
				return shortReadingTitle(chapter + " · " + promptLabel(id))
			}
			return promptLabel(id)
		}
	}
	for id, p := range quickPrompts {
		if id != "explainSelection" && q == p.text() {
			return p.label()
		}
	}
	first, _, _ := strings.Cut(q, "\n")
	if len([]rune(first)) > 24 {
		if s, _, ok := strings.Cut(first, "。"); ok && len([]rune(s)) >= 6 {
			first = s
		}
	}
	return shortReadingTitle(first)
}

func conversationDate(now, stamp time.Time) string {
	day := stamp.In(now.Location()).Format(time.DateOnly)
	switch {
	case day >= now.Format(time.DateOnly):
		return locales.ReadingToday()
	case day == now.AddDate(0, 0, -1).Format(time.DateOnly):
		return locales.ReadingYesterday()
	case day >= now.AddDate(0, 0, -6).Format(time.DateOnly):
		return locales.ReadingLastWeek()
	case day >= now.AddDate(0, 0, -29).Format(time.DateOnly):
		return locales.ReadingLastMonth()
	default:
		return locales.ReadingOlder()
	}
}
