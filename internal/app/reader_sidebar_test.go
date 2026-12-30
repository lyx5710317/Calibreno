//go:build !lite

package app

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingstate"
)

func TestReadingSidebarTabsAndBookmarks(t *testing.T) {
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected provider request") })
	r.state.Locator = "epubcfi(/6/2)"
	r.state.TOC = []readerChapter{{Href: "ch1", Label: "第三段"}}
	r.state.ActiveHref = "ch1"
	r.book.Title = "岳阳楼记"
	r.a.settings.Assistant.Model = "deepseek-flash"
	r.evaluate = func(ctx context.Context, s string) (any, error) {
		if strings.Contains(s, "bookmarkExcerpt") {
			return "若夫淫雨霏霏，连月不开，阴风怒号，浊浪排空。", nil
		}
		return nil, nil
	}
	v.SetSize(1320, 850)
	v.Frame()
	click := func(s string) { t.Helper(); clickBatch(t, v, s) }
	shot(t, v, "sidebar-light")
	sidebarShot(t, v, "sidebar-light")
	v.SetDark(true)
	v.Frame()
	shot(t, v, "sidebar-dark")
	sidebarShot(t, v, "sidebar-dark")
	v.SetDark(false)
	v.Frame()
	r.tools.question = "读到这里应该注意什么？"
	click(locales.ReadingNotes())
	if r.parked == nil || r.parked.question == "" {
		t.Fatal("lost assistant draft")
	}
	shot(t, v, "sidebar-notes-empty")
	click(locales.ReadingBookmarks())
	shot(t, v, "sidebar-bookmarks-empty")
	click(locales.ReadingAddBookmark())
	if len(r.bookmarks.items) != 1 || r.bookmarks.items[0].Excerpt == "" {
		t.Fatal(r.bookmarks.items)
	}
	shot(t, v, "sidebar-bookmarks")
	sidebarShot(t, v, "sidebar-bookmarks")
	click(locales.ReadingBookmarked())
	if len(r.bookmarks.items) != 0 {
		t.Fatal("bookmark not removed")
	}
	click(locales.CommonUndo())
	if len(r.bookmarks.items) != 1 {
		t.Fatal("bookmark not restored")
	}
	click(locales.ReadingSidebar())
	click(locales.ReadingSidebar())
	if r.tools.panel != sectionBookmarks {
		t.Fatal("last tab not restored")
	}
	r.state.Progress = new(0.56)
	r.state.Locator = "epubcfi(/6/4)"
	v.Frame()
	click("第三段 · 32%")
	select {
	case cmd := <-r.commands:
		if !strings.Contains(cmd, "visitBookmark(") {
			t.Fatal(cmd)
		}
	default:
		t.Fatal("no navigation command")
	}
	click(locales.ReadingPlainNav())
	if r.tools.question == "" {
		t.Fatal("draft lost")
	}
	click(locales.ReadingNewChat())
	if !r.tools.confirmNew {
		t.Fatal("discarded unsent draft")
	}
	click(locales.ReadingKeepDraft())
	if len(r.drafts) != 1 || r.tools.question != "" {
		t.Fatal("draft not kept")
	}
	click(locales.ReadingHistory())
	click(locales.ReadingDraft() + " · 读到这里应该注意什么？")
	if r.tools.question == "" || len(r.drafts) != 0 {
		t.Fatal("cannot restore draft")
	}
	for _, scale := range []float32{1.25, 1.5} {
		v.SetSize(660, 460)
		v.SetScale(scale)
		v.Frame()
		next, ok := v.Find(locales.ReaderNextPage())
		if !ok || next.X+next.W > 660-readerSidebarWidth {
			t.Fatalf("page controls hidden at %v: %v", scale, next)
		}
		if !v.HasText(locales.ReadingBookmarks()) {
			t.Fatal("missing tabs")
		}
	}
	shot(t, v, "sidebar-narrow")
	click(locales.ReadingNotes())
	click(locales.ReadingPlainNav())
	if r.tools.question == "" {
		t.Fatal("narrow overlay lost draft")
	}
}

