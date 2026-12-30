//go:build !lite

package app

import (
	"context"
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

const linkedPassage = `{"chapter":"新章节","text":"小南把船交给了阿南。","href":"b","locator":"epubcfi(/6/4)","range":"epubcfi(/6/4!/4,/2:0,/2:10)","part":0,"parts":1}`

func TestLinkedFollowAndChapter(t *testing.T) {
	var calls, checks, searches atomic.Int32
	var rewind atomic.Bool
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		raw := string(body)
		if strings.Contains(raw, "epubcfi") {
			t.Error("sent local anchors")
		}
		switch calls.Add(1) {
		case 2:
			if !strings.Contains(raw, "渡口的船夫") || !strings.Contains(raw, "先前讨论") {
				t.Error("missing search context")
			}
		case 3:
			if strings.Contains(raw, "渡口的船夫") || !strings.Contains(raw, "先前讨论") {
				t.Error("shorten should send only the last exchange")
			}
		case 4:
			if strings.Contains(raw, "渡口的船夫") || !strings.Contains(raw, "先前讨论") || !strings.Contains(raw, "把船交给") {
				t.Error("incorrect chapter context")
			}
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"先前讨论，阿南是船夫 [1]"}}]}`)
	})
	r.evaluate = func(_ context.Context, js string) (any, error) {
		switch {
		case strings.Contains(js, ".searchBook("):
			searches.Add(1)
			return limitedBook, nil
		case strings.Contains(js, ".withinReadBoundary("):
			return true, nil
		case strings.Contains(js, ".rangesRead("):
			checks.Add(1)
			if !strings.Contains(js, "/2:9)") || !strings.Contains(js, "/4:10)") {
				t.Fatal("lost reviewed source ranges", js)
			}
			return !rewind.Load(), nil
		case strings.Contains(js, ".passage(true,-1)"):
			return "[" + linkedPassage + "]", nil
		}
		t.Fatal("unexpected read", js)
		return nil, nil
	}
	r.applyQuickPrompt("roles")
	r.submitComposer()
	v.Frame()
	a := &r.tools
	if calls.Load() != 1 || !a.canLink(false) || a.canFollowUp() || a.item.ID == "" {
		t.Fatal("initial search", a.message, calls.Load(), a.pending)
	}
	clickReaderPrompt(t, v, locales.ReadingLinkSearch())
	if !a.isQuickPrompt("followRead") || checks.Load() != 0 || calls.Load() != 1 {
		t.Fatal("draft performed work")
	}
	a.onQuestionEdit(a.question, a.question+" 为什么？")
	r.resolveSubmission(r.prepareQuestion)
	if a.pending == nil {
		t.Fatal("missing linked preview", a.message)
	}
	p := a.pending.request.Preview()
	if len(p.History) != 1 || len(p.Sources) != 2 || searches.Load() != 1 {
		t.Fatal("wrong context", p)
	}
	if calls.Load() != 1 {
		t.Fatal("resolving history sent an extra request")
	}
	rewind.Store(true)
	r.sendQuestion()
	if a.pending != nil || calls.Load() != 1 || a.message != locales.ReadingLinkExpired() || !strings.Contains(a.question, "为什么") {
		t.Fatal("rewind failed", a.message)
	}
	rewind.Store(false)
	r.submitComposer()
	if calls.Load() != 2 || !a.canFollowUp() || searches.Load() != 1 || a.thread.Version != linkedThreadVersion {
		t.Fatal("linked send", a.message, a.link)
	}
	a.question = "这两个人是同一个人吗？"
	r.resolveSubmission(r.prepareQuestion)
	if a.pending == nil || len(a.pending.request.Preview().History) != 2 {
		t.Fatal("lost continuity", a.message)
	}
	a.dismissRequest()
	r.applyQuickPrompt("shorter")
	r.resolveSubmission(r.prepareQuestion)
	if a.pending == nil || !a.pending.shortened || len(a.pending.request.Preview().Sources) != 0 {
		t.Fatal("shorter", a.message)
	}
	if calls.Load() != 2 {
		t.Fatal("shortening sent an extra request")
	}
	r.sendQuestion()
	if calls.Load() != 3 || len(a.lastTurn().Sources) != 2 || searches.Load() != 1 {
		t.Fatal("lost local references", a.message)
	}
	item := a.item
	r.closeTools()
	r.toggleTools(sectionAI)
	r.browseAssistant(readingstate.Conversation)
	r.openAssistantItem(item)
	if a.canFollowUp() || !a.canLink(true) || a.link.turnID != "" {
		t.Fatal("opening history reattached sources or lost link", a.message)
	}
	r.state.ActiveHref = "b"
	v.Frame()
	clickReaderPrompt(t, v, locales.ReadingLinkChapter())
	if !a.isQuickPrompt("linkChapter") || calls.Load() != 3 {
		t.Fatal("chapter draft")
	}
	r.resolveSubmission(r.prepareQuestion)
	if a.pending == nil {
		t.Fatal("no chapter preview", a.message)
	}
	p = a.pending.request.Preview()
	if len(p.Memory) != 1 || strings.Contains(p.Memory[0].Answer, "[1]") || len(p.Sources) != 1 || len(p.History) != 0 {
		t.Fatal("bridged citations", p)
	}
	v.Frame()
	sidebarShot(t, v, "follow-linked")
	r.sendQuestion()
	if calls.Load() != 4 || len(a.lastTurn().ContextRanges) != 2 || !a.canFollowUp() {
		t.Fatal("link persistence", a.message)
	}
	rewind.Store(true)
	a.question = "接着讲"
	r.submitComposer()
	if a.pending != nil || calls.Load() != 4 || a.message != locales.ReadingLinkExpired() {
		t.Fatal("reused previous context after rewind", a.message)
	}
}

func TestFollowEarlyChatPreview(t *testing.T) {
	var calls atomic.Int32
	r, _ := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		io.WriteString(w, `{"choices":[{"message":{"content":"好的"}}]}`)
	})
	r.evaluate = func(context.Context, string) (any, error) { t.Fatal("read from book in chat"); return nil, nil }
	for _, q := range []string{"暗号是蓝鹊", "第一问", "第二问", "第三问", "第四问", "第五问"} {
		r.tools.question = q
		r.submitComposer()
	}
	r.tools.question = "暗号是什么？"
	r.resolveSubmission(r.prepareQuestion)
	if r.tools.pending == nil || calls.Load() != 6 {
		t.Fatal(r.tools.message)
	}
	p := r.tools.pending.request.Preview()
	if len(p.Memory) == 0 || p.Memory[0].Question != "暗号是蓝鹊" || len(p.History) != 4 || len(p.Sources) != 0 || r.tools.canLink(true) {
		t.Fatal("unexpected memory", p)
	}
}

func TestFollowSendRechecksVisiblePanel(t *testing.T) {
	for _, change := range []string{"notes", "chapter", "draft"} {
		t.Run(change, func(t *testing.T) {
			r, _ := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("sent stale question") })
			a := &r.tools
			a.bound = r.positionKey()
			old := assistantTurn{noteID: "prev", Material: assistantMaterial{Scope: readingai.ReadSoFar}, Exchange: readingai.Exchange{Mode: readingai.Ask, Question: "谁？", Answer: "小南 [1]"}, Sources: []readingtext.Fragment{{Text: "小南", Section: 1, Locator: "epubcfi(/6/2!/4/2:0)", Range: "epubcfi(/6/2!/4,/2:0,/2:2)"}}}
			a.thread.Turns = []assistantTurn{old}
			r.evaluate = func(context.Context, string) (any, error) { return true, nil }
			r.linkQuestion(false)
			r.resolveSubmission(r.prepareQuestion)
			if a.pending == nil {
				t.Fatal("missing preview", a.message)
			}
			run := r.a.run
			var verify func()
			r.a.run = func(f func()) { verify = f }
			r.sendQuestion()
			r.a.run = run
			if verify == nil {
				t.Fatal("no final check")
			}
			switch change {
			case "notes":
				r.selectTab(sectionNotes)
			case "chapter":
				r.state.ActiveHref = "other"
			case "draft":
				a.question += "编辑"
			}
			verify()
			if r.assistantTools().pending != nil || r.assistantTools().cancel != nil {
				t.Fatal("stale preview")
			}
		})
	}
}

func TestFollowFocusedExcerptAndShortenLimit(t *testing.T) {
	var calls atomic.Int32
	r, _ := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		if calls.Add(1) == 2 && (strings.Contains(string(raw), "开头标志") || !strings.Contains(string(raw), "暗红色的纸船")) {
			t.Error("incorrect excerpt in request")
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"折船 [1]"}}]}`)
	})
	a := &r.tools
	a.bound = r.positionKey()
	a.material = assistantMaterial{Scope: readingai.Chapter}
	text := "开头标志" + strings.Repeat("春雨。", 1000) + "暗红色的纸船" + strings.Repeat("灯火。", 1000)
	a.source = readingtext.Passage{Text: text, Locator: "epubcfi(/6/4)", Parts: 1}
	a.question = "这是什么？"
	a.mode = readingai.Ask
	r.submitComposer()
	a.question = "“暗红色的纸船”有什么含义？"
	r.resolveSubmission(r.prepareQuestion)
	if a.pending == nil || len(a.pending.request.Preview().Sources) == 0 || len(a.pending.request.Preview().Sources[0].Text) >= len(text) {
		t.Fatal("not focused", a.message)
	}
	r.sendQuestion()
	if calls.Load() != 2 || a.lastTurn().Sources[0].Text != text {
		t.Fatal("lost original", a.message)
	}
	a.lastTurn().Answer = strings.Repeat("长", readingai.MaxHistory)
	r.applyQuickPrompt("shorter")
	r.submitComposer()
	if calls.Load() != 2 || a.pending != nil || a.message != locales.ReadingShortenLimit() {
		t.Fatal("shorten silently resent chapter", a.message)
	}
}

