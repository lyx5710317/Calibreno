//go:build !lite

package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingservice"
)

// A local dummy handle for the UI only. Stop before the credential lookup
// and transport, which have their own loopback tests in readingai.
func connectedDialogFixture(t *testing.T) (*bookReader, *ui.Tester) {
	t.Helper()
	r, v := bookDialogFixture(t)
	conf := r.a.connection(sectionAI)
	ep, err := readingservice.New(conf.Endpoint, false)
	if err != nil {
		t.Fatal(err)
	}
	const key = "local-dialog-fixture"
	c, err := readingai.New(ep, key, conf.Model)
	if err != nil {
		t.Fatal(err)
	}
	sign := hmac.New(sha256.New, []byte(key))
	sign.Write([]byte("calibreno:book:v1\x00fixture"))
	doc, err := c.OpenBookReference("fixture." + hex.EncodeToString(sign.Sum(nil)))
	if err != nil {
		t.Fatal(err)
	}
	r.history.document = doc
	r.history.linkedKey = r.positionKey()
	r.history.linkedService = conf
	a := &r.tools
	a.bound = r.positionKey()
	for i, q := range []string{"旧问题", "上轮问题"} {
		a.pending = &pendingQuestion{material: assistantMaterial{Scope: readingai.Document}}
		prior := slices.Clone(a.thread.history(nil, a.pending.material, readingai.TemplateAccess{}))
		a.addReply(readingai.Preview{Mode: readingai.Ask, Question: q, Requests: 1, History: prior}, readingai.Answer{Text: []string{"后章情节", "上轮结论"}[i]})
	}
	r.state.TOC = []readerChapter{{Href: "ch1", Label: "第一章"}, {Href: "ch2", Label: "第二章"}}
	r.state.ActiveHref = "ch1"
	v.Frame()
	return r, v
}

func TestDocumentShorterOnlyForUntouchedDraft(t *testing.T) {
	r, v := connectedDialogFixture(t)
	a := &r.tools
	clickReaderPrompt(t, v, locales.ReadingQuickShorter())
	if a.pending != nil || a.cancel != nil || a.question != locales.ReadingQuickShorterText() {
		t.Fatal("preset sent without explicit action")
	}
	r.resolveSubmission(r.prepareQuestion)
	if a.pending == nil || !a.pending.shortened || a.pending.material.Scope != readingai.Document || !slices.Equal(a.pending.request.Preview().History, []readingai.Exchange{a.lastTurn().Exchange}) {
		t.Fatal("did not narrow", a.message)
	}
	a.dismissRequest()
	a.onQuestionEdit(a.question, a.question+"结合后文分析。")
	r.resolveSubmission(r.prepareQuestion)
	if a.pending == nil || a.pending.shortened || len(a.pending.request.Preview().History) != 2 {
		t.Fatal("edited request lost its book history")
	}
	a.dismissRequest()
	a.question = ""
	a.lastTurn().Answer = strings.Repeat("字", readingai.MaxHistory+1)
	r.applyQuickPrompt("shorter")
	r.resolveSubmission(r.prepareQuestion)
	if a.pending != nil || a.message != locales.ReadingShortenLimit() {
		t.Fatal("sent a truncated reply or the file")
	}
}