func TestReadingSidebarSlowReply(t *testing.T) {
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") })
	v.SetSize(660, 460)
	r.readPassage(false, 0)
	r.tools.question = "这句话是什么意思？"
	r.prepareQuestion()
	// Hold the request before its first token and advance only the UI clock.
	run := r.a.run
	r.a.run = func(func()) {}
	r.sendQuestion()
	r.a.run = run
	if r.tools.pending == nil || r.tools.pending.started.IsZero() {
		t.Fatal("missing request start time")
	}
	status := locales.ReadingGenerating()
	r.tools.pending.started = v.Now().Add(-2900 * time.Millisecond)
	v.Frame()
	if !v.HasText(status) || !v.HasText("· 0:02") {
		t.Fatal("unexpected short wait status", v.Texts())
	}
	v.Advance(150 * time.Millisecond)
	if _, ok := v.Find(locales.ReadingStop()); !v.HasText("· 0:03") || !ok {
		t.Fatal("slow reply did not refresh automatically", v.Texts())
	}
	r.selectTab(sectionBookmarks)
	v.Frame()
	v.Advance(time.Minute)
	r.selectTab(sectionAI)
	v.Frame()
	if !v.HasText("· 1:03") {
		t.Fatal("lost time spent in another tab", v.Texts())
	}
	sidebarShot(t, v, "slow-reply")
	r.tools.streaming = "正在阅读"
	v.Frame()
	if v.HasText(status) || v.HasText("· 1:03") || !v.HasText(r.tools.streaming) {
		t.Fatal("waiting timer persisted during streaming", v.Texts())
	}
	clickBatch(t, v, locales.ReadingStop())
	if r.tools.pending != nil || r.tools.question == "" || !v.HasText(locales.ReadingStopped()) {
		t.Fatal("stopping lost the draft or retained the request", v.Texts())
	}
}

func TestReadingSidebarPendingReply(t *testing.T) {
	r := serviceReader(t, newTestApp(t))
	r.toggleTools(sectionAI)
	r.tools.question = "draft"
	job := r.startTool()
	r.toggleTools(sectionNotes)
	noteJob := r.startTool()
	job.post(false, func(t *readerTools) { t.streaming = "delta" })
	if job.ctx.Err() != nil || r.parked.streaming != "delta" || r.tools.streaming != "" {
		t.Fatal("stream routed to wrong tab")
	}
	job.post(true, func(t *readerTools) { t.message = "done" })
	if noteJob.ctx.Err() != nil || r.parked.message != "done" {
		t.Fatal("AI completion interrupted notes")
	}
	r.toggleTools(sectionAI)
	if r.tools.question != "draft" || r.tools.streaming != "delta" {
		t.Fatal("reply lost")
	}
	job = r.startTool()
	r.toggleTools(sectionBookmarks)
	r.onClosed()
	if job.ctx.Err() == nil {
		t.Fatal("reader close did not cancel parked request")
	}
	job.post(true, func(*readerTools) { t.Fatal("late reply") })
}

func TestReadingSidebarNoteFilters(t *testing.T) {
	r := serviceReader(t, newTestApp(t))
	r.toggleTools(sectionNotes)
	r.notes.items = []readingstate.NoteIndex{
		{Item: readingstate.Item{ID: "1", Title: "初读时的疑问", Updated: time.Now().UnixNano()}, SearchText: "初读时的疑问 灯火"},
		{Item: readingstate.Item{ID: "2", Title: "本章概括", Updated: time.Now().UnixNano()}, SearchText: "本章概括 船夫", Marks: []string{"epubcfi(/6/2)"}, FromAI: true, Excerpt: "船夫望向对岸的灯火。"},
	}
	v := ui.NewTester(r.view, 1050, 750)
	v.SetLocale("zh-Hans")
	v.Frame()
	shot(t, v, "sidebar-notes")
	sidebarShot(t, v, "sidebar-notes")
	clickBatch(t, v, locales.ReadingFilterNotes())
	clickBatch(t, v, locales.ReadingLineMark())
	if v.HasText("初读时的疑问") || !v.HasText("本章概括") {
		t.Fatal(v.Texts())
	}
	clickBatch(t, v, locales.ReadingFilterNotes())
	clickBatch(t, v, locales.ReadingAiNotes())
	r.notes.query = "灯火"
	v.Frame()
	if !v.HasText(locales.ReadingNoResults()) {
		t.Fatal(v.Texts())
	}
	clickBatch(t, v, locales.MainClearFilters())
	if !v.HasText("初读时的疑问") {
		t.Fatal("clear filters failed")
	}
}

