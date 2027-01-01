//go:build !lite

package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"dalibre/internal/readingai"
)

func TestDocumentChapterContextSurvivesHistoryAndSave(t *testing.T) {
	r, _ := connectedDialogFixture(t)
	a := &r.tools
	r.state.TOC = []readerChapter{
		{Label: "上卷"}, {Href: "ch0", Label: "第一章", Depth: 1},
		{Label: "下卷"}, {Href: "ch1", Label: "第一章", Depth: 1},
	}
	r.evaluate = func(context.Context, string) (any, error) {
		return `[{"text":"保密正文","locator":"epubcfi(/6/2)","href":"ch1","chapter":"第一章","part":0,"parts":1}]`, nil
	}
	run := r.a.run
	var jobs []func()
	r.a.run = func(f func()) { jobs = append(jobs, f) }
	r.applyQuickPrompt("chapter")
	r.submitComposer()
	if len(jobs) != 1 {
		t.Fatal("no local snapshot", a.message)
	}
	jobs[0]() // Only run the local lookup. Supply an answer without running the transport.
	if len(jobs) != 2 || a.pending == nil {
		t.Fatal("chapter lookup failed", a.message)
	}
	r.state.ActiveHref = "ch0"
	v := a.pending.request.Preview()
	a.stop()
	a.addReply(v, readingai.Answer{Text: "回答"})
	r.a.run = run
	raw, err := json.Marshal(a.thread)
	if err != nil || strings.Contains(string(raw), "保密正文") {
		t.Fatal("persisted the local chapter body", err)
	}
	thread, ok := decodeThread(raw)
	if !ok {
		t.Fatal("could not reopen chapter dialog")
	}
	turn := thread.Turns[len(thread.Turns)-1]
	tag := documentTag{Preset: "chapter", Chapter: "下卷 › 第一章", DocumentHref: "ch1", Locator: "epubcfi(/6/2)"}
	if turn.documentTag != tag || turn.noteID == "" || turn.noteID != a.lastTurn().noteID || len(turn.Sources) != 0 {
		t.Fatal("lost the original chapter after navigating", turn)
	}
	history := thread.history(nil, assistantMaterial{Scope: readingai.Document}, readingai.TemplateAccess{})
	input, err := json.Marshal(history)
	if err != nil || len(history) != len(thread.Turns) || strings.Contains(string(input), "epubcfi") ||
		strings.Contains(string(input), "ch1") || strings.Contains(string(input), "Preset") {
		t.Fatal("local tags entered follow-up request", string(input), err)
	}
	r.saveAnswer(turn)
	rows, err := r.a.readers.store.NoteIndex(t.Context(), r.positionKey())
	if err != nil || len(rows) != 1 || rows[0].ID != turn.noteID || rows[0].Title != conversationTitle(turn.Question) ||
		rows[0].Chapter != tag.Chapter || rows[0].ChapterHref != tag.DocumentHref || rows[0].Locator != tag.Locator || rows[0].Preset != tag.Preset {
		t.Fatal("lost context when saving a restored answer", rows, err, a.message)
	}
}

func TestDocumentPresetsTagOnlyUnmodifiedBuiltins(t *testing.T) {
	r, _ := connectedDialogFixture(t)
	a := &r.tools
	for _, id := range []string{"book", "people", "roles", "report", "timeline"} {
		r.applyQuickPrompt(id)
		r.resolveSubmission(r.prepareQuestion)
		if a.pending == nil || a.pending.document != (documentTag{Preset: id}) {
			t.Fatal("missing local classification", id, a.message)
		}
		if id != "people" && len(a.pending.request.Preview().History) != 0 {
			t.Fatal("standalone task inherited chat", id)
		}
		a.dismissRequest()
		a.onQuestionEdit(a.question, a.question+"另外说说写作风格。")
		r.resolveSubmission(r.prepareQuestion)
		if a.pending == nil || a.pending.document != (documentTag{}) {
			t.Fatal("misclassified a custom question", id, a.message)
		}
		a.dismissRequest()
		a.question = ""
	}
}
