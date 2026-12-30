//go:build !lite

package app

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
)

func TestComposerQuoteEditAndSend(t *testing.T) {
	var calls atomic.Int32
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		if !strings.Contains(string(body), "译成自然流畅的英语") || strings.Count(string(body), "若夫霪雨霏霏") != 1 || strings.Contains(string(body), "epubcfi") {
			t.Error("provider did not receive just the edited question and single source")
		}
		calls.Add(1)
		io.WriteString(w, `{"choices":[{"message":{"content":"In the relentless rain [1]"}}]}`)
	})
	r.book.Title = "岳阳楼记"
	r.a.settings.Assistant.Model = "deepseek-flash"
	r.evaluate = func(_ context.Context, script string) (any, error) {
		if !strings.HasSuffix(script, ".takeSelection(7)") {
			t.Fatal(script)
		}
		return `{"chapter":"第三段","locator":"epubcfi(/6/2)","part":0,"parts":1,"text":"若夫霪雨霏霏，连月不开，阴风怒号，浊浪排空。"}`, nil
	}

	v.SetSize(1320, 850)
	r.askSelection(7)
	v.Frame()
	sidebarShot(t, v, "compose-quote")
	if r.tools.question != "" || r.tools.pending != nil || r.tools.expanded || v.HasText(locales.ReadingTranslate()) || v.HasText(locales.ReadingExplain()) {
		t.Fatal(v.Texts())
	}
	v.Type("自己写")
	v.Frame()
	v.Key(ui.Shift, ui.KeyEnter)
	v.Frame()
	v.Type("补充一句")
	v.Frame()
	if r.tools.question != "自己写\n补充一句" || calls.Load() != 0 {
		t.Fatalf("newline %q", r.tools.question)
	}
	clickReaderPrompt(t, v, locales.ReadingTranslate())
	sidebarShot(t, v, "compose-translate")
	if len(r.drafts) != 1 || r.drafts[0].question != "自己写\n补充一句" || r.tools.question != locales.ReadingQuickTranslateText() {
		t.Fatal("original draft or template lost")
	}
	clickReaderPrompt(t, v, locales.ReadingCloseRead())
	if !r.tools.isQuickPrompt("close") || len(r.drafts) != 1 {
		t.Fatal("unexpected extra draft")
	}
	clickReaderPrompt(t, v, locales.ReadingTranslate())
	r.tools.question = strings.Replace(r.tools.question, "简体中文", "英语", 1)
	v.Frame()
	if calls.Load() != 0 || r.tools.pending != nil {
		t.Fatal("draft sent early")
	}
	v.Key(0, ui.KeyEnter)
	v.Frame()
	if calls.Load() != 1 || len(r.tools.thread.Turns) != 1 || r.tools.question != "" {
		t.Fatal("Enter should send a simple explicit selection once", v.Texts())
	}
	sidebarShot(t, v, "compose-follow")
	clickReaderPrompt(t, v, locales.ReadingQuickExample())
	if !r.tools.canFollowUp() || r.tools.question != locales.ReadingQuickExampleText() {
		t.Fatal("follow-up not populated")
	}
	r.resolveSubmission(r.prepareQuestion)
	if calls.Load() != 1 || r.tools.pending == nil || len(r.tools.pending.request.Preview().History) != 1 {
		t.Fatal("history must be reviewed before sending")
	}
	r.tools.dismissRequest()
	v.Frame()
	chooseReaderScope(t, v, locales.ReadingChat())
	if r.tools.source.Locator != "" || r.tools.question != locales.ReadingQuickExampleText() {
		t.Fatal("detaching text also removed the question")
	}
}

