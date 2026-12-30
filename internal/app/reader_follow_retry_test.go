//go:build !lite

package app

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
)

func failedReadFollowUp(t *testing.T) *bookReader {
	t.Helper()
	var calls atomic.Int32
	r, _ := assistantFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		switch calls.Add(1) {
		case 1:
			io.WriteString(w, `{"choices":[{"message":{"content":"阿南是船夫 [1]"}}]}`)
		case 2:
			http.Error(w, "failed follow-up", http.StatusUnauthorized)
		default:
			t.Error("retried without confirmation")
		}
	})
	r.evaluate = func(_ context.Context, js string) (any, error) {
		switch {
		case strings.Contains(js, ".searchBook("):
			return limitedBook, nil
		case strings.Contains(js, ".withinReadBoundary("), strings.Contains(js, ".rangesRead("):
			return true, nil
		}
		t.Fatal("unexpected read", js)
		return nil, nil
	}
	r.applyQuickPrompt("roles")
	r.submitComposer()
	r.linkQuestion(false)
	a := &r.tools
	a.onQuestionEdit(a.question, a.question+" 他们为何在渡口？")
	r.submitComposer()
	if calls.Load() != 2 || !a.retry || !a.automatic || !a.canFollowUp() || a.material.Scope != readingai.ReadSoFar {
		t.Fatal("missing failed linked question", a.message)
	}
	return r
}

func TestFailedReadFollowUpRestoredDraftChecksBoundary(t *testing.T) {
	r := failedReadFollowUp(t)
	a := &r.tools
	question, link := a.question, a.link
	r.newConversation()
	r.newConversation() // keep the draft and confirm
	r.restoreDraft(0)
	if a.question != question || a.link != link || a.source.Locator != "" || a.automatic || a.pendingScope != readingai.ReadSoFar {
		t.Fatal("draft lost its link or restored stale material")
	}
	checked := false
	r.evaluate = func(_ context.Context, js string) (any, error) {
		if !strings.Contains(js, ".rangesRead(") {
			t.Fatal("retry must check the original ranges without searching again", js)
		}
		checked = true
		return true, nil
	}
	r.resolveSubmission(r.prepareQuestion)
	if !checked || a.pending == nil || a.pending.inline {
		t.Fatal("restored retry skipped range check", a.message)
	}
	p := a.pending.request.Preview()
	if p.Question != question || len(p.Sources) != 2 || len(p.History) != 1 {
		t.Fatal("retry lost the reviewed context")
	}
}

func TestFailedReadFollowUpPlainPromptDetachesSources(t *testing.T) {
	r := failedReadFollowUp(t)
	r.evaluate = func(context.Context, string) (any, error) {
		t.Fatal("plain prompt accessed the book")
		return nil, nil
	}
	item, err := r.a.readers.store.SaveItem(t.Context(), r.positionKey(), readingstate.Prompt, readingstate.Item{Title: "修辞"}, []byte(`"什么是比喻？"`))
	if err != nil {
		t.Fatal(err)
	}
	r.openAssistantItemKind(readingstate.Prompt, item)
	a := &r.tools
	if a.link.turnID != "" || a.retry || a.pendingScope != "" || a.source.Locator != "" || a.automatic || len(a.lookup.hits.Sources) != 0 {
		t.Fatal("plain prompt inherited failed search material")
	}
	if len(r.drafts) != 1 || !r.drafts[0].retry || r.drafts[0].link.turnID == "" {
		t.Fatal("edited follow-up lost its retry state")
	}
	r.resolveSubmission(r.prepareQuestion)
	if a.pending == nil || a.pending.material.Scope != readingai.Chat {
		t.Fatal("expected free chat", a.message)
	}
	p := a.pending.request.Preview()
	if p.Question != "什么是比喻？" || len(p.Sources)+len(p.History)+len(p.Memory) != 0 {
		t.Fatal("plain prompt included prior context")
	}
}

func TestFailedManualLookupDraftRequiresReview(t *testing.T) {
	r := quickPromptReader(t)
	r.evaluate = func(_ context.Context, js string) (any, error) {
		if !strings.Contains(js, ".searchBook(") || !strings.HasSuffix(js, ",false)") {
			t.Fatal("expected a local read-so-far lookup", js)
		}
		return limitedBook, nil
	}
	a := &r.tools
	a.beginLookup()
	a.lookup.query, a.question = "阿南", "阿南是谁？"
	r.searchBook()
	r.prepareQuestion()
	if a.pending == nil {
		t.Fatal("missing lookup preview", a.message)
	}
	r.startTool()
	r.stopAssistant()
	r.newConversation()
	r.newConversation()
	r.restoreDraft(0)
	if !a.lookup.open || a.lookup.query != "阿南" || len(a.lookup.hits.Sources) != 0 || a.lookup.whole {
		t.Fatal("manual lookup restored stale evidence")
	}
	r.searchBook()
	r.resolveSubmission(r.prepareQuestion)
	if a.pending == nil || a.pending.inline || a.pending.material.Scope != readingai.ReadSoFar {
		t.Fatal("manual lookup retry changed material", a.message)
	}
}