func TestReadingSidebarRenameAndSearch(t *testing.T) {
	var calls atomic.Int32
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		io.WriteString(w, `{"choices":[{"message":{"content":"读作 háng [1]"}}]}`)
	})
	click := func(s string) { t.Helper(); clickBatch(t, v, s) }
	chooseReaderScope(t, v, locales.ReadingSelection())
	clickReaderPrompt(t, v, locales.ReadingExplain())
	r.tools.question = "如何理解行长？"
	v.Frame()
	v.Key(ui.Cmd, ui.KeyEnter)
	v.Frame()
	if r.tools.pending != nil || calls.Load() != 0 {
		t.Fatal("retired shortcut triggered a request")
	}
	click(locales.ReadingComposeSend())
	first := r.tools.item.ID
	click(locales.ReadingHistory())
	click(locales.ReadingMore() + " · " + r.tools.item.Title)
	click(locales.ReadingRename())
	r.history.title = "多音字"
	v.Frame()
	click(locales.CommonSave())
	if first == "" || r.tools.item.ID != first || r.tools.item.Title != "多音字" {
		t.Fatal("rename lost current conversation")
	}
	for _, term := range []string{"第一章", "行长", "看书", "多音字"} {
		r.history.query = term
		v.Frame()
		if !v.HasText("多音字") {
			t.Fatal("history search", term, v.Texts())
		}
	}
	r.history.query = "找不到"
	v.Frame()
	click(locales.MainClearFilters())
	click("多音字")
	r.tools.question = "换个说法"
	v.Frame()
	click(locales.ReadingComposeSend())
	if calls.Load() != 2 || r.tools.item.Title != "多音字" || r.tools.item.ID != first {
		t.Fatal("followup lost title", r.tools.item)
	}
	r.tools.question = "未完成的问题"
	v.Frame()
	click(locales.ReadingHistory())
	click(locales.ReadingMore() + " · " + r.tools.item.Title)
	click(locales.ReadingRemoveItem())
	click(locales.ReadingConfirmRemove())
	if len(r.drafts) != 1 || r.drafts[0].question == "" || r.drafts[0].item.ID != "" || len(r.drafts[0].thread.Turns) != 0 {
		t.Fatal("deleting a conversation must preserve only the unsent draft")
	}
}

func TestReadingSidebarSavesWhileAway(t *testing.T) {
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		io.WriteString(w, `{"choices":[{"message":{"content":"这是本地测试 [1]"}}]}`)
	})
	chooseReaderScope(t, v, locales.ReadingSelection())
	clickReaderPrompt(t, v, locales.ReadingExplain())
	r.resolveSubmission(r.prepareQuestion)
	var queue []func()
	r.a.post = func(fn func()) { queue = append(queue, fn) }
	r.sendQuestion()
	r.selectTab(sectionNotes)
	if len(queue) == 0 {
		t.Fatal("no reply")
	}
	for len(queue) > 0 {
		fn := queue[0]
		queue = queue[1:]
		fn()
	}
	if r.parked == nil || r.parked.item.ID == "" || r.tools.item.ID != "" || !r.unreadReply {
		t.Fatal("background save lost")
	}
	r.selectTab(sectionAI)
	if r.unreadReply || len(r.tools.thread.Turns) != 1 {
		t.Fatal("missed reply")
	}
}

