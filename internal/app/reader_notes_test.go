package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

const markedSource = `{"chapter":"渡口","href":"second","text":"船夫望向对岸的灯火。","locator":"epubcfi(/6/4)","range":"epubcfi(/6/4!/4,/2:1,/2:10)","part":0,"parts":1}`

func TestReadingNoteOfflineRoundTrip(t *testing.T) {
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("offline notes used network") })
	r.closeTools()
	r.a.settings.Assistant.Enabled = false
	r.markUpdates = make(chan string, 1)
	r.evaluate = func(ctx context.Context, script string) (any, error) {
		if !strings.Contains(script, "takeSelection(") {
			t.Fatal("automatic book read")
		}
		return markedSource, nil
	}
	click := func(s string) { t.Helper(); clickBatch(t, v, s) }
	r.annotateSelection(1)
	v.Frame()
	if !r.notes.editing() || r.tools.panel != sectionNotes {
		t.Fatal("annotation editor", v.Texts())
	}
	r.notes.draft.data.Thoughts = "那盏灯是否是归家的记号？"
	click(locales.ReadingUnderline())
	shot(t, v, "note-editor")
	click(locales.ReadingCommitNote())
	if r.notes.opened == nil || len(r.notes.items) != 1 || len(r.notes.items[0].Marks) != 1 {
		t.Fatal("not saved", v.Texts())
	}
	mark := r.notes.items[0].Marks[0]
	if update := <-r.markUpdates; update != `globalThis.calibrenoReader?.setNoteRanges(["`+mark+`"])` {
		t.Fatal("unexpected annotation payload", update)
	}
	v.SetDark(true)
	v.Frame()
	shot(t, v, "note-dark")
	click(locales.ReadingEditNote())
	r.notes.draft.data.Body = "cancelled"
	closeEvent, quitEvent := new(mygo.CloseEvent), new(mygo.QuitEvent)
	r.beforeClose(closeEvent)
	r.a.flushReadersBeforeQuit(quitEvent)
	if !closeEvent.DefaultPrevented() || !quitEvent.DefaultPrevented() || r.closing {
		t.Fatal("unsaved note did not block closing or quitting")
	}
	r.hideTools()
	if !r.notes.editing() {
		t.Fatal("switched away from dirty note")
	}
	click(locales.ReadingCancelEdit())
	if r.notes.opened.data.Body == "cancelled" {
		t.Fatal("cancel mutated note")
	}
	click(locales.ReadingEditNote())
	r.notes.draft.data.Body = "手写笔记"
	click(locales.ReadingCommitNote())
	click(locales.ReadingBack())
	click(locales.ReadingBack())
	r.noteEvent(mark, false)
	v.Frame()
	if r.notes.opened == nil || r.notes.opened.data.Body != "手写笔记" || r.notes.opened.data.Sources[0].Text != "船夫望向对岸的灯火。" {
		t.Fatal("mark did not reopen latest copy")
	}
	click(locales.ReadingLocate() + " [1]")
	select {
	case command := <-r.commands:
		if !strings.Contains(command, "visitNote(") {
			t.Fatal(command)
		}
	default:
		t.Fatal("missing link")
	}
	r.noteEvent("", true)
	v.Frame()
	if !v.HasText(locales.ReadingInvalidLocation()) {
		t.Fatal("missing invalid location error")
	}
	click(locales.ReadingBack())
	click(locales.ReadingBack())
	r.annotateSelection(2)
	v.Frame()
	if r.notes.opened == nil || r.notes.editing() || len(r.notes.items) != 1 {
		t.Fatal("duplicate note")
	}
	click(locales.ReadingEditNote())
	r.notes.draft.data.Body = "keep this draft"
	stale := r.notes.opened
	if _, err := r.a.readers.store.SaveNote(t.Context(), r.positionKey(), stale.item, stale.data); err != nil {
		t.Fatal(err)
	}
	click(locales.ReadingCommitNote())
	if !v.HasText(locales.ReadingNoteConflict()) || r.notes.draft.data.Body != "keep this draft" {
		t.Fatal("conflict lost draft", v.Texts())
	}
	click(locales.ReadingCancelEdit())
	click(locales.ReadingBack())
	click(locales.ReadingRemoveItem())
	click(locales.ReadingConfirmRemove())
	if len(r.notes.items) > 0 {
		t.Fatal("deletion failed")
	}
	if update := <-r.markUpdates; update != "globalThis.calibrenoReader?.setNoteRanges([])" {
		t.Fatal("stale queued underline", update)
	}
	r.noteEvent(mark, false)
	if r.notes.opened != nil {
		t.Fatal("removed mark still opened")
	}
}

