//go:build !lite

package app

import (
	"slices"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingtext"
)

// A link exists only after an explicit choice in the prompt menu. Restoring
// a conversation does not itself reattach a search or a whole-book grant.
type followLink struct {
	turnID    string
	generated int64
	chapter   bool
}

func (t *readerTools) lastTurn() *assistantTurn {
	if len(t.thread.Turns) == 0 {
		return nil
	}
	return &t.thread.Turns[len(t.thread.Turns)-1]
}

// Reading a previous answer may depend on more than the passages cited in
// its final text. Check every range that supplied it, including earlier links.
func (t *readerTools) linkRanges(chapter bool) []string {
	last := t.lastTurn()
	if last == nil || last.noteID == "" || last.Access != t.access || last.Edited {
		return nil
	}
	switch last.Material.Scope {
	case readingai.Selection, readingai.Page, readingai.Chapter, readingai.ChapterPart, readingai.Section, readingai.Digest:
		if !chapter || last.Coverage == readingai.WholeBook {
			return nil
		}
	case readingai.ReadSoFar:
	default:
		return nil
	}
	ranges := slices.Clone(last.ContextRanges)
	for _, src := range last.Sources {
		if !readingtext.ValidLocator(src.Range) {
			return nil
		}
		if !slices.Contains(ranges, src.Range) {
			ranges = append(ranges, src.Range)
		}
	}
	if len(ranges) > 64 {
		return nil
	}
	return ranges
}

func (t *readerTools) canLink(chapter bool) bool {
	return (t.source.Locator == "" || t.canFollowUp()) && !t.lookup.open && t.layout == nil && !t.freshSummary && len(t.linkRanges(chapter)) > 0
}

// A parked draft can coexist with a newer revision of the same conversation.
// Never silently substitute the newer reply for the one the reader chose.
func (t *readerTools) linkedTurn() *assistantTurn {
	last := t.lastTurn()
	if t.link.turnID == "" || last == nil || last.noteID != t.link.turnID || last.Generated != t.link.generated || last.Access != t.access {
		return nil
	}
	return last
}

func (r *bookReader) linkQuestion(chapter bool) {
	t := &r.tools
	if r.closed || r.closing || t.panel != sectionAI || t.cancel != nil || t.confirmNew || t.pending != nil || !t.canLink(chapter) {
		return
	}
	link := followLink{turnID: t.lastTurn().noteID, generated: t.lastTurn().Generated, chapter: chapter}
	id, scope, draft := "followRead", readingai.ReadSoFar, locales.ReadingLinkSearchText()
	if chapter {
		id, scope, draft = "linkChapter", readingai.Chapter, locales.ReadingLinkChapterText()
	}
	r.fillPrompt(t, id, draft, readingai.Ask, scope)
	t.link = link
}

// A normal question after a search remains free chat. Only an explicit
// follow-up reuses selected excerpts, in their original citation order.
func (t *readerTools) reuseReadSources() bool {
	last := t.linkedTurn()
	if last == nil || last.Material.Scope != readingai.ReadSoFar || t.link.chapter {
		return false
	}
	hits := readingtext.Evidence{Sources: slices.Clone(last.Sources), Partial: last.Material.Partial}
	t.attachHits(hits, t.lookup.query, false, t.bound)
	t.material = last.Material
	return true
}

func (t *readerTools) requiredRanges() ([]string, bool) {
	if t.link.turnID != "" {
		if t.linkedTurn() == nil {
			return nil, false
		}
		ranges := t.linkRanges(t.link.chapter)
		return ranges, len(ranges) > 0
	}
	if t.pendingScope == "" && t.canFollowUp() {
		return t.lastTurn().ContextRanges, true
	}
	return nil, true
}

func (t *readerTools) expiredLink() {
	t.dismissRequest()
	t.message, t.bad = locales.ReadingLinkExpired(), true
	t.focusQuestion = true
}