func TestFollowOnlyValidOrigins(t *testing.T) {
	var a readerTools
	turn := assistantTurn{noteID: "last", Generated: 12, Material: assistantMaterial{Scope: readingai.ReadSoFar},
		Sources: []readingtext.Fragment{{Text: "船", Locator: "epubcfi(/6/2!/4/2:0)", Range: "epubcfi(/6/2!/4,/2:0,/2:1)"}}}
	a.thread.Turns = []assistantTurn{turn}
	if !a.canLink(true) || !a.canLink(false) {
		t.Fatal("valid reviewed material was rejected")
	}
	a.link = followLink{turnID: turn.noteID, generated: 11}
	if _, ok := a.requiredRanges(); ok {
		t.Fatal("accepted a different generation")
	}
	a.link = followLink{}
	for _, scope := range []readingai.Scope{readingai.Chat, readingai.WholeBook, readingai.Digest} {
		a.lastTurn().Material.Scope = scope
		a.lastTurn().Coverage = readingai.WholeBook
		if a.canLink(true) || a.canLink(false) {
			t.Fatal("linked unsupported material", scope)
		}
	}
	a.thread.Turns[0] = turn
	a.lastTurn().Edited = true
	if a.canLink(true) || a.canLink(false) {
		t.Fatal("linked an edited source")
	}
	a.lastTurn().Edited = false
	a.lastTurn().Sources[0].Range = ""
	if a.canLink(true) || a.canLink(false) {
		t.Fatal("accepted a point without an end")
	}
}