func TestAssistantSummaryFromTOCAndRegenerate(t *testing.T) {
	var calls atomic.Int32
	r, v := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		if strings.Contains(string(body), "epubcfi") || strings.Contains(string(body), "私人") || strings.Contains(string(body), "second") {
			t.Error("leaked metadata or edits")
		}
		calls.Add(1)
		fmt.Fprint(w, `{"choices":[{"message":{"content":"灯火指引航船。[1]"}}]}`)
	})
	r.state.TOC = []readerChapter{{Href: "second", Label: "渡口"}, {Href: "third", Label: "山谷"}}
	r.state.ActiveHref = "second"
	r.evaluate = func(ctx context.Context, script string) (any, error) {
		if !strings.Contains(script, "passage(true,-1)") {
			t.Fatal(script)
		}
		return "[" + markedSource + "]", nil
	}
	click := func(s string) { t.Helper(); clickBatch(t, v, s) }
	click(locales.ReadingChapter())
	click(locales.ReadingPreview())
	click(locales.ReadingSend())
	click(locales.ReadingSaveSummary() + " · 1")
	if !r.notes.editing() || !r.notes.draft.data.Summary || r.notes.draft.data.Generated <= 0 {
		t.Fatal("missing summary")
	}
	r.notes.draft.data.Body = "灯火是方向的象征。"
	r.notes.draft.data.Thoughts = "私人理解"
	v.Frame()
	shot(t, v, "summary-edit")
	click(locales.ReadingCommitNote())
	if r.notes.summaries["second"].ID == "" || r.tools.panel != sectionAI {
		t.Fatal("missing saved summary", v.Texts())
	}
	chat := r.tools.item
	click(locales.ReadingOpenSummary() + " · 1")
	if r.notes.opened == nil || r.notes.opened.data.Body != "灯火是方向的象征。" {
		t.Fatal("saved summary did not open the edited copy")
	}
	click(locales.ReadingBack())
	if r.tools.panel != sectionAI || r.tools.item != chat {
		t.Fatal("direct summary did not return to the conversation")
	}
	click(locales.ReadingNewChat())
	r.tools.question = "待发草稿"
	r.a.settings.Assistant.Enabled = false
	v.Frame()
	shot(t, v, "summary-ready")
	click(locales.ReadingCurrentSummary())
	if r.notes.opened == nil || r.notes.opened.data.Thoughts != "私人理解" || calls.Load() != 1 {
		t.Fatal("offline summary was not reused")
	}
	click(locales.ReadingBack())
	if r.tools.panel != sectionAI || r.tools.question != "待发草稿" {
		t.Fatal("opening a summary lost the draft")
	}
	r.state.ActiveHref = "third"
	v.Frame()
	if v.HasText(locales.ReadingCurrentSummary()) {
		t.Fatal("another chapter's summary is still offered")
	}
	r.state.ActiveHref = "second"
	if err := r.a.readers.store.DeleteItem(t.Context(), r.positionKey(), readingstate.Conversation, chat); err != nil {
		t.Fatal(err)
	}
	r.closeTools()
	r.a.settings.Assistant.Enabled = false
	r.showContents = true
	r.refreshNotes()
	v.Frame()
	shot(t, v, "summary-toc")
	click(locales.ReadingChapterSummary() + " · 渡口")
	click(locales.ReadingOriginalAnswer())
	if !v.HasText("私人理解") || !v.HasText("灯火是方向的象征。") || !v.HasText("灯火指引航船。[1]") || v.HasText(locales.ReadingRegenerate()) || calls.Load() != 1 {
		t.Fatal("offline review", v.Texts())
	}
	r.a.settings.Assistant.Enabled = true
	r.state.ActiveHref = "third"
	v.Frame()
	click(locales.ReadingRegenerate())
	if r.tools.message != locales.ReadingSummaryGoFirst() {
		t.Fatal("wrong chapter")
	}
	r.state.ActiveHref = "second"
	click(locales.ReadingRegenerate())
	if r.tools.panel != sectionAI || r.tools.preview != nil || calls.Load() != 1 || r.tools.mode != readingai.Summarize {
		t.Fatal("automatic generation")
	}
	// Even if a conversation about this exact text is still open, a
	// regeneration must send just the freshly reviewed material.
	r.tools.thread.Turns = []assistantTurn{{Material: r.tools.material, Access: r.tools.access,
		Sources:  []readingtext.Fragment{r.tools.source.Fragment},
		Exchange: readingai.Exchange{Mode: readingai.Ask, Answer: "私人内容"}}}
	click(locales.ReadingPreview())
	if len(r.tools.preview.request.Preview().History) != 0 {
		t.Fatal("regeneration inherited history")
	}
	r.tools.thread.Turns = nil
	click(locales.ReadingEdit())
	if calls.Load() != 1 || len(r.notes.items) != 1 {
		t.Fatal("cancel lost summary")
	}
	click(locales.ReadingPreview())
	click(locales.ReadingSend())
	if calls.Load() != 2 {
		t.Fatal("regeneration not confirmed")
	}
	click(locales.ReadingOpenSummary() + " · 1")
	if r.notes.opened == nil || r.notes.opened.data.Thoughts != "私人理解" || len(r.notes.items) != 1 {
		t.Fatal("overwrote user edits")
	}
}

