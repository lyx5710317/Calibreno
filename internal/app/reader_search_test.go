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

	"github.com/egoist/mygo/i18n"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingtext"
)

const limitedBook = `{"through":1,"boundary":"epubcfi(/6/2!/4/2:40)","sources":[
{"text":"阿南是渡口的船夫。","section":1,"locator":"epubcfi(/6/2!/4/2:0)","range":"epubcfi(/6/2!/4,/2:0,/2:9)"},
{"text":"小南望着远处的渔火。","section":1,"locator":"epubcfi(/6/2!/4/4:0)","range":"epubcfi(/6/2!/4,/4:0,/4:10)"}]}`
const entireBook = `{"whole":true,"through":2,"sources":[
{"text":"阿南是渡口的船夫。","section":1,"locator":"epubcfi(/6/2!/4/2:0)","range":"epubcfi(/6/2!/4,/2:0,/2:9)"},
{"text":"第二章揭晓阿南原来是王子。","section":2,"locator":"epubcfi(/6/4!/4/2:0)","range":"epubcfi(/6/4!/4,/2:0,/2:13)"}]}`

func TestAssistantLookupReadScopeAndWholeBook(t *testing.T) {
	var calls atomic.Int32
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		var data struct{ Messages []struct{ Content string } }
		if json.Unmarshal(raw, &data) != nil || len(data.Messages) != 2 {
			t.Error("invalid messages")
			return
		}
		content := data.Messages[1].Content
		n := calls.Add(1)
		for _, private := range []string{"epubcfi", "section", "boundary", "私人", "history", "别名词", "渔火"} {
			if strings.Contains(content, private) {
				t.Errorf("unexpected %s in %s", private, content)
			}
		}
		if !strings.Contains(content, "渡口的船夫") || strings.Contains(content, "王子") != (n == 2) {
			t.Error("wrong evidence", content)
		}
		if n == 1 {
			if !strings.Contains(content, "characters") || !strings.Contains(data.Messages[0].Content, "人物") {
				t.Error("missing character task")
			}
			fmt.Fprint(w, `{"choices":[{"message":{"content":"阿南在渡口工作。[1]"}}]}`)
		} else {
			fmt.Fprint(w, `{"choices":[{"message":{"content":"船夫 [1] 的真实身份是王子 [2]。"}}]}`)
		}
	})
	var checks, searches int
	r.evaluate = func(_ context.Context, script string) (any, error) {
		switch {
		case strings.Contains(script, ".searchBook("):
			searches++
			if strings.HasSuffix(script, ",true)") {
				return entireBook, nil
			}
			if !strings.Contains(script, `["阿南","别名词"]`) {
				t.Fatal(script)
			}
			return limitedBook, nil
		case strings.Contains(script, ".withinReadBoundary("):
			checks++
			return true, nil
		}
		t.Fatal(script)
		return nil, nil
	}
	click := func(s string) { t.Helper(); clickBatch(t, v, s) }
	chooseReaderScope(t, v, locales.ReadingLookup())
	r.tools.lookup.query = "阿南，别名词"
	v.Frame()
	shot(t, v, "search")
	click(locales.ReadingFindHits())
	if searches != 1 || calls.Load() != 0 || r.tools.material.Scope != readingai.ReadSoFar {
		t.Fatal("search was not local")
	}
	click(locales.ReadingCharacters())
	click(locales.ReadingNextPart())
	click(locales.ReadingIncludeHit())
	click(locales.ReadingPrevPart())
	shot(t, v, "hits")
	click(locales.ReadingCheckHit())
	select {
	case got := <-r.commands:
		if !strings.Contains(got, "/6/2!/4/2:0") {
			t.Fatal("wrong jump", got)
		}
	default:
		t.Fatal("missing location")
	}
	r.resolveSubmission(r.prepareQuestion)
	if calls.Load() != 0 || r.tools.pending == nil || len(r.tools.pending.request.Preview().Sources) != 1 {
		t.Fatal("wrong selection")
	}
	r.tools.dismissRequest()
	v.Frame()
	click(locales.ReadingComposeSend())
	if calls.Load() != 1 || checks != 1 || len(r.tools.thread.Turns) != 1 || r.tools.source.Locator != "" {
		t.Fatal("wrong reply or retained sources", v.Texts())
	}
	click(locales.ReadingSaveNote() + " · 1")
	click(locales.ReadingOpenNote() + " · 1")
	click(locales.ReadingEditNote())
	if !r.notes.editing() || r.notes.draft.data.Scope != "read_so_far" || r.notes.draft.data.Summary {
		t.Fatal("incorrect scope")
	}
	r.notes.draft.data.Thoughts = "私人笔记"
	click(locales.ReadingCommitNote())
	click(locales.ReadingBack())
	chooseReaderScope(t, v, locales.ReadingLookup())
	click(locales.ReadingAllowUnread())
	r.tools.lookup.query = "阿南"
	v.Frame()
	click(locales.ReadingFindHits())
	if r.tools.material.Scope != readingai.WholeBook {
		t.Fatal("missing explicit choice")
	}
	r.tools.question = "阿南是谁？"
	v.Frame()
	click(locales.ReadingComposeSend())
	if len(r.tools.pending.request.Preview().History) > 0 || len(r.tools.pending.request.Preview().Sources) != 2 {
		t.Fatal("history leak")
	}
	click(locales.ReadingSend())
	if calls.Load() != 2 || checks != 1 || len(r.tools.thread.Turns) != 2 {
		t.Fatal("unconfirmed or repeated whole search")
	}
	last := r.tools.thread.Turns[1]
	refs := readingai.ResolveAnswer(last.Answer, last.Sources).References
	if len(refs) != 2 || refs[0].Locator == refs[1].Locator || !strings.Contains(refs[1].Locator, "/6/4!") {
		t.Fatal("wrong links", refs)
	}
	v.SetDark(true)
	v.Frame()
	shot(t, v, "answer")
	click(locales.ReadingAgain() + " · 2")
	if r.tools.lookup.open || r.tools.pendingScope != readingai.ReadSoFar || r.tools.lookup.whole || r.tools.source.Locator != "" || searches != 2 {
		t.Fatal("reused unread scope")
	}
	// Even a previously saved whole-book answer must stay out of a new search.
	chooseReaderScope(t, v, locales.ReadingLookup())
	r.tools.lookup.query = "阿南，别名词"
	v.Frame()
	click(locales.ReadingFindHits())
	r.resolveSubmission(r.prepareQuestion)
	if preview := r.tools.pending.request.Preview(); len(preview.History) != 0 || strings.Contains(fmt.Sprint(preview.Sources), "王子") {
		t.Fatal("spoiler from history")
	}
}

