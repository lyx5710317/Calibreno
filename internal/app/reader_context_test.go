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
	click(locales.ReadingPage())
	if r.tools.material.Scope != readingai.Page || r.tools.materialSize() != 4 || !v.HasText(locales.ReadingSummary()) {
		t.Fatal("bad page state", v.Texts())
	}
	r.tools.question = draft
	v.Frame()
	click(locales.ReadingPreview())
	if r.tools.preview != nil || !strings.Contains(r.tools.message, locales.ReadingVariableAccess()) {
		t.Fatal("TOC granted by default", r.tools.message)
	}
	click(locales.ReadingPrompts())
	shot(t, v, "context-variables")
	click(locales.ReadingPermitContents())
	click(locales.ReadingPermitPosition())
	click(locales.ReadingBack())
	click(locales.ReadingSavePrompt())
	r.tools.question = ""
	v.Frame()
	click(locales.ReadingPrompts())
	click(shortAssistantTitle(draft))
	if r.tools.question != draft {
		t.Fatal("raw template lost")
	}
	click(locales.ReadingPreview())
	if r.tools.preview == nil || r.tools.preview.request.Preview().Question != expanded || !v.HasText("当前页 · 4 字") || calls.Load() != 0 {
		t.Fatal("preview", v.Texts())
	}
	shot(t, v, "context-review")
	page = strings.Replace(testPage, "舟行𠀀。", "下一页", 1)
	r.state.TOC = nil
	r.state.Progress = new(0.81)
	v.Frame()
	click(locales.ReadingSend())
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
	r.reviewQuestion()
	if r.tools.preview != nil {
		t.Fatal("reused old authorization")
	}
	r.tools.question = "继续"
	r.reviewQuestion()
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
	clickBatch(t, v, locales.ReadingPrompts())
	clickBatch(t, v, locales.ReadingPromptBody())
	if r.tools.question != "{{chapterText}}" {
		t.Fatal(r.tools.question)
	}
	r.reviewQuestion()
	if r.tools.preview != nil || !strings.Contains(r.tools.message, locales.ReadingVariableMissing()) {
		t.Fatal("selection became chapter")
	}
	r.tools.question = "读{{selection}}"
	r.reviewQuestion()
	if r.tools.preview == nil || r.tools.preview.request.Preview().Question != "读[1]" {
		t.Fatal("bad source alias")
	}
	r.tools.access.Position = true
	r.sendQuestion()
	if r.tools.preview != nil || r.tools.message != locales.ReadingReviewExpired() {
		t.Fatal("grant change did not invalidate preview")
	}
	r.reviewQuestion()
	s := r.session
	r.session = nil
	r.sendQuestion()
	rejected := r.tools.preview == nil && r.tools.message == locales.ReadingReviewExpired()
	r.reviewQuestion()
	r.session = s
	if !rejected || r.tools.preview != nil {
		t.Fatal("stale session accepted")
	}
	r.reviewQuestion()
	r.tools.material.Scope = readingai.Page
	r.sendQuestion()
	if r.tools.preview != nil {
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
		if !strings.Contains(string(data), "归纳全部材料") || strings.Contains(string(data), "epubcfi") || (n == 3 && strings.Contains(string(data), "原文")) {
			t.Error("invalid batch scope")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"概要 [1]"}}]}`)
	})
	r.evaluate = func(ctx context.Context, script string) (any, error) {
		return `[{"text":"原文甲","locator":"epubcfi(/6/2)","part":0,"parts":2},{"text":"原文乙","locator":"epubcfi(/6/4)","part":1,"parts":2}]`, nil
	}
	r.readPassage(true, -1)
	r.tools.question = "归纳{{chapterText}}"
	r.tools.allParts = false
	r.reviewQuestion()
	if r.tools.preview != nil || r.tools.materialSize() != 3 || r.tools.activeMaterial().Scope != readingai.ChapterPart {
		t.Fatal("partial chapter accepted")
	}
	r.tools.allParts = true
	r.tools.source.Text += "𠀀"
	r.reviewQuestion()
	if r.tools.preview == nil || r.tools.preview.request.Preview().Requests != 3 || calls.Load() != 0 || r.tools.materialSize() != 7 {
		t.Fatal("batch preview mismatch")
	}
	r.sendQuestion()
	if calls.Load() != 3 || r.tools.material.Scope != readingai.Digest {
		t.Fatal("batch results", calls.Load(), r.tools.message)
	}
	r.tools.question = "再看{{chapterText}}"
	r.reviewQuestion()
	if r.tools.preview != nil {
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
	clickBatch(t, v, locales.ReadingChapter())
	if r.tools.activeMaterial().Scope != readingai.Section || !v.HasText(locales.ReadingSectionHint()) {
		t.Fatal("unmapped section went unmarked")
	}
	r.tools.question = "{{chapterText}}"
	r.reviewQuestion()
	if r.tools.preview != nil || !r.tools.bad {
		t.Fatal("unmapped section became a chapter")
	}
	r.tools.question = "归纳材料"
	r.reviewQuestion()
	v.Frame()
	if r.tools.preview == nil || !v.HasText(locales.ReadingSectionHint()) {
		t.Fatal("scope warning missing from review")
	}
}
