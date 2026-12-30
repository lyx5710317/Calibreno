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

	"github.com/egoist/mygo/i18n"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
)

func TestReadingSidebarLongReplyScroll(t *testing.T) {
	body := strings.Repeat("渡口的铜铃并没有响第二次。阿南继续等候，直到站长宣布停航。[1]\n\n", 18)
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, body)
	})
	v.SetSize(660, 460)
	v.SetScale(1.5)
	r.readPassage(false, 0)
	r.tools.question = "解释这句话"
	r.prepareQuestion()
	var pending []func()
	post := r.a.post
	r.a.post = func(fn func()) { pending = append(pending, fn) }
	r.sendQuestion()
	r.a.post = post
	if len(pending) != 2 {
		t.Fatal("expected a text update followed by completion", len(pending))
	}
	pending[0]()
	v.Frame()
	if r.tools.scroll.MaxY < 300 || r.tools.scroll.Y != r.tools.scroll.MaxY {
		t.Fatal("stream does not follow its end", r.tools.scroll)
	}
	v.Move(465, 222)
	v.Scroll(465, 222, 0, -220)
	v.Frame()
	y := r.tools.scroll.Y
	if y <= 0 || y >= r.tools.scroll.MaxY {
		t.Fatal("could not scroll back", r.tools.scroll)
	}
	r.selectTab(sectionNotes)
	v.Frame()
	r.selectTab(sectionAI)
	v.Frame()
	if r.tools.scroll.Y != y {
		t.Fatal("switching tabs interrupted reading", y, r.tools.scroll)
	}
	shot(t, v, "long-stream")
	pending[1]()
	v.Frame()
	shot(t, v, "long-completed")
	if r.tools.scroll.Y != y {
		t.Errorf("completion interrupted reading: %v -> %v, max %v", y, r.tools.scroll.Y, r.tools.scroll.MaxY)
	}
}

func TestReadingSidebarDraftAfterNewerReply(t *testing.T) {
	var calls atomic.Int32
	r, _ := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		fmt.Fprintf(w, `{"choices":[{"message":{"content":"回答%d [1]"}}]}`, calls.Add(1))
	})
	r.readPassage(false, 0)
	r.tools.question = "第一问"
	r.prepareQuestion()
	r.sendQuestion()
	first := r.tools.item
	r.tools.question = "暂存的第三问"
	r.newConversation()
	r.newConversation()
	r.browseAssistant(readingstate.Conversation)
	r.openAssistantItem(first)
	r.tools.question = "第二问"
	r.prepareQuestion()
	r.sendQuestion()
	r.browseAssistant(readingstate.Conversation)
	r.restoreDraft(0)
	if r.tools.question != "暂存的第三问" || r.tools.pending != nil || calls.Load() != 2 {
		t.Fatal("lost question or sent a restored draft")
	}
	r.prepareQuestion()
	if r.tools.pending == nil || len(r.tools.pending.request.Preview().History) != 2 {
		t.Error("restored draft has stale history")
	}
	r.sendQuestion()
	row := r.tools.item
	raw, err := r.a.readers.store.LoadItem(t.Context(), r.positionKey(), readingstate.Conversation, row)
	thread, ok := decodeThread(raw)
	if err != nil || !ok || row.ID != first.ID || len(thread.Turns) != 3 || thread.Turns[1].Question != "第二问" || thread.Turns[2].Question != "暂存的第三问" {
		t.Fatal("draft did not append to the latest saved conversation", err, r.tools.message)
	}
}

func TestReadingSidebarRepeatKeepsTypedQuestion(t *testing.T) {
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") })
	r.readPassage(false, 0)
	r.tools.question = "旧问题"
	r.prepareQuestion()
	r.tools.addReply(r.tools.pending.request.Preview(), readingai.Answer{
		Text: "原回答 [1]", Context: []readingai.Fragment{r.tools.source.Fragment},
	})
	r.tools.question = "还没写完的追问"
	v.Frame()
	again := locales.ReadingAgain() + " · 1"
	clickBatch(t, v, again)
	clickBatch(t, v, again)
	if len(r.drafts) != 1 || r.tools.question != "旧问题" || r.tools.pending != nil {
		t.Fatal("repeat lost the draft or duplicated it", len(r.drafts))
	}
	clickBatch(t, v, locales.ReadingHistory())
	clickBatch(t, v, locales.ReadingDraft()+" · 还没写完的追问")
	if r.tools.question != "还没写完的追问" || r.tools.pending != nil {
		t.Fatal("could not recover the original question")
	}
}

func TestReadingSidebarRetryFits(t *testing.T) {
	var calls atomic.Int32
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"未完成"}}]}`+"\n\n")
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"回答完整 [1]"}}]}`)
	})
	r.readPassage(false, 0)
	r.tools.question = "请帮我解释这段文字"
	r.prepareQuestion()
	r.sendQuestion()
	if !r.tools.retry || len(r.tools.thread.Turns) != 0 {
		t.Fatal("partial reply became a saved turn")
	}
	v.SetSize(660, 460)
	for _, lang := range []string{"zh-Hans", "en"} {
		i18n.SetLocaleFunc(func() string { return lang })
		v.SetLocale(lang)
		for _, scale := range []float32{1.25, 1.5} {
			v.SetScale(scale)
			v.Frame()
			shot(t, v, fmt.Sprintf("retry-%s-%g", lang, scale))
			for _, label := range []string{locales.ReadingPrompts(), locales.ReadingDirectRetry()} {
				b, ok := v.Find(label)
				if !ok || b.X < 316 || b.X+b.W > 644 || b.Y < 56 || b.Y+b.H > 460 {
					t.Errorf("retry controls outside sidebar: %s %g %q %v", lang, scale, label, b)
				}
			}
		}
	}
	clickBatch(t, v, locales.ReadingDirectRetry())
	if calls.Load() != 2 || len(r.tools.thread.Turns) != 1 || r.tools.thread.Turns[0].Answer != "回答完整 [1]" {
		t.Fatal("retry failed")
	}
}

