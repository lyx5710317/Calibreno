package app

import (
	"context"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

const quoteExample = "渡船在第二声钟响后离岸"
const quoteReply = "记录中说：“渡船在第二声钟响后离岸”。这说明船夫在等约定的信号。"
const quoteHit = `[{"index":0,"text":"渡船在第二声钟响后离岸","locator":"epubcfi(/6/2!/4/1:0)","range":"epubcfi(/6/2!/4,/1:0,/1:11)"}]`

func quoteEvaluator(t *testing.T, r *bookReader) *int {
	t.Helper()
	calls := 0
	r.evaluate = func(_ context.Context, script string) (any, error) {
		if !strings.HasPrefix(script, "globalThis.calibrenoReader?.matchQuotes(") || !strings.HasSuffix(script, `,["渡船在第二声钟响后离岸"])`) {
			t.Fatalf("unexpected lookup or unrelated conversation sent to page: %s", script)
		}
		calls++
		return quoteHit, nil
	}
	return &calls
}

func checkQuoteCommand(t *testing.T, r *bookReader) {
	t.Helper()
	select {
	case cmd := <-r.commands:
		if !strings.Contains(cmd, "visitQuote(") || !strings.Contains(cmd, "epubcfi(/6/2!/4,/1:0,/1:11)") || !strings.Contains(cmd, quoteExample) {
			t.Fatal(cmd)
		}
	default:
		t.Fatal("no quotation command")
	}
}

func TestDocumentQuoteNoteOffline(t *testing.T) {
	r := serviceReader(t, newTestApp(t))
	store := r.a.readers.store
	n := readingstate.NoteData{NoteVersion: 1, Scope: "document", Question: "渡船为什么等待？", Answer: quoteReply, Body: quoteReply}
	item, err := store.SaveNote(t.Context(), r.positionKey(), readingstate.Item{Title: "渡船"}, n)
	if err != nil {
		t.Fatal(err)
	}
	r.selectTab(sectionNotes)
	r.openNote(item)
	calls := quoteEvaluator(t, r)
	v := ui.NewTester(r.view, 1150, 900)
	v.SetLocale("zh-Hans")
	v.Frame()
	v.Frame()
	if *calls != 1 || len(r.commands) != 0 {
		t.Fatal("opening a note should only check its quotation once")
	}
	r.reportCitationError()
	if !r.tools.bad || r.tools.message != locales.ReadingNoCitation() {
		t.Fatal("missing offline failure notice")
	}
	clickBatch(t, v, "【1】")
	checkQuoteCommand(t, r)
	if r.tools.bad || r.tools.message != "" || *calls != 1 {
		t.Fatal("retry retained error or repeated scan")
	}
	r.editNote(*r.notes.opened)
	r.notes.draft.data.Body = "我的理解：“这不是原书中的句子”。"
	r.saveNote()
	v.Frame()
	if _, ok := v.Find("【1】"); ok || *calls != 1 {
		t.Fatal("edited note became an attributed source")
	}
	clickBatch(t, v, locales.ReadingOriginalAnswer())
	v.Frame()
	clickBatch(t, v, "【1】")
	checkQuoteCommand(t, r)
	raw, err := store.LoadItem(t.Context(), r.positionKey(), readingstate.Note, r.notes.opened.item)
	if err != nil || strings.Contains(string(raw), "epubcfi") || strings.Contains(string(raw), "#book-") {
		t.Fatal("local link entered saved data", err)
	}
}

func TestBookQuoteMarkupDoesNotTrustAnswerNumbering(t *testing.T) {
	text := "原回答 [1] [伪链接](#source-1) “并不存在的引用” 然后 “" + quoteExample + "” 和 “明确核对的第二句”。"
	a := quoteAnswer{text: text, candidates: readingtext.AnswerQuotes(text)}
	if len(a.candidates) != 3 {
		t.Fatal(a.candidates)
	}
	ids := map[string]int{}
	for i, q := range a.candidates {
		ids[q.Key()] = i
	}
	a.linkQuotes(ids, map[int]readingtext.Fragment{2: {Text: "明确核对的第二句"}, 1: {Text: quoteExample}})
	if len(a.links) != 2 || a.links[0].Text != quoteExample || a.prefix == "#source-" ||
		!strings.HasPrefix(a.markup, "原回答 [1] [伪链接](#source-1) “并不存在的引用” 然后 “"+quoteExample+"”[【1】]("+a.prefix+"1)") ||
		!strings.Contains(a.markup, "[【2】]("+a.prefix+"2)") || strings.Contains(text, a.prefix) {
		t.Fatal(a.markup)
	}
}

func TestQuoteLookupDetachedAndBatched(t *testing.T) {
	r := serviceReader(t, newTestApp(t))
	calls := quoteEvaluator(t, r)
	shown := true
	var late func()
	originalPost := r.a.post
	r.a.post = func(fn func()) { late = fn }

	v := ui.NewTester(func(c *ui.Context) {
		if shown {
			ui.Column(c.Key(1)).Children(func() { r.renderBookAnswer(c, quoteReply) })
			ui.Column(c.Key(2)).Children(func() { r.renderBookAnswer(c, "另一处“"+quoteExample+"”。") })
		}
		r.finishQuoteFrame()
	}, 650, 450)
	v.Frame()
	v.Frame()
	if *calls != 1 || late == nil || r.quotes.scan == nil || r.tools.cancel != nil {
		t.Fatalf("scan should be independently batched: calls=%d post=%t scan=%t lock=%t", *calls, late != nil, r.quotes.scan != nil, r.tools.cancel != nil)
	}
	shown = false
	v.Frame()
	r.a.post = originalPost
	shown = true
	// The new check is inconclusive. A delayed success for the old view
	// must not restore a link on the new one.
	r.evaluate = func(context.Context, string) (any, error) { return "[]", nil }
	v.Frame()
	late()
	if *calls != 1 || len(r.quotes.answers[quoteReply].links) != 0 {
		t.Fatal("late result crossed views")
	}
	r.stopWatching()
	if r.quotes.answers != nil || r.quotes.scan != nil {
		t.Fatal("quote cache retained after close")
	}
}

func TestQuoteLookupFailedScanStopsUntilReopen(t *testing.T) {
	r := serviceReader(t, newTestApp(t))
	calls := 0
	r.evaluate = func(context.Context, string) (any, error) { calls++; return nil, context.DeadlineExceeded }
	v := ui.NewTester(func(c *ui.Context) {
		r.renderBookAnswer(c, quoteReply)
		r.finishQuoteFrame()
	}, 650, 450)
	for range 5 {
		v.Frame()
	}
	if calls != 1 || len(r.commands) != 0 || r.quotes.scan != nil {
		t.Fatal("failure retried on redraw")
	}
	if _, ok := v.Find("【1】"); ok {
		t.Fatal("unverified link")
	}
}

func TestDocumentNoteDoesNotSearchPlainChat(t *testing.T) {
	r := serviceReader(t, newTestApp(t))
	n := readingstate.NoteData{NoteVersion: 1, Scope: "chat", Question: "问题", Answer: quoteReply, Body: quoteReply}
	v := ui.NewTester(func(c *ui.Context) {
		r.renderNoteAnswer(c, n)
		r.finishQuoteFrame()
	}, 600, 300)
	calls := quoteEvaluator(t, r)
	v.Frame()
	if *calls != 0 || r.quotes.answers != nil {
		t.Fatal("ordinary chat read a book")
	}
}
