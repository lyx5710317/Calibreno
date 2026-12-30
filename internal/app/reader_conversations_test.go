//go:build !lite

package app

import (
	"context"
	"encoding/json"
	"fmt"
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

func clickReaderPrompt(t *testing.T, v *ui.Tester, label string) {
	t.Helper()
	clickBatch(t, v, locales.ReadingPrompts())
	clickBatch(t, v, label)
}

func chooseReaderScope(t *testing.T, v *ui.Tester, label string) {
	t.Helper()
	clickReaderPrompt(t, v, locales.ReadingReadScope())
	clickBatch(t, v, label)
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
	chooseReaderScope(t, v, locales.ReadingSelection())
	clickReaderPrompt(t, v, locales.ReadingCloseRead())
	if !r.tools.isQuickPrompt("close") || calls.Load() != 0 {
		t.Fatal("close reading should fill an editable draft")
	}
	r.tools.question = "找出关键词"
	v.Frame()
	clickReaderPrompt(t, v, locales.ReadingSavePrompt())
	r.tools.question = ""
	v.Frame()
	clickReaderPrompt(t, v, locales.ReadingPromptVariables())
	click("找出关键词")
	if r.tools.question != "找出关键词" || r.tools.mode != readingai.Ask {
		t.Fatal("template")
	}
	click(locales.ReadingComposeSend())
	if r.tools.item.ID == "" {
		t.Fatal("not saved", r.tools.message)
	}
	id := r.tools.item.ID
	r.tools.question = "用表格解释"
	v.Frame()
	if !v.HasText("首次解释 [1]") || calls.Load() != 1 {
		t.Fatal("unchecked follow-up", v.Texts())
	}
	click(locales.ReadingComposeSend())
	if r.tools.item.ID != id || len(r.tools.thread.Turns) != 2 {
		t.Fatal("lost turns")
	}
	shot(t, v, "followup")
	v.Scroll(900, 360, 0, 600)
	v.Frame()
	shot(t, v, "table")
	click(locales.ReadingSaveNote() + " · 2")
	if r.notes.editing() || len(r.notes.items) != 1 || r.tools.panel != sectionAI {
		t.Fatal("saving an answer must keep the conversation open")
	}
	v.Scroll(900, 360, 0, 600)
	v.Frame()
	click(locales.ReadingOpenNote() + " · 2")
	if r.notes.opened == nil || !strings.Contains(r.notes.opened.data.Answer, "同一语境") || calls.Load() != 2 {
		t.Fatal("saved answer opened a new draft or contacted the model")
	}
	click("【1】")
	select {
	case cmd := <-r.commands:
		if !strings.Contains(cmd, `visitNote("epubcfi(/6/2)")`) {
			t.Fatal(cmd)
		}
	default:
		t.Fatal("note's inline citation is not navigable")
	}
	click(locales.ReadingBack())
	if r.tools.panel != sectionAI || len(r.tools.thread.Turns) != 2 {
		t.Fatal("lost conversation after viewing saved answer")
	}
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

	if !v.HasText("首次解释 [1]") {
		t.Fatal("could not browse past reply", v.Texts())
	}
	click(locales.ReadingHistory())
	click(locales.ReadingMore() + " · " + r.tools.item.Title)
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
	if r.notes.opened == nil || !strings.Contains(r.notes.opened.data.Answer, "同一语境") || calls.Load() != 2 {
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
	click(locales.ReadingSummarizeChapter())
	if !r.tools.isQuickPrompt("chapter") || r.tools.source.Locator != "" || r.tools.pending != nil {
		t.Fatal("chapter template must only fill the draft")
	}
	r.readPassage(true, -1)
	r.tools.expanded = true
	v.Frame()
	if !r.tools.allParts || r.tools.source.Text != "原文甲" {
		t.Fatal(r.tools.message, v.Texts())
	}
	click(locales.ReadingNextPart())
	r.tools.source.Text = "修改乙"
	v.Frame()
	click(locales.ReadingMore())
	click(locales.ReadingSaveHistory())
	if r.tools.more {
		click(locales.ReadingMore())
	}
	click(locales.ReadingComposeSend())
	if r.tools.pending == nil || r.tools.pending.request.Preview().Sources[1].Text != "修改乙" || calls.Load() != 0 {
		t.Fatal("batch confirmation must use edited text")
	}
	shot(t, v, "chapter")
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
	r.resolveSubmission(r.prepareQuestion)
	snapshot := r.tools.pending.request.Preview()
	if len(snapshot.Sources) != 2 || snapshot.Sources[0].Text != "摘要" || len(snapshot.History) != 1 || snapshot.Requests != 1 {
		t.Fatal(snapshot)
	}
	r.sendQuestion()
	v.Frame()
	if calls.Load() != 4 {
		t.Fatal(calls.Load())
	}
	items, err := r.a.readers.store.ListItems(t.Context(), r.session.PositionKey(), readingstate.Conversation)
	if err != nil || len(items) != 0 {
		t.Fatal("private session persisted")
	}
	click(locales.ReadingAgain() + " · 2")
	r.resolveSubmission(r.prepareQuestion)
	if len(r.tools.pending.request.Preview().Sources) != 2 {
		t.Fatal("lost citations on retry")
	}
	r.a.settings.Assistant.Model = "another"
	r.sendQuestion()
	if calls.Load() != 4 || r.tools.pending != nil || !r.tools.bad {
		t.Fatal("configuration not rechecked")
	}
}

func TestAssistantSavedThreadValidation(t *testing.T) {
	legacy := `{"Sources":[{"Chapter":"A","Locator":"epubcfi(/6/2)","Text":"hello"}],"Turns":[{"mode":"ask","question":"Q","answer":"A [1]"},{"mode":"ask","question":"Q2","answer":"A2 [1]"}]}`
	thread, ok := decodeThread([]byte(legacy))
	if !ok || thread.Turns[1].Sources[0].Text != "hello" {
		t.Fatal("cannot open old citations")
	}
	data, _ := json.Marshal(thread)
	if _, ok := decodeThread(data); !ok {
		t.Fatal("upgraded thread rejected")
	}
	for _, bad := range []string{`{"Sources":[],"Turns":[{}]}`, strings.Replace(legacy, "epubcfi(/6/2)", "https://example.org", 1), strings.Replace(string(data), `"Version":2`, `"Version":99`, 1)} {
		if _, ok := decodeThread([]byte(bad)); ok {
			t.Fatal("invalid saved thread")
		}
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
	r.tools.addReply(readingai.Preview{Mode: readingai.Explain}, readingai.Answer{Text: "## Test\n\nA detail [1].", Context: []readingai.Fragment{r.tools.source.Fragment}})
	view.Frame()
	shot(t, view, "narrow-answer")
	r.tools.scroll.Y = 0
	view.Frame()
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

func TestAssistantChapterProgressAndStop(t *testing.T) {
	var calls atomic.Int32
	r, view := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		io.WriteString(w, `{"choices":[{"message":{"content":"分段摘要 [1]"}}]}`)
	})
	r.evaluate = func(context.Context, string) (any, error) {
		return `[{"text":"原文甲","locator":"epubcfi(/6/2)","part":0,"parts":2},{"text":"原文乙","locator":"epubcfi(/6/4)","part":1,"parts":2}]`, nil
	}
	r.readPassage(true, -1)
	r.tools.question = "概括变化"
	r.prepareQuestion()
	// Queue UI updates so Stop can race an already posted result.
	var queue []func()
	post := r.a.post
	r.a.post = func(fn func()) { queue = append(queue, fn) }
	r.sendQuestion()
	r.a.post = post
	view.SetSize(660, 460)
	steps := []string{locales.ReadingSummarizing() + " 1 / 2", locales.ReadingSummarizing() + " 2 / 2", locales.ReadingMerging()}
	if len(queue) <= len(steps) || calls.Load() != 3 {
		t.Fatal("missing chapter progress", len(queue))
	}
	for i, want := range steps {
		queue[i]()
		view.Frame()
		if _, ok := view.Find(locales.ReadingStop()); !view.HasText(want) || !ok {
			t.Fatal("missing step or stop", want, view.Texts())
		}
	}
	shot(t, view, "summary-merge")
	clickBatch(t, view, locales.ReadingStop())
	for _, update := range queue[len(steps):] {
		update()
	}
	view.Frame()
	if !view.HasText(locales.ReadingStopped()) || r.tools.question != "概括变化" || r.tools.streaming != "" || r.tools.progress != "" ||
		len(r.tools.thread.Turns) != 0 || r.tools.item.ID != "" || !r.tools.allParts {
		t.Fatal("stop lost the draft or let a late reply through", view.Texts())
	}
	clickBatch(t, view, locales.ReadingDirectRetry())
	if calls.Load() != 3 || r.tools.pending == nil || r.tools.pending.request.Preview().Requests != 3 {
		t.Fatal("retry bypassed review")
	}
}

func TestAssistantReportLayout(t *testing.T) {
	if got := readingMarkdown("**渡口**\n停航 [1] [8]", 1); got != "**渡口**\n\n停航 [【1】](#source-1) [8]" {
		t.Fatal(got)
	}
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected generation") })
	r.tools.thread.Turns = []assistantTurn{{
		Exchange: readingai.Exchange{Mode: readingai.Report, Question: "船夫为什么没有开船？",
			Answer: "约定的信号还没到。\n\n### 原文与证据\n\n两声才开船 [1]，当天只响了一声 [2]。\n\n### 不同解读\n\n遵守约定也避免了冒险。\n\n### 局限与追问\n\n阿南是否事先知道引桥已断？"},
		Sources:  []readingai.Fragment{{Text: "约定", Locator: "epubcfi(/6/2)"}, {Text: "停航", Locator: "epubcfi(/6/4)"}},
		Material: assistantMaterial{Scope: readingai.ReadSoFar},
	}}
	v.SetSize(1180, 900)
	v.Frame()
	shot(t, v, "report")
	v.SetDark(true)
	v.Frame()
	shot(t, v, "report-dark")
	clickBatch(t, v, "【2】")
	select {
	case cmd := <-r.commands:
		if !strings.Contains(cmd, `visitCitation("epubcfi(/6/4)")`) {
			t.Fatal(cmd)
		}
	default:
		t.Fatal("report citation missing")
	}
}

func TestAssistantFailedAndLateAnswers(t *testing.T) {
	r, _ := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"未完成"}}]}`+"\n\n")
	})
	r.readPassage(false, 0)
	r.prepareQuestion()
	r.sendQuestion()
	if !r.tools.bad || r.tools.streaming != "" || len(r.tools.thread.Turns) != 0 {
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

func TestAssistantFailedFollowUpRetriesExplicitly(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		want   func() string
	}{
		{"unauthorized", http.StatusUnauthorized, locales.ReadingErrorAuth},
		{"forbidden", http.StatusForbidden, locales.ReadingErrorAuth},
		{"rate limit", http.StatusTooManyRequests, locales.ReadingErrorBusy},
		{"unavailable", http.StatusServiceUnavailable, locales.ReadingErrorNetwork},
		{"incomplete answer", http.StatusOK, locales.ReadingErrorData},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			r, view := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
				n := calls.Add(1)
				if n == 3 {
					raw, _ := io.ReadAll(req.Body)
					if !strings.Contains(string(raw), "请再解释一次") || !strings.Contains(string(raw), "complete [1]") {
						t.Error("retry lost context")
					}
				}
				if n == 2 {
					if tc.status != http.StatusOK {
						http.Error(w, "private provider details", tc.status)
						return
					}
					w.Header().Set("Content-Type", "text/event-stream")
					io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"partial"}}]}`+"\n\n")
					io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"length"}]}`+"\n\ndata: [DONE]\n\n")
					return
				}
				io.WriteString(w, `{"choices":[{"message":{"content":"complete [1]"}}]}`)
			})
			r.readPassage(false, 0)
			r.prepareQuestion()
			r.sendQuestion()
			saved := r.tools.item
			if saved.ID == "" {
				t.Fatal("missing first turn")
			}
			const draft = "请再解释一次"
			source := r.tools.source.Fragment
			r.tools.question = draft
			r.prepareQuestion()
			r.sendQuestion()
			if !r.tools.bad || r.tools.message != tc.want() || r.tools.pending != nil || r.tools.streaming != "" {
				t.Fatal("unexpected failure state", r.tools.message)
			}
			if r.tools.question != draft || r.tools.source.Fragment != source || len(r.tools.thread.Turns) != 1 {
				t.Fatal("failed follow-up lost the draft or changed the conversation")
			}
			items, err := r.a.readers.store.ListItems(t.Context(), r.positionKey(), readingstate.Conversation)
			if err != nil || len(items) != 1 || items[0] != saved {
				t.Fatal("failure changed the saved conversation", err)
			}
			r.sendQuestion()
			view.Frame()
			if calls.Load() != 2 {
				t.Fatal("automatic retry")
			}
			clickBatch(t, view, locales.ReadingDirectRetry())
			if calls.Load() != 3 || r.tools.bad || len(r.tools.thread.Turns) != 2 || r.tools.item.ID != saved.ID || r.tools.item.Updated <= saved.Updated {
				t.Fatal("retry did not continue the saved thread")
			}
		})
	}
}

func TestAssistantThreeTurnsChangeSelection(t *testing.T) {
	var calls atomic.Int32
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		data, _ := io.ReadAll(req.Body)
		body := string(data)
		n := calls.Add(1)
		if strings.Contains(body, "epubcfi") || (n > 1 && (strings.Contains(body, "第一段") || strings.Contains(body, "答复1"))) {
			t.Error("locator or other passage sent")
		}
		if n == 3 && !strings.Contains(body, "答复2") {
			t.Error("same passage history missing")
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":"答复%d [1]"}}]}`, n)
	})
	click := func(label string) { t.Helper(); clickBatch(t, v, label) }
	r.hideTools()
	r.evaluate = func(_ context.Context, script string) (any, error) {
		switch script {
		case "globalThis.calibrenoReader?.takeSelection(11)":
			return `{"chapter":"甲","locator":"epubcfi(/6/2)","part":0,"parts":1,"text":"第一段"}`, nil
		case "globalThis.calibrenoReader?.takeSelection(12)":
			return `{"chapter":"乙","locator":"epubcfi(/6/4)","part":0,"parts":1,"text":"第二段"}`, nil
		}
		t.Fatalf("unexpected bridge call %s", script)
		return nil, nil
	}
	r.askSelection(11)
	v.Frame()
	v.Type("第一问")
	v.Frame()
	if r.tools.question != "第一问" || r.tools.source.Text != "第一段" || calls.Load() != 0 {
		t.Fatalf("one-click draft %q %q", r.tools.question, r.tools.source.Text)
	}
	click(locales.ReadingComposeSend())
	r.tools.question = "第二问"
	r.askSelection(12)
	v.Frame()
	if r.tools.question != "第二问" || len(r.tools.thread.Turns) != 1 {
		t.Fatal("replacement lost draft or history")
	}
	r.resolveSubmission(r.prepareQuestion)
	if r.tools.pending == nil || len(r.tools.pending.request.Preview().History) != 0 {
		t.Fatal("new selection did not reset request history")
	}
	r.sendQuestion()
	v.Frame()
	r.tools.question = "第三问"
	v.Frame()
	r.resolveSubmission(r.prepareQuestion)
	if calls.Load() != 2 || r.tools.pending == nil || len(r.tools.pending.request.Preview().History) != 1 {
		t.Fatal("matching follow-up lost history")
	}
	r.sendQuestion()
	v.Frame()
	if len(r.tools.thread.Turns) != 3 || calls.Load() != 3 {
		t.Fatalf("turns or calls: %d %d", len(r.tools.thread.Turns), calls.Load())
	}
	v.SetSize(1180, 1050)
	v.SetDark(true)
	v.Frame()
	shot(t, v, "three-turns-dark")
	for n := 1; n <= 3; n++ {
		if !v.HasText(fmt.Sprintf("答复%d [1]", n)) {
			t.Fatalf("missing reply %d", n)
		}
	}
	current := r.tools.item
	r.tools.resetAssistant()
	r.browseAssistant(readingstate.Conversation)
	r.openAssistantItem(current)
	v.Frame()
	if len(r.tools.thread.Turns) != 3 || r.tools.source.Text != "第二段" {
		t.Fatal("restore lost last material")
	}
	r.tools.scroll.Y = 0
	v.Frame()
	click("【1】")
	select {
	case cmd := <-r.commands:
		if !strings.Contains(cmd, `visitCitation("epubcfi(/6/2)")`) {
			t.Fatal(cmd)
		}
	default:
		t.Fatal("first citation not navigable")
	}
	for i, locator := range []string{"epubcfi(/6/2)", "epubcfi(/6/4)", "epubcfi(/6/4)"} {
		if r.tools.thread.Turns[i].Sources[0].Locator != locator {
			t.Fatal("citation rebound", i)
		}
	}
	r.noteFromAnswer(r.tools.thread.Turns[0])
	r.saveNote()
	r.tools.question = "待发问题"
	r.showNotes()
	if len(r.notes.items) != 1 {
		t.Fatal("missing note")
	}
	r.openNote(r.notes.items[0].Item)
	v.Frame()
	if r.notes.opened == nil || r.notes.opened.data.Sources[0].Text != "第一段" {
		t.Fatal("note used latest sources")
	}
	click(locales.ReadingBack())
	click(locales.ReadingBack())
	if r.tools.question != "待发问题" || r.tools.source.Text != "第二段" || r.tools.scroll.Y != 0 {
		t.Fatal("browsing a note lost the draft or scroll position")
	}
	chooseReaderScope(t, v, locales.ReadingChat())
	if r.tools.source.Locator != "" || len(r.tools.thread.Turns) != 3 || r.tools.question != "待发问题" {
		t.Fatal("removing the excerpt changed history")
	}
	r.prepareQuestion()
	r.sendQuestion()
	if calls.Load() != 3 {
		t.Fatal("missing source sent")
	}
}