func TestDocumentChapterSnapshotAndFollowup(t *testing.T) {
	r, _ := connectedDialogFixture(t)
	a := &r.tools
	const raw = `[{"text":"前半段。","locator":"epubcfi(/6/2)","href":"ch1","chapter":"第一章","part":0,"parts":2},{"text":"后半段。","locator":"epubcfi(/6/4)","href":"ch1","chapter":"第一章","part":1,"parts":2}]`
	var jobs []func()
	r.a.run = func(f func()) { jobs = append(jobs, f) }
	reads := 0
	r.evaluate = func(_ context.Context, script string) (any, error) {
		if !strings.HasSuffix(script, ".passage(true,-1)") {
			t.Fatal(script)
		}
		reads++
		return raw, nil
	}
	r.applyQuickPrompt("foreshadow")
	if reads != 0 || len(jobs) > 0 {
		t.Fatal("read during editing")
	}
	r.submitComposer()
	if len(jobs) != 1 || a.pending == nil {
		t.Fatal("no chapter lookup", a.message)
	}
	jobs[0]()
	if len(jobs) != 2 || reads != 1 || a.pending == nil {
		t.Fatal("expected one read and one send", a.message)
	}
	view := a.pending.request.Preview()
	if len(view.Sources) != 1 || view.Sources[0].Text != "前半段。\n后半段。" || len(view.History)+len(view.Memory) != 0 || view.Requests != 1 {
		t.Fatal("wrong chapter snapshot", view)
	}
	// No network call. Stand in for the completion on the UI thread.
	a.stop()
	a.addReply(view, readingai.Answer{Text: "只根据本章回答。"})
	if !a.lastTurn().validRecord() || len(a.lastTurn().Sources) != 0 {
		t.Fatal("chapter entered the local transcript")
	}
	a.question = "联系前面的讨论呢？"
	r.resolveSubmission(r.prepareQuestion)
	if a.pending == nil || len(a.pending.request.Preview().History) != 3 || len(a.pending.request.Preview().Sources) != 0 {
		t.Fatal("chapter shortcut broke continuous conversation")
	}
	a.dismissRequest()
	a.question = ""
	r.applyQuickPrompt("chapter")
	a.onQuestionEdit(a.question, a.question+"补充结局。")
	if r.currentChapterPreset() {
		t.Fatal("modified instruction forced into current chapter")
	}
	a.question = ""
	r.applyQuickPrompt("annotate")
	r.state.ActiveHref = "ch2"
	if r.currentChapterPreset() {
		t.Fatal("draft retargeted after page turn")
	}
	r.submitComposer()
	if len(jobs) != 2 || a.pending != nil || !a.bad || !strings.Contains(a.question, "第一章") {
		t.Fatal("changed chapter silently sent the whole book or lost the original draft")
	}
}

func TestDocumentChapterRejectsUncertainOrStaleSnapshot(t *testing.T) {
	const valid = `[{"text":"正文","locator":"epubcfi(/6/2)","href":"ch1","chapter":"第一章","part":0,"parts":1}]`
	for _, tc := range []struct{ name, raw string }{
		{"missing", ""}, {"section", strings.Replace(valid, `"href"`, `"sectionOnly":true,"href"`, 1)},
		{"mismatch", strings.Replace(valid, "ch1", "ch2", 1)}, {"too long", `{"tooLong":true}`},
		{"moved", valid}, {"cancelled", valid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := connectedDialogFixture(t)
			var jobs []func()
			r.a.run = func(f func()) { jobs = append(jobs, f) }
			r.evaluate = func(context.Context, string) (any, error) { return tc.raw, nil }
			r.applyQuickPrompt("chapter")
			original := r.tools.question
			r.submitComposer()
			if len(jobs) != 1 {
				t.Fatal("not scheduled")
			}
			if tc.name == "moved" {
				r.state.ActiveHref = "ch2"
			}
			if tc.name == "cancelled" {
				r.stopAssistant()
			}
			jobs[0]()
			if len(jobs) != 1 || r.tools.pending != nil || r.tools.question != original || r.tools.cancel != nil || tc.name != "cancelled" && !r.tools.bad {
				t.Fatal("failed lookup lost draft or sent full book", r.tools.message)
			}
		})
	}
}