func TestComposerChapterAndScope(t *testing.T) {
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected send") })
	var chapters, searches int
	r.evaluate = func(_ context.Context, script string) (any, error) {
		switch {
		case strings.Contains(script, ".passage(true,-1)"):
			chapters++
			return `[{"chapter":"第一章","text":"阿南住在渡口，听见了钟声。","href":"ch1","locator":"epubcfi(/6/2)","part":0,"parts":1}]`, nil
		case strings.Contains(script, ".searchBook("):
			searches++
			if strings.HasSuffix(script, ",true)") {
				return entireBook, nil
			}
			return limitedBook, nil
		}
		t.Fatal(script)
		return nil, nil
	}
	click := func(s string) { t.Helper(); clickBatch(t, v, s) }
	v.SetSize(1320, 850)
	v.Frame()
	click(locales.ReadingSummarizeChapter())
	sidebarShot(t, v, "compose-chapter")
	if chapters != 0 || r.tools.question != locales.ReadingQuickChapterText() || r.tools.pending != nil || v.HasText(locales.ReadingChapterWarning()) {
		t.Fatal("missing chapter draft", v.Texts())
	}
	r.tools.question = r.tools.question + " 请控制在 120 字以内。"
	v.Frame()
	r.resolveSubmission(r.prepareQuestion)
	if chapters != 1 || r.tools.pending == nil || !strings.Contains(r.tools.pending.request.Preview().Question, "120") {
		t.Fatal("not reviewed")
	}
	r.tools.dismissRequest()
	v.Frame()
	click(locales.ReadingQuickPeople())
	sidebarShot(t, v, "compose-people")
	if searches != 0 || !r.tools.pendingScope.IsSearch() || r.tools.lookup.whole || r.tools.source.Locator != "" || r.tools.question != locales.ReadingQuickPeopleText() {
		t.Fatal("lookup draft not isolated")
	}
	click(locales.ReadingQuickBook())
	if searches != 0 || r.tools.pendingScope != readingai.WholeBook || !strings.Contains(r.tools.question, "全书抽样") || v.HasText(locales.ReadingQuery()) {
		t.Fatal("whole book must be draft-only")
	}
	click(locales.ReadingComposeSend())
	if searches != 1 || r.tools.material.Scope != readingai.WholeBook || r.tools.pending == nil || !r.tools.pending.inline || r.tools.lookup.whole || r.tools.expanded {
		t.Fatal("whole-book search must be local and one-shot")
	}
	if r.tools.pending == nil || len(r.tools.pending.request.Preview().Sources) != 2 {
		t.Fatal("scope not reviewed")
	}
}

func TestComposerCustomVariablesAndLayout(t *testing.T) {
	var sent atomic.Int32
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		if !strings.Contains(string(raw), "我的副本") || strings.Contains(string(raw), "银行行长在看书") {
			t.Error("incorrect selection")
		}
		sent.Add(1)
		io.WriteString(w, `{"choices":[{"message":{"content":"解释 [1]"}}]}`)
	})
	r.readPassage(false, 0)
	r.tools.question = "用{{ language }}解释{{selection}}，限{{word_count}}字。"
	v.Frame()
	click := func(s string) { t.Helper(); clickBatch(t, v, s) }
	for _, label := range []string{locales.ReadingComposeLanguage(), locales.ReadingComposeWords()} {
		if _, ok := v.Find(label); ok {
			t.Fatal("unexpected variable input", label)
		}
	}
	r.tools.language = "法语"
	r.tools.wordCount = "80"
	v.Frame()
	sidebarShot(t, v, "compose-vars")
	r.resolveSubmission(r.prepareQuestion)
	if r.tools.pending == nil || r.tools.pending.request.Preview().Question != "用法语解释[1]，限80字。" {
		t.Fatal("variables not reviewed")
	}
	r.tools.dismissRequest()
	v.Frame()
	click(locales.ReadingPrompts())
	click(locales.ReadingManageQuick())
	if r.tools.layout == nil {
		t.Fatal("quick settings not connected")
	}
	click(locales.ReadingBack())
	click(locales.ReadingExpand())
	if !r.tools.expanded {
		t.Fatal("cannot edit copy")
	}
	r.tools.source.Text = "我的副本"
	v.Frame()
	click(locales.ReadingCollapse())
	r.tools.question = "请解释这句话"
	v.Frame()
	click(locales.ReadingComposeSend())
	if sent.Load() != 1 || r.tools.pending != nil || len(r.tools.thread.Turns) != 1 || !r.tools.lastTurn().Edited {
		t.Fatal("single edited passage did not go directly to the provider")
	}
}

