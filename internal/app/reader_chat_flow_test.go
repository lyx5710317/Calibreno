//go:build !lite

package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
)

func TestComposerAllHomePromptsOnlyEditText(t *testing.T) {
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("draft sent") })
	r.evaluate = func(context.Context, string) (any, error) { t.Fatal("a preset read the book"); return nil, nil }
	r.book.Title = "岳阳楼记"
	r.a.settings.Assistant.Model = "deepseek-flash"
	v.SetSize(1320, 850)
	v.Frame()
	for _, id := range quickHome {
		clickBatch(t, v, promptLabel(id))
		v.Frame()
		if !r.tools.isQuickPrompt(id) || r.tools.source.Locator != "" || r.tools.expanded || r.tools.lookup.open || r.tools.pending != nil || r.tools.cancel != nil {
			t.Fatal(id, "changed more than the draft")
		}
		for _, label := range []string{locales.ReadingQuery(), "发送前预览", locales.ReadingSource(), locales.ReadingPart(), locales.ReadingQuickAll(), locales.ReadingSummaryAll(), locales.ReadingQuickClues(), locales.ReadingQuickMark(), locales.ReadingQuickSummary(), locales.ReadingComposeFind(), locales.ReadingDetach(), locales.ReadingReadScope()} {
			if _, found := v.Find(label); found {
				t.Errorf("%s unexpectedly shows %q", id, label)
			}
		}
		for _, label := range []string{locales.ReadingQuestion(), locales.ReadingComposeSend(), locales.ReadingPrompts()} {
			if _, found := v.Find(label); !found {
				t.Errorf("missing %s", label)
			}
		}
		sidebarShot(t, v, "chat-"+id)
	}
	if len(r.drafts) != 0 {
		t.Fatal("unchanged presets accumulated drafts")
	}
}

func TestComposerFreeConversationNoBook(t *testing.T) {
	var calls atomic.Int32
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		body := string(b)
		n := calls.Add(1)
		if strings.Contains(body, "阅读样书") || strings.Contains(body, "epubcfi") || strings.Contains(body, "银行行长") || !strings.Contains(body, "比喻") || n == 2 && !strings.Contains(body, "打比方") {
			t.Errorf("unexpected payload at turn %d", n)
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"打比方"}}]}`)
	})
	r.evaluate = func(context.Context, string) (any, error) { t.Fatal("ordinary chat read book"); return nil, nil }
	clickBatch(t, v, locales.ReadingSummarizeChapter())
	v.Command("selectAll")
	v.Frame()
	v.Type("请用简体中文解释比喻")
	v.Frame()
	if r.tools.pendingScope != "" || r.tools.question != "请用简体中文解释比喻" {
		t.Fatalf("replacement kept scope %s %q", r.tools.pendingScope, r.tools.question)
	}
	v.Key(0, ui.KeyEnter)
	v.Frame()
	if calls.Load() != 1 || len(r.tools.thread.Turns) != 1 || !r.tools.canFollowUp() || r.tools.material.Scope != readingai.Chat {
		t.Fatal("cannot send free question", v.Texts())
	}
	r.tools.question = "再举一个具体例子"
	v.Frame()
	r.resolveSubmission(r.prepareQuestion)
	if r.tools.pending == nil || len(r.tools.pending.request.Preview().History) != 1 || len(r.tools.pending.request.Preview().Sources) != 0 || calls.Load() != 1 {
		t.Fatal("chat preview is not isolated")
	}
	r.sendQuestion()
	v.Frame()
	if calls.Load() != 2 || len(r.tools.thread.Turns) != 2 || r.tools.item.ID == "" {
		t.Fatal("lost chat history")
	}
	sidebarShot(t, v, "chat-follow")
}

func TestComposerDeferredReadCancellation(t *testing.T) {
	for _, reason := range []string{"stop", "switch", "question", "chapter", "model"} {
		t.Run(reason, func(t *testing.T) {
			r, _ := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("stale result sent") })
			r.applyQuickPrompt("foreshadow")
			var work func()
			r.a.run = func(fn func()) { work = fn }
			r.evaluate = func(context.Context, string) (any, error) {
				return `[{"chapter":"第一章","text":"风起。","href":"a","locator":"epubcfi(/6/2)","part":0,"parts":1}]`, nil
			}
			r.submitComposer()
			if work == nil {
				t.Fatal("read not queued")
			}
			first := work
			work = nil
			switch reason {
			case "stop":
				r.stopAssistant()
			case "switch":
				r.selectTab(sectionNotes)
			case "question":
				r.tools.question = "另一个问题"
			case "chapter":
				r.state.ActiveHref = "b"
			case "model":
				r.a.settings.Assistant.Model = "changed"
			}
			first()
			if t1 := r.assistantTools(); t1.pending != nil || t1.source.Locator != "" || t1.cancel != nil || work != nil && reason != "switch" {
				t.Fatal("late chapter read reached provider")
			}
		})
	}
}

func TestComposerRolesOneSend(t *testing.T) {
	var read, requests atomic.Int32
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		requests.Add(1)
		b, _ := io.ReadAll(req.Body)
		if !strings.Contains(string(b), "只看阿南") || !strings.Contains(string(b), "渡口的船夫") || strings.Contains(string(b), "王子") {
			t.Error("edited prompt or read boundary lost")
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"阿南是船夫 [1]"}}]}`)
	})
	r.evaluate = func(_ context.Context, script string) (any, error) {
		if strings.Contains(script, ".searchBook(") && strings.HasSuffix(script, ",false)") {
			read.Add(1)
			return limitedBook, nil
		}
		if strings.Contains(script, ".withinReadBoundary(") {
			return true, nil
		}
		t.Fatal(script)
		return nil, nil
	}
	clickBatch(t, v, locales.ReadingQuickRoles())
	v.Type("只看阿南。")
	v.Frame()
	if read.Load() != 0 || requests.Load() != 0 {
		t.Fatal("read while editing")
	}
	clickBatch(t, v, locales.ReadingComposeSend())
	if read.Load() != 1 || requests.Load() != 1 || len(r.tools.thread.Turns) != 1 || r.tools.lookup.open || r.tools.expanded {
		t.Fatal("role extraction is not a single in-place send", v.Texts())
	}
}

