package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
	"dalibre/internal/settings"
)

func assistantFixture(t *testing.T, handler http.HandlerFunc) (*bookReader, *ui.Tester) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	a := newTestApp(t)
	a.settings.Assistant = settings.ReadingService{Enabled: true, Endpoint: srv.URL + "/v1", Local: true, Model: "reader"}
	r := serviceReader(t, a)
	r.toggleTools(sectionAI)
	view := ui.NewTester(r.view, 1050, 750)
	view.SetLocale("zh-Hans")
	view.Frame()
	return r, view
}

func TestAssistantConversationAndNotes(t *testing.T) {
	var calls atomic.Int32
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		n := calls.Add(1)
		if n == 2 && (!strings.Contains(string(body), "首次解释") || !strings.Contains(string(body), "银行行长")) {
			t.Error("lost context")
		}
		if n == 1 {
			io.WriteString(w, `{"choices":[{"message":{"content":"首次解释 [1]"}}]}`)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"## 词义\n\n> 同一语境 [1]\n\n- 看读音\n- 看意思\n\n|字|读音|\n|---|---|\n|行|háng|"}}]}`)
	})
	click := func(s string) { t.Helper(); clickBatch(t, v, s) }
	click(locales.ReadingSelection())
	click(locales.ReadingCloseRead())
	r.tools.question = "找出关键词"
	v.Frame()
	click(locales.ReadingSavePrompt())
	r.tools.question = ""
	v.Frame()
	click(locales.ReadingPrompts())
	click("找出关键词")
	if r.tools.question != "找出关键词" || r.tools.mode != readingai.Ask {
		t.Fatal("template")
	}
	click(locales.ReadingPreview())
	click(locales.ReadingSend())
	if r.tools.item.ID == "" {
		t.Fatal("not saved", r.tools.message)
	}
	id := r.tools.item.ID
	r.tools.question = "用表格解释"
	v.Frame()
	click(locales.ReadingPreview())
	if !v.HasText("首次解释 [1]") || calls.Load() != 1 {
		t.Fatal("unchecked follow-up", v.Texts())
	}
	shot(t, v, "followup-preview")
	click(locales.ReadingSend())
	if r.tools.item.ID != id || r.tools.turn != 1 || len(r.tools.thread.Turns) != 2 {
		t.Fatal("lost turns")
	}
	shot(t, v, "followup")
	v.Scroll(900, 360, 0, 600)
	v.Frame()
	shot(t, v, "table")
	click(locales.ReadingSaveNote())
	v.Scroll(900, 360, 0, -600)
	v.Frame()
	click(locales.ReadingNewChat())
	if len(r.tools.thread.Turns) != 0 || r.tools.source.Text != "" {
		t.Fatal("new conversation retained data")
	}
	click(locales.ReadingHistory())
	if len(r.tools.entries) != 1 {
		t.Fatal("duplicate conversation")
	}
	shot(t, v, "history")
	click("找出关键词")
	click(locales.ReadingPrevTurn())
	if !v.HasText("首次解释 [1]") {
		t.Fatal("could not browse past reply", v.Texts())
	}
	click(locales.ReadingHistory())
	click(locales.ReadingRemoveItem())
	click(locales.ReadingConfirmRemove())
	if len(r.tools.entries) != 0 || r.tools.item.ID != "" {
		t.Fatal("retained deleted record")
	}
	r.closeTools()
	r.a.settings.Assistant.Enabled = false
	r.toggleTools(sectionAI)
	v.Frame()
	click(locales.ReadingNotes())
	click("用表格解释")
	if !r.tools.isNote || !strings.Contains(r.tools.answer.Text, "同一语境") || calls.Load() != 2 {
		t.Fatal("lost offline note")
	}
	v.Scroll(900, 360, 0, 600)
	v.Frame()
	click(locales.ReadingLocate() + " [1]")
	select {
	case <-r.commands:
	default:
		t.Fatal("missing note location")
	}
}

func TestAssistantChapterReviewAndPrivacy(t *testing.T) {
	var calls atomic.Int32
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		n := calls.Add(1)
		body, _ := io.ReadAll(req.Body)
		if n == 2 && !strings.Contains(string(body), "修改乙") {
			t.Error("incorrect selection")
		}
		if n >= 3 && strings.Contains(string(body), "原文甲") {
			t.Error("entire chapter sent again")
		}
		if n < 3 {
			io.WriteString(w, `{"choices":[{"message":{"content":"摘要 [1]"}}]}`)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"结论 [2] [9]"}}]}`)
	})
	r.evaluate = func(ctx context.Context, script string) (any, error) {
		if script == "globalThis.calibrenoReader?.passage(true,-1)" {
			return `[{"chapter":"第一章","text":"原文甲","locator":"epubcfi(/6/2)","part":0,"parts":2},{"chapter":"第一章","text":"原文乙","locator":"epubcfi(/6/4)","part":1,"parts":2}]`, nil
		}
		return nil, nil
	}
	click := func(s string) { t.Helper(); clickBatch(t, v, s) }
	click(locales.ReadingChapter())
	if !r.tools.allParts || r.tools.source.Text != "原文甲" {
		t.Fatal(r.tools.message, v.Texts())
	}
	click(locales.ReadingNextPart())
	r.tools.source.Text = "修改乙"
	v.Frame()
	click(locales.ReadingPreview())
	click(locales.ReadingNextPart())
	if !v.HasText("修改乙") || calls.Load() != 0 {
		t.Fatal("missing batch preview", v.Texts())
	}
	shot(t, v, "chapter")
	click(locales.ReadingSaveHistory())
	click(locales.ReadingSend())
	if calls.Load() != 3 || r.tools.keep || !v.HasText("[9] "+locales.ReadingNoReference()) {
		t.Fatal(r.tools.message, v.Texts())
	}
	click("[2]")
	select {
	case cmd := <-r.commands:
		if !strings.Contains(cmd, "/6/4") {
			t.Fatal(cmd)
		}
	default:
		t.Fatal("second citation did not jump")
	}
	r.tools.question = "细节"
	v.Frame()
	click(locales.ReadingPreview())
	snapshot := r.tools.preview.request.Preview()
	if len(snapshot.Sources) != 2 || snapshot.Sources[0].Text != "摘要" || len(snapshot.History) != 1 || snapshot.Requests != 1 {
		t.Fatal(snapshot)
	}
	click(locales.ReadingSend())
	if calls.Load() != 4 {
		t.Fatal(calls.Load())
	}
	items, err := r.a.readers.store.ListItems(t.Context(), r.session.PositionKey(), readingstate.Conversation)
	if err != nil || len(items) != 0 {
		t.Fatal("private session persisted")
	}
	click(locales.ReadingAgain())
	click(locales.ReadingPreview())
	if len(r.tools.preview.request.Preview().Sources) != 2 {
		t.Fatal("lost citations on retry")
	}
	r.a.settings.Assistant.Model = "another"
	r.sendQuestion()
	if calls.Load() != 4 || r.tools.preview != nil || !r.tools.bad {
		t.Fatal("configuration not rechecked")
	}
}