func TestReaderLocalTitlesAndCalendarGroups(t *testing.T) {
	_, _ = assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Fatal("unexpected title request") })
	for q, w := range map[string]string{locales.ReadingBookPromptWhole(): locales.ReadingBookTitle(), bookPrompt("chapter", "第二章"): "第二章 · " + promptLabel("chapter"), "为什么选择离开？": "为什么选择离开？", locales.ReadingQuickTranslateText(): locales.ReadingTranslate()} {
		if got := conversationTitle(q); got != w {
			t.Errorf("%q != %q", got, w)
		}
	}
	now := time.Date(2026, 1, 1, 0, 1, 0, 0, time.Local)
	for i, w := range map[int]string{0: locales.ReadingToday(), 1: locales.ReadingYesterday(), 6: locales.ReadingLastWeek(), 7: locales.ReadingLastMonth(), 29: locales.ReadingLastMonth(), 30: locales.ReadingOlder()} {
		if got := conversationDate(now, now.AddDate(0, 0, -i)); got != w {
			t.Errorf("%d: %q != %q", i, got, w)
		}
	}
}

func TestReaderHistoryTitleRows(t *testing.T) {
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Fatal("history network") })
	v.SetSize(1260, 850)
	r.tools.shelf = readingstate.Conversation
	now := time.Now()
	for i, title := range []string{"全书深度解读", "故事发生在什么地方？", "第三章 · 分析本章伏笔", "从人物选择看结局", "船夫的心理变化", "渡口与灯火", "这个结尾有什么寓意？"} {
		r.tools.entries = append(r.tools.entries, readingstate.Item{Title: title, ID: title, Updated: now.AddDate(0, 0, -[]int{0, 0, 1, 2, 5, 10, 40}[i]).UnixNano()})
	}
	r.tools.item = r.tools.entries[0]
	v.Frame()
	if v.HasText(locales.ReadingCurrentChat()) || !v.HasText(locales.ReadingLastMonth()) {
		t.Fatal(v.Texts())
	}
	sidebarShot(t, v, "history")
	clickBatch(t, v, locales.ReadingMore()+" · "+r.tools.item.Title)
	sidebarShot(t, v, "history-menu")
}

func TestReaderNotesGroupedAndJump(t *testing.T) {
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Fatal("notes network") })
	v.SetSize(1260, 850)
	r.toggleTools(sectionNotes)
	const loc = "epubcfi(/6/2)"
	r.notes.items = []readingstate.NoteIndex{
		{Item: readingstate.Item{ID: "a", Title: "风浪的力量"}, Chapter: "第三段", Excerpt: "阴风怒号，浊浪排空。", Marks: []string{loc}, Locator: loc, Preview: "一个动词就让浪有了力量。", MarkColor: "yellow", MarkStyle: "highlight"},
		{Item: readingstate.Item{ID: "b", Title: "由湖面望向天空"}, Chapter: "第三段", Excerpt: "日星隐曜，山岳潜形。", Marks: []string{loc}, Locator: loc, MarkColor: "green", MarkStyle: "underline"},
		{Item: readingstate.Item{ID: "c", Title: "作者为什么要写两种天气？"}, Chapter: "第三段", FromAI: true, Preview: "两种景色对应了不同的心境。"},
		{Item: readingstate.Item{ID: "d", Title: "动静相映"}, Chapter: "第四段", Excerpt: "浮光跃金，静影沉璧。", Locator: loc, Preview: "景色转明，语调也变得平缓。"},
	}
	v.Frame()
	sidebarShot(t, v, "notes-grouped")
	clickBatch(t, v, "第三段")
	if v.HasText("风浪的力量") || !v.HasText("动静相映") {
		t.Fatal(v.Texts())
	}
	clickBatch(t, v, "第三段")
	clickBatch(t, v, locales.ReadingJumpPassage()+" · 风浪的力量")
	select {
	case cmd := <-r.commands:
		if !strings.Contains(cmd, "visitNote") {
			t.Fatal(cmd)
		}
	default:
		t.Fatal("jump")
	}
	v.SetDark(true)
	v.Frame()
	sidebarShot(t, v, "notes-night")
	clickBatch(t, v, locales.ReadingFilterNotes())
	clickBatch(t, v, locales.ReadingHighlight())
	if !v.HasText("风浪的力量") || v.HasText("由湖面望向天空") {
		t.Fatal(v.Texts())
	}
}