func TestReadingNoteLegacyAndMultipleMarks(t *testing.T) {
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected network") })
	raw := []byte(`{"Sources":[{"Chapter":"A","Locator":"epubcfi(/6/2)","Text":"旧原文"}],"Turns":[{"mode":"ask","question":"Q","answer":"旧回答"}]}`)
	old, err := r.a.readers.store.SaveItem(t.Context(), r.positionKey(), readingstate.Note, readingstate.Item{Title: "旧笔记"}, raw)
	if err != nil {
		t.Fatal(err)
	}
	r.showNotes()
	r.openNote(old)
	if r.notes.opened == nil || r.notes.opened.data.Body != "旧回答" {
		t.Fatal("failed legacy load")
	}
	r.editNote(*r.notes.opened)
	r.notes.draft.data.Thoughts = "补写"
	r.saveNote()
	if r.notes.opened.data.Answer != "旧回答" || r.notes.opened.data.Thoughts != "补写" {
		t.Fatal("legacy edit")
	}
	r.leaveNotes()
	r.tools.bound = r.positionKey()
	h := assistantTurn{Exchange: readingai.Exchange{Mode: readingai.Summarize, Answer: "摘要"}, Material: assistantMaterial{Scope: readingai.Digest}, Sources: []readingtext.Fragment{
		{Locator: "epubcfi(/6/2)", Range: "epubcfi(/6/2!/4,/2:0,/2:3)", Text: "摘要一", Quote: "第一段"},
		{Locator: "epubcfi(/6/4)", Range: "epubcfi(/6/4!/4,/2:0,/2:3)", Text: "摘要二", Quote: "第二段"},
	}}
	r.noteFromAnswer(h)
	v.SetSize(660, 460)
	v.Frame()
	clickBatch(t, v, locales.ReadingNextPart())
	clickBatch(t, v, locales.ReadingUnderline())
	shot(t, v, "note-narrow")
	clickBatch(t, v, locales.ReadingCommitNote())
	if len(r.notes.items) != 2 || len(r.notes.items[0].Marks) != 1 || r.notes.items[0].Marks[0] != h.Sources[1].Range || len(r.notes.summaries) != 0 {
		t.Fatal("unreviewed source marked", r.notes.items)
	}
}

func TestNoteSummaryCoverage(t *testing.T) {
	r, _ := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected network") })
	src := readingtext.Fragment{Text: "渡口", Locator: "epubcfi(/6/2)"}
	tools := &r.tools
	tools.bound = r.positionKey()
	tools.setSources(assistantTurn{Material: assistantMaterial{Scope: readingai.Chapter, Href: "second"}, Sources: []readingtext.Fragment{src}})
	tools.mode = readingai.Summarize
	tools.source.Text = "改写"
	r.reviewQuestion()
	if tools.preview == nil || !tools.preview.edited {
		t.Fatal("lost original when restoring the question")
	}
	edited := tools.source.Reviewed()
	if edited.Quote != src.Text {
		t.Fatal("lost the original quotation")
	}
	tools.addReply(tools.preview.request.Preview(), readingai.Answer{Text: "概述", Context: []readingtext.Fragment{edited}})
	n := localAnswer(tools.thread.Turns[0])
	if !n.Edited || n.Summary || !n.Valid() {
		t.Fatal("edited material counted as a chapter")
	}
	tools.source.Text = "再改写"
	if tools.source.Reviewed().Quote != src.Text {
		t.Fatal("second edit replaced the quotation")
	}
	tools.source.Text = src.Text
	if tools.source.Reviewed().Quote != "" {
		t.Fatal("restored original still counted as edited")
	}
	for _, scope := range []readingai.Scope{readingai.Chapter, readingai.Section} {
		tools.preview = &questionPreview{material: assistantMaterial{Scope: scope, Href: "second"}}
		tools.addReply(readingai.Preview{Mode: readingai.Summarize, Requests: 3}, readingai.Answer{Text: "合并", Context: []readingtext.Fragment{src, {Text: "对岸", Locator: "epubcfi(/6/4)"}}})
		turn := tools.thread.Turns[len(tools.thread.Turns)-1]
		n := localAnswer(turn)
		if turn.Material.Scope != readingai.Digest || n.Scope != string(scope) || n.Summary != (scope == readingai.Chapter) || !n.Valid() {
			t.Fatal("incorrect coverage for chapter batch", n)
		}
	}
}