func TestAssistantSearchAgainKeepsDraftButNotPermission(t *testing.T) {
	var calls atomic.Int32
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"choices":[{"message":{"content":"阿南曾是王子 [2]"}}]}`)
	})
	searches := 0
	r.evaluate = func(_ context.Context, script string) (any, error) {
		if !strings.Contains(script, ".searchBook(") {
			t.Fatal(script)
		}
		searches++
		if strings.HasSuffix(script, ",true)") {
			return entireBook, nil
		}
		return limitedBook, nil
	}
	click := func(label string) { t.Helper(); clickBatch(t, v, label) }
	chooseReaderScope(t, v, locales.ReadingLookup())
	click(locales.ReadingAllowUnread())
	r.tools.lookup.query = "阿南"
	r.tools.question = "阿南是谁？"
	v.Frame()
	click(locales.ReadingFindHits())
	click(locales.ReadingComposeSend())
	if r.tools.pending == nil || !r.tools.pending.inline || calls.Load() != 0 {
		t.Fatal("missing whole-book confirmation")
	}
	click(locales.ReadingSend())
	if _, ok := v.Find(locales.ReadingComposeSend()); !ok || r.tools.lookup.open || v.HasText(locales.ReadingSearchNext()) {
		t.Fatal("the answer should stay in the conversation", v.Texts())
	}
	const draft = "阿南在哪里工作？"
	r.tools.question = draft
	v.Frame()
	shot(t, v, "search-next")
	v.SetSize(660, 460)
	v.Frame()
	chooseReaderScope(t, v, locales.ReadingLookup())
	if searches != 1 || r.tools.lookup.whole || r.tools.lookup.query != "阿南" || r.tools.source.Locator != "" {
		t.Fatal("unexpected automatic search, lost keywords or reused sources")
	}
	click(locales.ReadingAllowUnread())
	click(locales.ReadingBack())
	if r.tools.question != draft || r.tools.pending != nil {
		t.Fatal("lost draft on back")
	}
	chooseReaderScope(t, v, locales.ReadingLookup())
	if r.tools.lookup.query != "阿南" || r.tools.lookup.whole {
		t.Fatal("search draft lost or whole-book permission reused")
	}
	r.tools.lookup.query = "渡口"
	v.Frame()
	click(locales.ReadingFindHits())
	r.resolveSubmission(r.prepareQuestion)
	p := r.tools.pending.request.Preview()
	if p.Question != draft || p.Mode != readingai.Ask || r.tools.material.Scope != readingai.ReadSoFar ||
		len(p.History) != 0 || strings.Contains(fmt.Sprint(p.Sources), "王子") || searches != 2 || calls.Load() != 1 {
		t.Fatal("unreviewed request or stale context", p)
	}
}

func TestAssistantLookupBoundaryAndMissingEvidence(t *testing.T) {
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected network") })
	hits := `{"through":1,"boundary":"epubcfi(/6/2)","sources":[]}`
	r.evaluate = func(ctx context.Context, script string) (any, error) {
		if strings.Contains(script, ".searchBook(") {
			return hits, nil
		}
		if strings.Contains(script, ".withinReadBoundary(") {
			return false, nil
		}
		t.Fatal(script)
		return nil, nil
	}
	click := func(s string) { t.Helper(); clickBatch(t, v, s) }
	chooseReaderScope(t, v, locales.ReadingLookup())
	click(locales.ReadingSample())
	if !v.HasText(locales.ReadingNoHits()) || r.tools.pending != nil {
		t.Fatal("missing empty-state hint", v.Texts())
	}
	hits = limitedBook
	click(locales.ReadingSample())
	if r.tools.mode != readingai.Outline || !r.tools.material.Sample {
		t.Fatal("overview not labeled")
	}
	click(locales.ReadingReport())
	click(locales.ReadingComposeSend())
	if !r.tools.lookup.open || !v.HasText(locales.ReadingLookupMoved()) || r.tools.pending != nil {
		t.Fatal("position change", v.Texts())
	}
	v.SetSize(660, 460)
	v.Frame()
	shot(t, v, "narrow-search")
	click(locales.ReadingSample())
	v.Frame()
	shot(t, v, "narrow-hits")
	r.tools.clearMaterial()
	r.tools.thread.Turns = []assistantTurn{{
		Material: assistantMaterial{Scope: readingai.ReadSoFar},
		Exchange: readingai.Exchange{Mode: readingai.Report, Answer: "缺少出处 [8]"},
		Sources:  []readingtext.Fragment{{Text: "选文", Locator: "epubcfi(/6/2)"}},
	}}
	v.SetSize(1050, 750)
	v.Frame()
	if !v.HasText(locales.ReadingNoEvidenceCitation()) || !v.HasText("[8] "+locales.ReadingNoReference()) {
		t.Fatal("missing evidence warning", v.Texts())
	}
}

func TestAssistantLookupNarrowEnglishOffline(t *testing.T) {
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("offline search used network") })
	r.a.settings.Assistant.Enabled = false
	i18n.SetLocaleFunc(func() string { return "en" })
	v.SetLocale("en")
	v.SetSize(660, 460)
	r.evaluate = func(ctx context.Context, script string) (any, error) {
		if !strings.Contains(script, ".searchBook(") {
			t.Fatal(script)
		}
		return limitedBook, nil
	}
	v.Frame()
	chooseReaderScope(t, v, locales.ReadingLookup())
	shot(t, v, "offline-en")
	clickBatch(t, v, locales.ReadingSample())
	shot(t, v, "offline-hits-en")
	if !v.HasText(locales.ReadingConnect()) || v.HasText("发送前预览") {
		t.Fatal(v.Texts())
	}
	r.a.settings.Assistant.Enabled = true
	v.Frame()
	r.resolveSubmission(r.prepareQuestion)
	if r.tools.pending == nil {
		t.Fatal("missing request")
	}
	r.tools.dismissRequest()
	v.Frame()
	if r.tools.pending != nil {
		t.Fatal("narrow preview could not be edited")
	}
}