func TestComposerDismissPreviewReleasesChapter(t *testing.T) {
	r, _ := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("preview sent") })
	reads := 0
	r.evaluate = func(context.Context, string) (any, error) {
		reads++
		return fmt.Sprintf(`[{"chapter":"第%d章","href":"%s","text":"风声%d","locator":"epubcfi(/6/2)","part":0,"parts":1}]`, reads, r.state.ActiveHref, reads), nil
	}
	r.state.ActiveHref = "a"
	r.applyQuickPrompt("chapter")
	r.resolveSubmission(r.prepareQuestion)
	if r.tools.pending == nil || reads != 1 || r.tools.source.Text != "风声1" {
		t.Fatal("missing first preview")
	}
	r.backInAssistant()
	if r.tools.source.Locator != "" || r.tools.pendingScope != readingai.Chapter || r.tools.question != locales.ReadingQuickChapterText() {
		t.Fatal("stale source or lost prompt")
	}
	r.state.ActiveHref = "b"
	r.resolveSubmission(r.prepareQuestion)
	if r.tools.pending == nil || reads != 2 || r.tools.source.Text != "风声2" {
		t.Fatal("stale chapter")
	}
	r.backInAssistant()
	r.applyQuickPrompt("translate")
	if r.tools.pendingScope != readingai.Selection || r.tools.source.Locator != "" {
		t.Fatal("translation inherited old chapter")
	}
}

func TestComposerRemovedVariableAndParkedPrompt(t *testing.T) {
	r, _ := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("draft sent") })
	r.evaluate = func(context.Context, string) (any, error) { t.Fatal("deleted variable read book"); return nil, nil }
	const prompt = "请用简体中文解释 {{chapter_content}}"
	item, err := r.a.readers.store.SaveItem(t.Context(), r.positionKey(), readingstate.Prompt, readingstate.Item{Title: "章节"}, []byte(`"`+prompt+`"`))
	if err != nil {
		t.Fatal(err)
	}
	var pending func()
	r.a.run = func(work func()) { pending = work }
	r.openAssistantItemKind(readingstate.Prompt, item)
	load := pending
	r.selectTab(sectionNotes)
	load()
	if r.tools.question != "" || r.tools.panel != sectionNotes || r.assistantTools().question != prompt {
		t.Fatal("prompt loaded into wrong tab")
	}
	r.selectTab(sectionAI)
	d := &r.tools
	if d.pendingScope != readingai.Chapter {
		t.Fatal("no custom material")
	}
	d.onQuestionEdit(prompt, "请用简体中文解释比喻")
	r.resolveSubmission(r.prepareQuestion)
	if d.pending == nil || d.pendingScope != "" || d.pending.material.Scope != readingai.Chat || len(d.pending.request.Preview().Sources) != 0 {
		t.Fatal("deleted variable retained scope")
	}
	r.backInAssistant()
	d.bound.BookID++
	r.resolveSubmission(r.prepareQuestion)
	if d.pending != nil || !d.bad {
		t.Fatal("cross-book draft submitted")
	}
}