func TestNoteUpgradeAndRestore(t *testing.T) {
	ctx := t.Context()
	key := readingstate.Key{Library: "test", BookID: 1, Format: "EPUB", Fingerprint: "fixture"}
	raw := []byte(`{"Version":2,"Turns":[{"mode":"explain","answer":"原回答","Sources":[{"Text":"原句","Locator":"epubcfi(/6/2)"}]}]}`)
	root := t.TempDir()
	store := readingstate.NewStore(root)
	item, err := store.SaveItem(ctx, key, readingstate.Note, readingstate.Item{Title: "旧笔记"}, raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "reading-positions.db")
	backup, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	store = readingstate.NewStore(root)
	defer store.Close()
	old, err := store.LoadItem(ctx, key, readingstate.Note, item)
	if err != nil {
		t.Fatal(err)
	}
	n, err := decodeLocalNote(old, item.Updated)
	if err != nil || n.Answer != "原回答" || n.Sources[0].Range != "" {
		t.Fatal("v2 note", err)
	}
	n.Body = "编辑后的笔记"
	saved, err := store.SaveNote(ctx, key, item, n)
	if err != nil {
		t.Fatal(err)
	}
	newContent, err := store.LoadItem(ctx, key, readingstate.Note, saved)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := decodeThread(newContent); ok {
		t.Fatal("new note interpreted as an old conversation")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	// Restore to a separate directory, leaving the newer database intact.
	recovered := t.TempDir()
	if err := os.WriteFile(filepath.Join(recovered, "reading-positions.db"), backup, 0600); err != nil {
		t.Fatal(err)
	}
	restored := readingstate.NewStore(recovered)
	defer restored.Close()
	data, err := restored.LoadItem(ctx, key, readingstate.Note, item)
	if err != nil || string(data) != string(raw) {
		t.Fatal("backup mismatch", err)
	}
	if _, ok := decodeThread(data); !ok {
		t.Fatal("restored file unreadable by legacy decoder")
	}
}

func TestLongSelectionFrozenForQuestionsAndNotes(t *testing.T) {
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unconfirmed network request") })
	const snapshot = `[{"text":"上段","locator":"epubcfi(/6/2)","part":0,"parts":2},{"text":"下段","locator":"epubcfi(/6/4)","part":1,"parts":2}]`
	var reads int
	r.evaluate = func(_ context.Context, command string) (any, error) {
		reads++
		if !strings.Contains(command, "takeSelection(") {
			t.Fatal("paged by reading a later selection", command)
		}
		return snapshot, nil
	}
	r.askSelection(1)
	v.Frame()
	if r.tools.allParts || len(r.tools.parts) != 2 || v.HasText(locales.ReadingSummaryAll()) {
		t.Fatal("selection treated as full chapter")
	}
	r.tools.source.Text = "编辑上段"
	clickBatch(t, v, locales.ReadingNextPart())
	if reads != 1 || r.tools.source.Text != "下段" {
		t.Fatal("lost frozen selection")
	}
	r.reviewQuestion()
	if r.tools.preview == nil {
		t.Fatal(r.tools.message)
	}
	request := r.tools.preview.request.Preview()
	if request.Requests != 1 || len(request.Sources) != 1 || request.Sources[0].Text != "下段" {
		t.Fatal("unreviewed material in request", request)
	}
	r.tools.preview = nil
	v.Frame()
	clickBatch(t, v, locales.ReadingPrevPart())
	if r.tools.source.Text != "编辑上段" {
		t.Fatal("lost user edit")
	}
	r.annotateSelection(2)
	if reads != 2 || r.notes.draft == nil || len(r.notes.draft.data.Sources) != 2 {
		t.Fatal("truncated local note")
	}
}
