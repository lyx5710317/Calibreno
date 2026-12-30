//go:build !lite

package app

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"dalibre/internal/readingai"
)

func quickPromptReader(t *testing.T) *bookReader {
	t.Helper()
	r, _ := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("a draft contacted the provider") })
	return r
}

func TestQuickPromptSelectionIsEditableAndReversible(t *testing.T) {
	r := quickPromptReader(t)
	r.readPassage(false, 0)
	r.tools.question = "自己的问题"
	r.applyQuickPrompt("translate")
	d := &r.tools
	if !d.isQuickPrompt("translate") || !strings.Contains(d.question, "简体中文") || d.source.Text != "银行行长在看书。" || d.pending != nil || len(r.drafts) != 1 {
		t.Fatalf("selection draft missing or sent early: %q, %d drafts", d.question, len(r.drafts))
	}
	d.question = strings.Replace(d.question, "简体中文", "英语", 1)
	edited := d.question
	if d.isQuickPrompt("translate") {
		t.Fatal("edited text still looks like a preset")
	}
	r.prepareQuestion()
	if d.pending == nil || d.pending.request.Preview().Question != edited || strings.Contains(edited, d.source.Text) {
		t.Fatal("review did not use exactly the edited instruction")
	}
	before := d.source.Locator
	for _, id := range []string{"explain", "summary", "close", "points", "polish"} {
		r.applyQuickPrompt(id)
		if !d.isQuickPrompt(id) || d.source.Locator != before || d.pending != nil || !d.focusQuestion {
			t.Errorf("lost quote or left stale preview on %s", id)
		}
	}
	if len(r.drafts) != 2 || r.drafts[0].question != "自己的问题" {
		t.Fatal("unmodified templates should not fill the draft list")
	}
	r.restoreDraft(1)
	if d.question != edited || d.source.Locator != before || d.pending != nil {
		t.Fatal("original edited template not restored")
	}
}

func TestQuickPromptChapterAttachmentAndRetry(t *testing.T) {
	r := quickPromptReader(t)
	r.readPassage(false, 0)
	r.tools.question = "还没写完"
	r.evaluate = func(_ context.Context, js string) (any, error) {
		if js != "globalThis.calibrenoReader?.passage(true,-1)" {
			t.Fatal(js)
		}
		return `[{"chapter":"第一章","text":"原文甲","href":"ch1","locator":"epubcfi(/6/2)","part":0,"parts":1}]`, nil
	}
	r.applyQuickPrompt("chapter")
	d := &r.tools
	if d.source.Locator != "" || d.pendingScope != readingai.Chapter || d.mode != readingai.Summarize || !strings.Contains(d.question, "自己的话") || strings.Contains(d.question, "500") || strings.Contains(d.question, "原文甲") || d.pending != nil || len(r.drafts) != 1 || r.drafts[0].source.Text != "银行行长在看书。" {
		t.Fatal("wrong chapter draft or lost the previous selection", d.question, d.mode)
	}
	r.resolveSubmission(r.prepareQuestion)
	if d.pending == nil || d.source.Text != "原文甲" {
		t.Fatal("chapter not attached on preview")
	}
	d.pending = nil
	for _, id := range []string{"foreshadow", "annotate"} {
		r.applyQuickPrompt(id)
		if d.source.Locator != "" || d.pendingScope != readingai.Chapter || !d.isQuickPrompt(id) || len(r.notes.items) > 0 {
			t.Errorf("lost edit or wrote notes while inserting %s", id)
		}
	}
	r.restoreDraft(0)
	if d.question != "还没写完" || d.source.Text != "银行行长在看书。" {
		t.Fatal("could not recover selection")
	}
}

func TestQuickPromptSearchIsDeferred(t *testing.T) {
	r := quickPromptReader(t)
	r.evaluate = func(_ context.Context, js string) (any, error) { t.Fatal("unexpected search", js); return nil, nil }
	d := &r.tools
	for _, id := range []string{"book", "people", "roles", "outline", "report"} {
		r.applyQuickPrompt(id)
		if !d.pendingScope.IsSearch() || d.lookup.open || (d.pendingScope == readingai.WholeBook) != (id == "book") || d.source.Locator != "" || !d.isQuickPrompt(id) || d.pending != nil || !d.focusQuestion {
			t.Errorf("search opened or scope reused for %s", id)
		}
		if id == "book" && !strings.Contains(d.question, "抽样") {
			t.Error("missing sampling disclosure")
		}
	}
	if len(r.drafts) != 0 {
		t.Errorf("switching unedited templates saved %d drafts", len(r.drafts))
	}
}

func TestQuickPromptFollowUpKeepsSameSource(t *testing.T) {
	r := quickPromptReader(t)
	r.applyQuickPrompt("explainSelection")
	d := &r.tools
	r.resolveSubmission(r.prepareQuestion)
	if d.pending == nil {
		t.Fatal("cannot review selection")
	}
	d.addReply(d.pending.request.Preview(), readingai.Answer{Text: "解释 [1]", Context: []readingai.Fragment{d.source.Fragment}})
	for _, id := range []string{"deeper", "example", "shorter"} {
		r.applyQuickPrompt(id)
		if !d.isQuickPrompt(id) || !d.canFollowUp() || d.pending != nil {
			t.Fatal("lost follow-up", id)
		}
		r.prepareQuestion()
		if d.pending == nil || len(d.pending.request.Preview().History) != 1 {
			t.Fatal("lost history", id)
		}
	}
}