func TestAssistantSavedThreadValidation(t *testing.T) {
	var thread assistantThread
	_ = json.Unmarshal([]byte(`{"Sources":[],"Turns":[{}]}`), &thread)
	if thread.valid() {
		t.Fatal("invalid saved thread")
	}
	legacy := `{"Sources":[{"Chapter":"A","Locator":"epubcfi(/6/2)","Text":"hello"}],"Turns":[{"mode":"ask","question":"Q","answer":"A [1]"}]}`
	if err := json.Unmarshal([]byte(legacy), &thread); err != nil || !thread.valid() {
		t.Fatalf("cannot reopen old thread: %v", err)
	}
	thread.Sources[0].Locator = "https://example.org"
	if thread.valid() {
		t.Fatal("accepted external citation in a saved thread")
	}
}

func TestAssistantNarrowAndEnglish(t *testing.T) {
	r, _ := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) { t.Error("unexpected network") })
	r.readPassage(false, 0)
	r.tools.question = "Translate this term"
	view := ui.NewTester(r.view, 660, 460)
	i18n.SetLocaleFunc(func() string { return "en" })
	view.SetLocale("en")
	view.Frame()
	shot(t, view, "narrow-en")
	r.tools.question = ""
	r.tools.thread = assistantThread{Sources: []readingai.Fragment{r.tools.source.Fragment}, Turns: []readingai.Exchange{{Mode: readingai.Explain, Answer: "## Test\n\nA detail [1]."}}}
	r.tools.showTurn(0)
	view.Frame()
	shot(t, view, "narrow-answer")
	clickBatch(t, view, "【1】")
	select {
	case command := <-r.commands:
		if !strings.Contains(command, "epubcfi(/6/2)") {
			t.Fatal("bad inline destination")
		}
	default:
		t.Fatal("inline citation did not navigate")
	}
}

func TestAssistantFailedAndLateAnswers(t *testing.T) {
	r, _ := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"未完成"}}]}`+"\n\n")
	})
	r.readPassage(false, 0)
	r.reviewQuestion()
	r.sendQuestion()
	if !r.tools.bad || r.tools.streaming != "" || r.tools.answer.Text != "" || len(r.tools.thread.Turns) != 0 {
		t.Fatal("partial reply was retained")
	}
	job := r.startTool()
	r.closeTools()
	r.toggleTools(sectionAI)
	job.post(true, func(*readerTools) { t.Error("result from closed panel") })
	rows, err := r.a.readers.store.ListItems(t.Context(), r.session.PositionKey(), readingstate.Conversation)
	if err != nil || len(rows) > 0 {
		t.Fatal("saved a partial answer")
	}
}