func TestReaderComposerButtonAndIndicator(t *testing.T) {
	r, v := bookDialogFixture(t)
	r.chooseBookMode(false)
	v.Frame()
	sidebarShot(t, v, "send-empty")
	question := "主人公为什么在最后一刻改变了决定？"
	r.tools.question = question
	v.Frame()
	sidebarShot(t, v, "send-ready")
	send, ok := v.Find(locales.ReadingComposeSend())
	if !ok || send.W != 32 || send.H != 32 {
		t.Fatal("send target", send)
	}
	v.SetDark(true)
	v.Frame()
	sidebarShot(t, v, "send-night")
	v.SetDark(false)
	v.Frame()
	// Freeze the actual request before any credential or network access.
	run := r.a.run
	r.a.run = func(func()) {}
	clickBatch(t, v, locales.ReadingComposeSend())
	r.a.run = run
	if r.tools.pending == nil {
		t.Fatal("send failed", v.Texts())
	}
	r.tools.pending.started = v.Now().Add(-4 * time.Second)
	v.Frame()
	stop, ok := v.Find(locales.ReadingStop())
	if !ok || stop != send || !v.HasText(locales.ReadingReflecting()) || !v.HasText("· 0:04") {
		t.Fatal("stop displaced or missing timer", send, stop, v.Texts())
	}
	sidebarShot(t, v, "chat-wait")
	r.a.settings.ReadingEffort = "off"
	v.Frame()
	if v.HasText(locales.ReadingReflecting()) || !v.HasText(locales.ReadingGenerating()) {
		t.Fatal("thinking disabled", v.Texts())
	}
	r.tools.streaming = "他在最后一刻重新理解了这次选择的代价。"
	v.Frame()
	sidebarShot(t, v, "chat-stream")
	if v.HasText("· 0:04") || v.HasText(locales.ReadingGenerating()) {
		t.Fatal("stale timer")
	}
	clickBatch(t, v, locales.ReadingStop())
	if _, ok := v.Find(locales.ReadingDirectRetry()); !ok || r.tools.question != question {
		t.Fatal("retry missing", v.Texts())
	}
	sidebarShot(t, v, "chat-retry")
}

func TestReaderDividerChatAndHistory(t *testing.T) {
	r, v := bookDialogFixture(t)
	v.SetSize(1240, 800)
	v.Frame()
	dragDivider(t, v, 40)
	checkDivider(t, v, 920)
	if b, ok := v.Find(locales.ReadingBookApprove()); !ok || b.X < 920 || b.X+b.W > 1240 {
		t.Fatal("consent clipped", b)
	}
	r.chooseBookMode(false)
	const draft = "他为什么在最后一刻改变了决定？请从人物的经历和当时的处境分别解释。"
	r.tools.question = draft
	r.tools.composerHeight = 102
	v.Frame()
	sidebarShot(t, v, "resize-compact", 320)
	dragDivider(t, v, -160)
	checkDivider(t, v, 760)
	if r.tools.question != draft || r.tools.composerHeight != 102 {
		t.Fatal("composer changed")
	}
	v.Move(762, 280)
	v.Frame()
	sidebarShot(t, v, "resize-480", 480)
	clickBatch(t, v, locales.ReadingHistory())
	dragDivider(t, v, -90)
	checkDivider(t, v, 670)
	if r.tools.shelf != readingstate.Conversation {
		t.Fatal("left history")
	}
	clickBatch(t, v, locales.ReadingBack())
	if r.tools.question != draft {
		t.Fatal("history lost draft")
	}
	run := r.a.run
	r.a.run = func(func()) {}
	clickBatch(t, v, locales.ReadingComposeSend())
	r.a.run = run
	p := r.tools.pending
	if p == nil {
		t.Fatal("did not start request")
	}
	r.tools.streaming = "他本来打算按原计划离开，直到临行前才意识到，这样做的代价要由别人承担。"
	v.Frame()
	dragDivider(t, v, -70)
	checkDivider(t, v, 600)
	if r.tools.pending != p || r.tools.cancel == nil || r.tools.streaming == "" {
		t.Fatal("resize interrupted stream")
	}
	v.Move(602, 400)
	v.Frame()
	sidebarShot(t, v, "resize-640", 640)
	dragDivider(t, v, 320)
	checkDivider(t, v, 920)
	clickBatch(t, v, locales.ReadingStop())
	if r.tools.question != draft {
		t.Fatal("stopping lost draft")
	}
}
