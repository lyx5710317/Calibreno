//go:build !lite

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

const testPage = `{"chapter":"渡口","href":"private/ch2.xhtml","fraction":0.325,"text":"舟行𠀀。","locator":"epubcfi(/6/4)","part":0,"parts":1}`

func TestAssistantPageTemplateAndRevoke(t *testing.T) {
	var calls atomic.Int32
	const draft = "解释《{{title}}》的{{page}}，{{chapter}} {{chapterNumber}}/{{chapterCount}} {{progress}}"
	const expanded = "解释《阅读样书》的[1]，渡口 2/3 33%"
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		data, _ := io.ReadAll(req.Body)
		var payload struct{ Messages []struct{ Content string } }
		var body struct {
			Question string
			Sources  []readingai.Source
			History  []readingai.Exchange
		}
		if json.Unmarshal(data, &payload) != nil || len(payload.Messages) != 2 || json.Unmarshal([]byte(payload.Messages[1].Content), &body) != nil {
			t.Error("unexpected request")
			return
		}
		for _, secret := range []string{"epubcfi", "private", "未读章节", "下一页", "{{", "未授权作者"} {
			if strings.Contains(string(data), secret) {
				t.Errorf("unexpected %s in request", secret)
			}
		}
		if len(body.Sources) != 1 || body.Sources[0].Text != "舟行𠀀。" || strings.Count(string(data), "舟行𠀀。") != 1 || len(body.History) != 0 {
			t.Errorf("incorrect material: %+v", body)
		}
		switch calls.Add(1) {
		case 1:
			if body.Question != expanded {
				t.Errorf("question %q", body.Question)
			}
		case 2:
			if body.Question != "继续" || strings.Contains(string(data), "渡口") || strings.Contains(string(data), "33%") {
				t.Error("revocation leaked prior context")
			}
		default:
			t.Error("unexpected request")
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"渡船 [1]"}}]}`)
	})
	r.book.Authors = []string{"未授权作者"}
	r.state.TOC = []readerChapter{{Label: "分组"}, {Href: "one"}, {Href: "private/ch2.xhtml"}, {Href: "three", Label: "未读章节"}}
	page := testPage
	reads := 0
	r.evaluate = func(_ context.Context, script string) (any, error) {
		if script != "globalThis.calibrenoReader?.visiblePage()" {
			t.Fatalf("unexpected extraction %s", script)
		}
		reads++
		return page, nil
	}
	click := func(s string) { t.Helper(); clickBatch(t, v, s) }
	chooseReaderScope(t, v, locales.ReadingPage())
	if r.tools.material.Scope != readingai.Page || r.tools.materialSize() != 4 || !v.HasText("当前页 · 4 字") {
		t.Fatal("bad page state", v.Texts())
	}
	r.tools.question = draft
	v.Frame()
	click(locales.ReadingComposeSend())
	if r.tools.pending != nil || !strings.Contains(r.tools.message, locales.ReadingVariableAccess()) {
		t.Fatal("TOC granted by default", r.tools.message)
	}
	clickReaderPrompt(t, v, locales.ReadingPromptVariables())
	shot(t, v, "context-variables")
	click(locales.ReadingPermitContents())
	click(locales.ReadingPermitPosition())
	click(locales.ReadingBack())
	clickReaderPrompt(t, v, locales.ReadingSavePrompt())
	r.tools.question = ""
	v.Frame()
	clickReaderPrompt(t, v, locales.ReadingPromptVariables())
	click(shortReadingTitle(draft))
	if r.tools.question != draft {
		t.Fatal("raw template lost")
	}
	r.resolveSubmission(r.prepareQuestion)
	if r.tools.pending == nil || r.tools.pending.request.Preview().Question != expanded || r.tools.pending.material.Scope != readingai.Page || calls.Load() != 0 {
		t.Fatal("preview", v.Texts())
	}
	page = strings.Replace(testPage, "舟行𠀀。", "下一页", 1)
	r.state.TOC = nil
	r.state.Progress = new(0.81)
	v.Frame()
	r.sendQuestion()
	v.Frame()
	if calls.Load() != 1 || reads != 1 || r.tools.thread.Turns[0].Template != draft {
		t.Fatal("changed preview", reads, calls.Load())
	}
	item := r.tools.item
	// Reopen with no grants. The record must not grant itself permissions.
	r.closeTools()
	r.toggleTools(sectionAI)
	r.browseAssistant(readingstate.Conversation)
	r.openAssistantItem(item)
	if r.tools.access.Contents || r.tools.access.Position || r.tools.material.Scope != readingai.Page {
		t.Fatal("restored authorization or lost page")
	}
	r.tools.restartQuestion(0)
	if r.tools.question != draft {
		t.Fatal("lost template")
	}
	r.prepareQuestion()
	if r.tools.pending != nil {
		t.Fatal("reused old authorization")
	}
	r.tools.question = "继续"
	r.prepareQuestion()
	r.sendQuestion()
	if reads != 1 || calls.Load() != 2 {
		t.Fatal(reads, calls.Load())
	}
}

func TestAssistantVariablesCannotReadOrWiden(t *testing.T) {
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) { t.Error("unconfirmed request") })
	r.readPassage(false, 0)
	r.evaluate = func(context.Context, string) (any, error) { t.Fatal("implicit extraction"); return nil, nil }
	v.Frame()
	clickReaderPrompt(t, v, locales.ReadingPromptVariables())
	clickBatch(t, v, locales.ReadingPromptBody())
	if r.tools.question != "{{chapterText}}" {
		t.Fatal(r.tools.question)
	}
	r.prepareQuestion()
	if r.tools.pending != nil || !strings.Contains(r.tools.message, locales.ReadingVariableMissing()) {
		t.Fatal("selection became chapter")
	}
	r.tools.question = "读{{selection}}"
	r.prepareQuestion()
	if r.tools.pending == nil || r.tools.pending.request.Preview().Question != "读[1]" {
		t.Fatal("bad source alias")
	}
	r.tools.access.Position = true
	r.sendQuestion()
	if r.tools.pending != nil || r.tools.message != locales.ReadingReviewExpired() {
		t.Fatal("grant change did not invalidate preview")
	}
	r.prepareQuestion()
	s := r.session
	r.session = nil
	r.sendQuestion()
	rejected := r.tools.pending == nil && r.tools.message == locales.ReadingReviewExpired()
	r.prepareQuestion()
	r.session = s
	if !rejected || r.tools.pending != nil {
		t.Fatal("stale session accepted")
	}
	r.prepareQuestion()
	r.tools.material.Scope = readingai.Page
	r.sendQuestion()
	if r.tools.pending != nil {
		t.Fatal("scope changed")
	}
	r.evaluate = func(context.Context, string) (any, error) { return "null", nil }
	r.readVisiblePage()
	if !r.tools.bad || r.tools.source.Locator != "" || r.tools.message != locales.ReadingPageUnavailable() {
		t.Fatal("failed page retained selection")
	}
}

func TestAssistantChapterTemplateRequiresEntireChapter(t *testing.T) {
	var calls atomic.Int32
	r, _ := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		n := calls.Add(1)
		data, _ := io.ReadAll(req.Body)
		var payload struct{ Messages []struct{ Content string } }
		var body struct {
			Question string
			Sources  []readingai.Source
		}
		if json.Unmarshal(data, &payload) != nil || len(payload.Messages) != 2 ||
			json.Unmarshal([]byte(payload.Messages[1].Content), &body) != nil ||
			body.Question != "归纳全部材料" || strings.Contains(string(data), "epubcfi") {
			t.Error("invalid batch scope")
			return
		}
		// System instructions may refer to the concept of 原文. Check the
		// actual passages, including the edited first part, on every request.
		switch n {
		case 1, 2:
			if len(body.Sources) != 1 || body.Sources[0].Text != []string{"原文甲𠀀", "原文乙"}[n-1] {
				t.Error("wrong excerpt")
			}
		case 3:
			if len(body.Sources) != 2 || body.Sources[0].Text != "概要" || body.Sources[1].Text != "概要" ||
				strings.Contains(string(data), "原文甲") || strings.Contains(string(data), "原文乙") {
				t.Error("merge should receive only summaries")
			}
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"概要 [1]"}}]}`)
	})
	r.evaluate = func(ctx context.Context, script string) (any, error) {
		return `[{"text":"原文甲","locator":"epubcfi(/6/2)","part":0,"parts":2},{"text":"原文乙","locator":"epubcfi(/6/4)","part":1,"parts":2}]`, nil
	}
	r.readPassage(true, -1)
	r.tools.question = "归纳{{chapterText}}"
	r.tools.allParts = false
	r.prepareQuestion()
	if r.tools.pending != nil || r.tools.materialSize() != 3 || r.tools.activeMaterial().Scope != readingai.ChapterPart {
		t.Fatal("partial chapter accepted")
	}
	r.tools.allParts = true
	r.tools.source.Text += "𠀀"
	r.prepareQuestion()
	if r.tools.pending == nil || r.tools.pending.request.Preview().Requests != 3 || calls.Load() != 0 || r.tools.materialSize() != 7 {
		t.Fatal("batch preview mismatch")
	}
	r.sendQuestion()
	if calls.Load() != 3 || r.tools.material.Scope != readingai.Digest {
		t.Fatal("batch results", calls.Load(), r.tools.message)
	}
	r.tools.question = "再看{{chapterText}}"
	r.prepareQuestion()
	if r.tools.pending != nil {
		t.Fatal("summaries substituted for a chapter")
	}
	r.state.TOC = []readerChapter{{Href: "same"}, {Href: "same"}}
	if m := r.describeMaterial(readingai.Chapter, readingtext.Passage{Href: "same"}); m.Number != 0 {
		t.Fatal("ambiguous chapter")
	}
}

func TestAssistantUnmappedSectionIsNotAChapter(t *testing.T) {
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected send") })
	r.evaluate = func(_ context.Context, script string) (any, error) {
		return `[{"text":"正文","sectionOnly":true,"locator":"epubcfi(/6/2)","part":0,"parts":1}]`, nil
	}
	r.readPassage(true, -1)
	r.tools.expanded = true
	v.Frame()
	if r.tools.activeMaterial().Scope != readingai.Section || !v.HasText(locales.ReadingSectionHint()) {
		t.Fatal("unmapped section went unmarked")
	}
	r.tools.question = "{{chapterText}}"
	r.prepareQuestion()
	if r.tools.pending != nil || !r.tools.bad {
		t.Fatal("unmapped section became a chapter")
	}
	r.tools.question = "归纳材料"
	r.prepareQuestion()
	v.Frame()
	if r.tools.pending == nil || !v.HasText(locales.ReadingSectionHint()) {
		t.Fatal("scope warning missing from review")
	}
}