func TestBookReportMenuOnlyStagesOneEditableRequest(t *testing.T) {
	r, v := connectedDialogFixture(t)
	clickReaderPrompt(t, v, locales.ReadingBookReport())
	a := &r.tools
	if a.pending != nil || a.cancel != nil || a.question != locales.ReadingBookPromptReport() || conversationTitle(a.question) != locales.ReadingBookReport() {
		t.Fatal("report should start as an editable draft", a.question)
	}
	r.resolveSubmission(r.prepareQuestion)
	if a.pending == nil || a.pending.document.Preset != "report" || a.pending.request.Preview().Requests != 1 || a.pending.material.Scope != readingai.Document {
		t.Fatal("expected one explicit book request", a.message)
	}
	a.dismissRequest()
	a.inBook = false
	if r.quickLabel("report") != locales.ReadingReport() {
		t.Fatal("book draft leaked into ordinary chat")
	}
}

func TestBookTimelineUsesOnlyBookThenRestoresConversation(t *testing.T) {
	r, v := connectedDialogFixture(t)
	a := &r.tools
	clickReaderPrompt(t, v, locales.ReadingBookTimeline())
	if a.question != locales.ReadingBookPromptTimeline() || a.pending != nil || a.cancel != nil || conversationTitle(a.question) != locales.ReadingBookTimeline() {
		t.Fatal("expected editable book timeline", a.message)
	}
	r.resolveSubmission(r.prepareQuestion)
	if a.pending == nil || a.pending.document.Preset != "timeline" {
		t.Fatal("missing timeline", a.message)
	}
	view := a.pending.request.Preview()
	if view.Requests != 1 || len(view.History)+len(view.Memory)+len(view.Sources) != 0 {
		t.Fatal("standalone timeline reused earlier text")
	}
	a.addReply(view, readingai.Answer{Text: "周一开工。"})
	if a.lastTurn().ContextStart || localAnswer(*a.lastTurn()).Preset != "timeline" {
		t.Fatal("timeline reset or lost context")
	}
	a.dismissRequest()
	a.onQuestionEdit(a.question, "请结合最早的回答说说为什么。")
	r.resolveSubmission(r.prepareQuestion)
	if a.pending == nil || len(a.pending.request.Preview().History) != 3 {
		t.Fatal("timeline erased older turns", a.message)
	}
}

func TestBookReviewLastUsesCompleteAnswerOnly(t *testing.T) {
	r, v := connectedDialogFixture(t)
	a := &r.tools
	clickReaderPrompt(t, v, locales.ReadingBookReviewLast())
	if a.pending != nil || a.cancel != nil || a.question != locales.ReadingBookPromptReview() || conversationTitle(a.question) != locales.ReadingBookReviewLast() {
		t.Fatal("expected editable review")
	}
	r.resolveSubmission(r.prepareQuestion)
	if a.pending == nil || a.pending.shortened {
		t.Fatal("review lost book", a.message)
	}
	view := a.pending.request.Preview()
	if view.Requests != 1 || !slices.Equal(view.History, []readingai.Exchange{a.lastTurn().Exchange}) || len(view.Memory) != 0 {
		t.Fatal("wrong review text")
	}
	a.dismissRequest()
	a.onQuestionEdit(a.question, a.question+"只看第一处。")
	r.resolveSubmission(r.prepareQuestion)
	if a.pending == nil || len(a.pending.request.Preview().History) != 2 {
		t.Fatal("edited prompt did not use regular context")
	}
	a.dismissRequest()
	a.question = ""
	a.lastTurn().Answer = strings.Repeat("长", readingai.MaxHistory+1)
	r.applyQuickPrompt("reviewLast")
	r.resolveSubmission(r.prepareQuestion)
	if a.pending != nil || !a.bad || a.message != locales.ReadingBookReviewLimit() || a.question != locales.ReadingBookPromptReview() {
		t.Fatal("partial review was allowed", a.message)
	}
	a.lastTurn().Chapter = "只读本章"
	if a.canReviewBookAnswer() {
		t.Fatal("chapter-only answer offered whole-book review")
	}
	a.question = ""
	a.inBook = false
	r.applyQuickPrompt("timeline")
	r.applyQuickPrompt("reviewLast")
	if a.question != "" || a.pending != nil {
		t.Fatal("book-only prompt in ordinary conversation")
	}
}