func TestAssistantOfflineDraftAndCollapse(t *testing.T) {
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") })
	conf := r.a.settings.Assistant
	r.a.settings.Assistant = settings.ReadingService{}
	v.Frame()
	v.Type("离线问题")
	v.Frame()
	if r.tools.question != "离线问题" || !v.HasText(locales.ReadingConnect()) {
		t.Fatal("cannot draft before setup", r.tools.question)
	}
	r.readPassage(false, 0)
	r.a.settings.Assistant = conf
	r.a.refreshReaderTools(sectionAI)
	v.Frame()
	r.prepareQuestion()
	if r.tools.pending == nil || r.tools.pending.request.Preview().Question != "离线问题" {
		t.Fatal("setup lost draft")
	}
	r.hideTools()
	r.hideTools() // opening contents while collapsed should keep the draft
	if r.tools.pending != nil || r.tools.panel != 0 {
		t.Fatal("collapsed panel retained a confirmation")
	}
	r.toggleTools(sectionAI)
	r.toggleTools(sectionDAV)
	v.Frame()
	r.toggleTools(sectionAI)
	v.Frame()
	if r.tools.question != "离线问题" || r.tools.source.Text == "" {
		t.Fatal("panel switch lost draft")
	}
	r.prepareQuestion()
	r.a.settings.Assistant.Model = "new"
	r.a.refreshReaderTools(sectionAI)
	r.sendQuestion()
	if r.tools.pending != nil || r.tools.question != "离线问题" {
		t.Fatal("reauthorization required")
	}
	job := r.startTool()
	r.hideTools()
	v.Frame()
	if job.ctx.Err() != nil || !v.HasText(locales.ReadingStop()) {
		t.Fatal("hiding stopped work or hid stop")
	}
	clickBatch(t, v, locales.ReadingStop())
	if job.ctx.Err() == nil {
		t.Fatal("stop ignored")
	}
	r.stopWatching()
	if r.parked != nil || r.tools.question != "" || r.tools.source.Text != "" {
		t.Fatal("closed reader retained draft")
	}
}

