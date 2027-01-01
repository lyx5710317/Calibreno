//go:build !lite

package app

import (
	"strings"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
)

// Resolve both strings at the time of use. A locale change must not rewrite
// already inserted text, and the quoted passage is never part of this string.
type quickPrompt struct {
	label, text func() string
	mode        readingai.Mode
}

var quickPrompts = map[string]quickPrompt{
	"timeline":         {locales.ReadingBookTimeline, locales.ReadingBookPromptTimeline, readingai.Ask},
	"reviewLast":       {locales.ReadingBookReviewLast, locales.ReadingBookPromptReview, readingai.Ask},
	"chapter":          {locales.ReadingSummarizeChapter, locales.ReadingQuickChapterText, readingai.Summarize},
	"foreshadow":       {locales.ReadingQuickForeshadow, locales.ReadingQuickForeshadowText, readingai.Ask},
	"book":             {locales.ReadingQuickBook, locales.ReadingQuickBookText, readingai.Outline},
	"people":           {locales.ReadingQuickPeople, locales.ReadingQuickPeopleText, readingai.Characters},
	"roles":            {locales.ReadingQuickRoles, locales.ReadingQuickRolesText, readingai.Characters},
	"annotate":         {locales.ReadingQuickAnnotate, locales.ReadingQuickAnnotateText, readingai.Ask},
	"translate":        {locales.ReadingTranslate, locales.ReadingQuickTranslateText, readingai.Translate},
	"explain":          {locales.ReadingExplain, locales.ReadingQuickExplainText, readingai.Explain},
	"close":            {locales.ReadingCloseRead, locales.ReadingQuickCloseText, readingai.CloseRead},
	"summary":          {locales.ReadingQuickSummary, locales.ReadingQuickSummaryText, readingai.Summarize},
	"points":           {locales.ReadingPoints, locales.ReadingPointsQuestion, readingai.KeyPoints},
	"polish":           {locales.ReadingQuickPolish, locales.ReadingQuickPolishText, readingai.Ask},
	"outline":          {locales.ReadingStructure, locales.ReadingQuickOutlineText, readingai.Outline},
	"report":           {locales.ReadingReport, locales.ReadingQuickReportText, readingai.Report},
	"explainSelection": {locales.ReadingExplainSelection, locales.ReadingQuickExplainText, readingai.Explain},
	"deeper":           {locales.ReadingQuickDeeper, locales.ReadingQuickDeeperText, readingai.Ask},
	"example":          {locales.ReadingQuickExample, locales.ReadingQuickExampleText, readingai.Ask},
	"shorter":          {locales.ReadingQuickShorter, locales.ReadingQuickShorterText, readingai.Ask},
}

func promptLabel(id string) string {
	if p, ok := quickPrompts[id]; ok {
		return p.label()
	}
	return ""
}

func (t *readerTools) isQuickPrompt(id string) bool {
	return id != "" && t.quickID == id && t.question != "" && t.question == t.quickText
}

// A preset is a draft. The location and text are resolved only on Send or
// explicit Preview. User-captured selections are already frozen by the reader.
func (r *bookReader) applyQuickPrompt(id string) {
	t := &r.tools
	if r.closed || r.closing || t.panel != sectionAI || t.cancel != nil || t.confirmNew || t.layout != nil {
		return
	}
	if id == "timeline" && !t.inBook || id == "reviewLast" && !t.canReviewBookAnswer() {
		return
	}
	if r.applyCustomQuick(id) {
		return
	}
	p, ok := quickPrompts[id]
	if !ok {
		return
	}
	if t.inBook {
		draft := r.documentPrompt(id)
		if draft == "" {
			draft = p.text()
		}
		r.fillPrompt(t, id, draft, readingai.Ask, "")
		return
	}
	scope := readingai.Scope("")
	switch id {
	case "chapter", "foreshadow", "annotate":
		scope = readingai.Chapter
	case "book":
		scope = readingai.WholeBook
	case "people", "roles", "outline", "report":
		scope = readingai.ReadSoFar
	case "deeper", "example", "shorter":
		// Follow-ups inherit only the current conversation's actual context.
	default:
		if !r.supportsAttachedBook() && (t.source.Locator == "" || t.automatic && !t.canFollowUp()) {
			scope = readingai.Selection
		}
	}
	r.fillPrompt(t, id, p.text(), p.mode, scope)
}

func (r *bookReader) fillPrompt(t *readerTools, id, draft string, mode readingai.Mode, scope readingai.Scope) {
	if t.inBook || (r.supportsAttachedBook() && scope != "") {
		scope, mode = "", readingai.Ask
	}
	t.replaceAll = false
	follow := t.canFollowUp()
	keepLink := t.link.turnID != "" && follow && (id == "deeper" || id == "example" || id == "shorter")
	changed := strings.TrimSpace(t.question) != "" && t.question != draft && t.question != t.quickText
	// Dropping a link also drops any automatic material retained for retry.
	// Otherwise the next submit would turn it into a fresh book search.
	replace := scope != "" || t.automatic && !follow || t.link.turnID != "" && !keepLink
	if changed || replace && t.source.Locator != "" && !t.automatic && !follow {
		r.parkDraft()
	}
	if replace {
		t.clearMaterial()
	} else if t.material.Scope.IsSearch() || t.allParts && mode != readingai.Summarize {
		mode = readingai.Ask
	}
	if keepLink {
		scope = readingai.ReadSoFar
	} else {
		t.link = followLink{}
	}
	t.parkedQuestion = changed
	t.pendingScope = scope
	t.lookup.open = false
	t.question, t.quickText, t.quickID = draft, draft, id
	t.mode, t.explicitMode = mode, true
	t.showModes, t.showPrompts, t.showScope = false, false, false
	t.message, t.bad, t.retry = "", false, false
	t.pending, t.focusQuestion = nil, true
	t.expanded = false
}

// Change only the task after the reader has already filtered the sources.
func (r *bookReader) evidenceTask(mode readingai.Mode) {
	t := &r.tools
	if !t.material.Scope.IsSearch() || t.pending != nil || t.cancel != nil {
		return
	}
	id := map[readingai.Mode]string{readingai.Characters: "people", readingai.Outline: "outline", readingai.Report: "report"}[mode]
	if id == "" {
		if t.isQuickPrompt(t.quickID) {
			t.question = ""
		}
		t.quickID, t.quickText = "", ""
	} else {
		text := quickPrompts[id].text()
		t.parkedQuestion = strings.TrimSpace(t.question) != "" && t.question != text && t.question != t.quickText
		if t.parkedQuestion {
			r.parkDraft()
		}
		t.quickID, t.quickText, t.question = id, text, text
	}
	t.mode, t.explicitMode, t.focusQuestion = mode, true, true
}