func TestComposerResizeAndIME(t *testing.T) {
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected send") })
	r.readPassage(false, 0)
	v.Frame()
	v.Type("想问")
	v.Frame()
	v.Compose("shenme", 6)
	v.Frame()
	v.Key(0, ui.KeyEnter)
	v.Frame()
	if r.tools.pending != nil || r.tools.question != "想问" || r.tools.bad {
		t.Fatal("confirming an IME candidate should not submit a question")
	}
	v.Compose("", 0)
	v.Frame()
	v.Compose("ma", 2)
	v.Key(0, ui.KeyEnter)
	v.Frame()
	if r.tools.pending != nil || r.tools.question != "想问" || r.tools.bad {
		t.Fatal("candidate and Enter within one frame submitted the draft")
	}
	v.Compose("", 0)
	v.Frame()
	handle, ok := v.Find(locales.ReadingComposeSize())
	if !ok {
		t.Fatal("missing resize handle")
	}
	x, y := handle.X+handle.W/2, handle.Y+handle.H/2
	v.Press(x, y)
	v.Frame()
	v.Move(x, y-84)
	v.Frame()
	v.Release(x, y-84)
	v.Frame()
	if r.tools.composerHeight < 100 || r.tools.composerHeight > 200 {
		t.Fatal("drag did not resize input", r.tools.composerHeight)
	}
	v.SetSize(660, 460)
	v.SetDark(true)
	v.SetScale(1.5)
	r.tools.question = strings.Repeat("很长的自定义提问", 50) + " {{language}} {{word_count}}"
	v.Frame()
	shot(t, v, "compose-small")
	for _, name := range []string{locales.ReadingComposeSend(), locales.ReadingPrompts(), locales.ReadingDetach(), locales.ReadingQuestion()} {
		rect, ok := v.Find(name)
		if !ok || rect.X < 316 || rect.X+rect.W > 645 || rect.Y < 56 || rect.Y+rect.H > 460 {
			t.Errorf("outside sidebar %q %v", name, rect)
		}
	}
}

func TestComposerMultiPartTasks(t *testing.T) {
	var calls atomic.Int32
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		io.WriteString(w, `{"choices":[{"message":{"content":"风声 [1]"}}]}`)
	})
	r.evaluate = func(_ context.Context, script string) (any, error) {
		if !strings.HasSuffix(script, ".passage(true,-1)") {
			t.Fatal(script)
		}
		return `[{"chapter":"第一章","href":"ch1","text":"夜里起了风。","locator":"epubcfi(/6/2)","part":0,"parts":2},{"chapter":"第一章","href":"ch1","text":"风中有人敲门。","locator":"epubcfi(/6/4)","part":1,"parts":2}]`, nil
	}
	click := func(s string) { t.Helper(); clickBatch(t, v, s) }
	click(locales.ReadingQuickForeshadow())
	if r.tools.allParts || v.HasText(locales.ReadingQuickAll()) || r.tools.pendingScope != readingai.Chapter {
		t.Fatal("missing multi-part task", v.Texts())
	}
	click(locales.ReadingQuickAnnotate())
	click(locales.ReadingComposeSend())
	if calls.Load() != 0 || r.tools.pending == nil {
		t.Fatal("multi-part question must not skip review")
	}
	if p := r.tools.pending.request.Preview(); p.Requests != 3 || p.Mode != readingai.Ask || p.Question != locales.ReadingQuickAnnotateText() {
		t.Fatal(p)
	}
	if !r.tools.pending.inline || v.HasText(locales.ReadingQuickAll()) || v.HasText(locales.ReadingSummaryAll()) || v.HasText(locales.ReadingSource()) {
		t.Fatal("unexpected source editor while confirming a long chapter")
	}
	sidebarShot(t, v, "chat-long")
	click(locales.ReadingSend())
	if calls.Load() != 3 || len(r.tools.thread.Turns) != 1 {
		t.Fatal("wrong number of calls or turns", v.Texts())
	}
	turn := r.tools.thread.Turns[0]
	if turn.ChapterSummary || turn.Mode != readingai.Ask || turn.Material.Scope != readingai.Digest || len(r.notes.items) > 0 {
		t.Fatal("annotation suggestions saved as summary or note")
	}
}