func TestAssistantFailedReplacementAndCancellation(t *testing.T) {
	r, _ := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") })
	r.readPassage(false, 0)
	r.tools.question = "pending"
	r.prepareQuestion()
	if r.tools.pending == nil {
		t.Fatal("first draft")
	}
	r.evaluate = func(context.Context, string) (any, error) { return "null", nil }
	r.askSelection(9)
	r.sendQuestion()
	if !r.tools.bad || r.tools.pending != nil || r.tools.question != "pending" || r.tools.source.Locator != "" {
		t.Fatal("invalid selection left stale content")
	}
	var work func()
	r.a.run = func(fn func()) { work = fn }
	r.askSelection(10)
	r.stopAssistant()
	work()
	if r.tools.source.Locator != "" || r.tools.question != "pending" {
		t.Fatal("cancelled selection changed the draft")
	}
}

func TestAssistantReadingEarlierTurnDoesNotJump(t *testing.T) {
	var data readerTools
	data.resetAssistant()
	answer := readingai.Answer{Text: "first", Context: []readingai.Fragment{{Locator: "epubcfi(/6/2)", Text: "selected"}}}
	data.addReply(readingai.Preview{Mode: readingai.Explain}, answer)
	data.scroll.Y, data.scroll.MaxY = 17, 180
	data.addReply(readingai.Preview{Mode: readingai.Ask, Question: "next"}, answer)
	if data.scroll.Y != 17 {
		t.Fatal("final answer moved a reader reviewing history")
	}
}