func TestReadingSidebarNoteReadingPosition(t *testing.T) {
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected provider request") })
	r.readPassage(false, 0)
	r.tools.addReply(readingai.Preview{Mode: readingai.Explain}, readingai.Answer{
		Text:    strings.Repeat("### 渡口\n\n阿南遵守了约定。[1]\n\n", 12),
		Context: []readingai.Fragment{r.tools.source.Fragment},
	})
	r.tools.question = "离开前的追问"
	r.saveAnswer(r.tools.thread.Turns[0])
	r.saveAnswer(r.tools.thread.Turns[0])
	v.SetSize(660, 460)
	v.SetScale(1.25)
	v.Frame()
	if r.notes.opened == nil || len(r.notes.items) != 1 {
		t.Fatal("answer was not opened as a single saved note")
	}
	v.Move(467, 275)
	v.Scroll(467, 275, 0, 160)
	v.Frame()
	y := r.notes.opened.scroll.Y
	if y <= 0 || y >= r.notes.opened.scroll.MaxY {
		t.Fatal("could not scroll the note", y)
	}
	clickBatch(t, v, locales.ReadingBookmarks())
	clickBatch(t, v, locales.ReadingNotes())
	if r.notes.opened == nil || r.notes.opened.scroll.Y != y {
		t.Fatal("tab switch reset note position")
	}
	clickBatch(t, v, locales.ReadingEditNote())
	clickBatch(t, v, locales.ReadingCancelEdit())
	if r.notes.opened.scroll.Y != y {
		t.Fatal("editing reset note position")
	}
	clickBatch(t, v, locales.ReadingPlainNav())
	if r.tools.question != "离开前的追问" {
		t.Fatal("note or bookmark lost follow-up")
	}
}

func TestReadingSidebarSearchDraft(t *testing.T) {
	var calls atomic.Int32
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		if calls.Add(1) == 2 {
			body, _ := io.ReadAll(req.Body)
			if !strings.Contains(string(body), "什么是比喻") || strings.Contains(string(body), "阿南") || strings.Contains(string(body), "船夫") {
				t.Error("ordinary chat included previous search material")
			}
			io.WriteString(w, `{"choices":[{"message":{"content":"用相似的事物来说明另一件事。"}}]}`)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"船夫 [1]"}}]}`)
	})
	r.evaluate = func(ctx context.Context, script string) (any, error) {
		if strings.HasSuffix(script, ",true)") {
			return entireBook, nil
		}
		if strings.Contains(script, ".searchBook(") {
			return limitedBook, nil
		}
		if strings.Contains(script, "withinReadBoundary") {
			return true, nil
		}
		return nil, nil
	}
	r.tools.beginLookup()
	r.tools.lookup.query, r.tools.lookup.whole = "阿南", true
	r.tools.question = "阿南的身份是什么？"
	r.searchBook()
	r.prepareQuestion()
	r.newConversation()
	r.newConversation()
	r.restoreDraft(0)
	if r.tools.pending != nil || !r.tools.lookup.open || r.tools.lookup.whole || r.tools.source.Locator != "" || len(r.tools.lookup.selected()) != 0 || r.tools.lookup.query != "阿南" {
		t.Fatal("restoring the draft lost keywords or kept unread evidence")
	}
	r.searchBook()
	r.prepareQuestion()
	if r.tools.pending == nil || r.tools.pending.material.Scope != readingai.ReadSoFar || calls.Load() != 0 {
		t.Fatal("unexpected scope or automatic request")
	}
	r.sendQuestion()
	if calls.Load() != 1 || len(r.tools.thread.Turns) != 1 {
		t.Fatal("missing search answer")
	}
	i18n.SetLocaleFunc(func() string { return "en" })
	v.SetLocale("en")
	v.SetSize(660, 460)
	v.SetScale(1.5)
	v.Frame()
	shot(t, v, "search-follow-up-en")
	for _, action := range []string{locales.ReadingPrompts(), locales.ReadingComposeSend()} {
		b, ok := v.Find(action)
		if !ok || b.X+b.W > 644 {
			t.Errorf("follow-up action %q outside composer: %v", action, b)
		}
	}
	// Reusing the conversation must not grant another search.
	chatID := r.tools.item.ID
	r.evaluate = func(context.Context, string) (any, error) {
		t.Error("ordinary chat read from the book")
		return nil, nil
	}
	r.tools.question = "什么是比喻？"
	v.Frame()
	clickBatch(t, v, locales.ReadingComposeSend())
	if calls.Load() != 2 || r.tools.item.ID != chatID || len(r.tools.thread.Turns) != 2 || r.tools.thread.Turns[1].Material.Scope != readingai.Chat {
		t.Fatal("follow-up did not stay in the same conversation", v.Texts())
	}
}
