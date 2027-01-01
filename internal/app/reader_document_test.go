//go:build !lite

package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
	"dalibre/internal/settings"
)

func bookDialogFixture(t *testing.T) (*bookReader, *ui.Tester) {
	t.Helper()
	a := newTestApp(t)
	a.settings.Assistant = settings.ReadingService{Enabled: true, Endpoint: "https://api.deepseek.com", Model: "deepseek-flash", RequiresSecret: true}
	r := serviceReader(t, a)
	r.toggleTools(sectionAI)
	v := ui.NewTester(r.view, 1050, 750)
	v.SetLocale("zh-Hans")
	v.Frame()
	return r, v
}

func TestBookDialogConsentAndDrafts(t *testing.T) {
	r, v := bookDialogFixture(t)
	a := &r.tools
	if !a.inBook || r.bookAvailable() || a.cancel != nil {
		t.Fatal("open must wait for consent")
	}
	sidebarShot(t, v, "book-authorization")
	if _, ok := v.Find(locales.ReadingBookApprove()); !ok {
		t.Fatal("missing consent action")
	}
	a.question = "意外按下回车"
	r.submitComposer()
	if !a.bad || a.pending != nil || r.bookAvailable() || a.cancel != nil {
		t.Fatal("enter cannot authorize")
	}
	clickBatch(t, v, locales.ReadingSimpleDialog())
	if a.inBook || a.question != "" || len(r.drafts) != 1 || r.history.document != nil {
		t.Fatal("book draft crossed modes")
	}
	sidebarShot(t, v, "simple")
	if _, ok := v.Find(locales.ReadingBookApprove()); ok {
		t.Fatal("upload in plain chat")
	}
	r.fillPrompt(a, "custom:test", "问题 {{book_content}}", readingai.Ask, readingai.WholeBook)
	if a.pendingScope != "" || a.source.Locator != "" {
		t.Fatal("custom prompt can read a book in ordinary chat")
	}
	a.onQuestionEdit(a.question, "这是普通问题")
	r.resolveSubmission(r.prepareQuestion)
	if a.pending == nil || a.pending.material.Scope != readingai.Chat || len(a.pending.request.Preview().History) != 0 || a.pending.request.Preview().Requests != 1 {
		t.Fatal("wrong ordinary chat", a.message)
	}
	a.dismissRequest()
	clickBatch(t, v, locales.ReadingBookDialog())
	if !a.inBook || a.question != "意外按下回车" || len(r.drafts) != 1 || r.bookAvailable() {
		t.Fatal("mode must recover only its draft, without an upload grant")
	}
	clickBatch(t, v, locales.ReadingPlainNav())
	if a.inBook || a.question != "这是普通问题" || r.history.document != nil {
		t.Fatal("plain draft restore failed")
	}
}

func TestBookDialogOfflineHistory(t *testing.T) {
	r, v := bookDialogFixture(t)
	a := &r.tools
	a.bound = r.positionKey()
	a.pending = &pendingQuestion{material: assistantMaterial{Scope: readingai.Document}}
	a.addReply(readingai.Preview{Mode: readingai.Ask, Question: "签收人是谁？", Requests: 1}, readingai.Answer{Text: "林荔。"})
	if !a.inBook || !a.canFollowUp() || a.thread.Version != documentThreadVersion || !localAnswer(*a.lastTurn()).Valid() {
		t.Fatal("invalid book reply")
	}
	r.saveAssistantItem(readingstate.Conversation)
	item := a.item
	if item.ID == "" {
		t.Fatal("unsaved conversation", a.message)
	}
	data, err := r.a.readers.store.LoadItem(t.Context(), r.positionKey(), readingstate.Conversation, item)
	if err != nil || strings.Contains(string(data), "file_id") {
		t.Fatal("unexpected saved document", err)
	}
	mixed, ok := decodeThread(data)
	if !ok {
		t.Fatal("book history decode")
	}
	mixed.Turns[0].Material.Scope = readingai.Chat
	corrupt, _ := json.Marshal(mixed)
	if _, ok = decodeThread(corrupt); ok {
		t.Fatal("a book answer became generic chat")
	}
	r.chooseBookMode(false)
	r.openAssistantItemKind(readingstate.Conversation, item)
	if !a.inBook || r.bookAvailable() || len(a.thread.Turns) != 1 || a.lastTurn().Answer != "林荔。" {
		t.Fatal("history must restore without remote access")
	}
	v.Frame()
	sidebarShot(t, v, "reconnect")
	if _, ok := v.Find(locales.ReadingBookReconnect()); !ok {
		t.Fatal("no reconnect control")
	}
	a.question = "追问"
	r.submitComposer()
	if !a.bad || a.pending != nil || r.history.document != nil || a.question != "追问" {
		t.Fatal("disconnected send lost draft or uploaded book")
	}
	r.chooseBookMode(false)
	if len(a.thread.Turns) != 0 || a.inBook {
		t.Fatal("ordinary chat inherited remote answers")
	}
}

func TestBookDialogPresets(t *testing.T) {
	r, _ := bookDialogFixture(t)
	for _, id := range []string{"chapter", "foreshadow", "people", "roles", "book", "annotate"} {
		r.applyQuickPrompt(id)
		a := &r.tools
		if a.question == "" || a.question != r.documentPrompt(id) || a.pendingScope != "" || a.pending != nil || a.cancel != nil || a.lookup.open || strings.Contains(a.question, "抽样") {
			t.Fatalf("unexpected preset %q", id)
		}
	}
	r.a.settings.Assistant.Endpoint = "https://example.org"
	if r.supportsAttachedBook() {
		t.Fatal("accepted custom provider")
	}
}

func TestBookDialogHighlightUsesOrdinaryChat(t *testing.T) {
	r, v := bookDialogFixture(t)
	r.evaluate = func(_ context.Context, script string) (any, error) {
		if !strings.HasSuffix(script, ".takeSelection(7)") {
			t.Fatal("unexpected read", script)
		}
		return `{"chapter":"第三段","locator":"epubcfi(/6/2)","part":0,"parts":1,"text":"若夫霪雨霏霏"}`, nil
	}
	r.askSelection(7)
	v.Frame()
	if r.tools.inBook || r.tools.source.Text != "若夫霪雨霏霏" || r.tools.question != "" || r.history.document != nil {
		t.Fatal("highlight did not become a standalone question")
	}
	clickReaderPrompt(t, v, locales.ReadingTranslate())
	if r.tools.question != locales.ReadingQuickTranslateText() || r.tools.source.Text != "若夫霪雨霏霏" || r.tools.pending != nil {
		t.Fatal("translation should be editable")
	}
	r.resolveSubmission(r.prepareQuestion)
	p := r.tools.pending
	if p == nil || p.material.Scope != readingai.Selection || len(p.request.Preview().Sources) != 1 || len(p.request.Preview().History) != 0 {
		t.Fatal("selection crossed modes", r.tools.message)
	}
	r.tools.dismissRequest()
	r.file.Size = readingai.MaxBookBytes + 1
	if r.supportsAttachedBook() {
		t.Fatal("oversize file offered for upload")
	}
}

func TestBookDialogCompactControls(t *testing.T) {
	r, v := bookDialogFixture(t)
	v.SetSize(660, 460)
	for _, lang := range []string{"zh-Hans", "zh-Hant", "en"} {
		i18n.SetLocaleFunc(func() string { return lang })
		v.SetLocale(lang)
		for _, scale := range []float32{1, 1.25, 1.5} {
			v.SetScale(scale)
			r.chooseBookMode(true)
			v.Frame()
			for _, label := range []string{locales.ReadingBookNav(), locales.ReadingPlainNav(), locales.ReadingBookApprove()} {
				b, ok := v.Find(label)
				if !ok || b.X < 300 || b.X+b.W > 660 || b.Y < 56 || b.Y+b.H > 460 {
					t.Errorf("consent %s %g %q %v", lang, scale, label, b)
				}
			}
			r.chooseBookMode(false)
			v.Frame()
			var edge float32
			for _, label := range []string{locales.ReadingThink(), locales.ReadingPrompts(), locales.ReadingComposeSend()} {
				b, ok := v.Find(label)
				if !ok || b.X < edge || b.X+b.W > 660 || b.Y < 56 || b.Y+b.H > 460 {
					t.Errorf("actions %s %g %q %v", lang, scale, label, b)
				}
				edge = b.X + b.W
			}
		}
	}
}
func TestBookDialogEffortControl(t *testing.T) {
	r, v := bookDialogFixture(t)
	clickBatch(t, v, locales.ReadingSimpleDialog())
	clickBatch(t, v, locales.ReadingThink())
	sidebarShot(t, v, "thinking")
	clickBatch(t, v, locales.ReadingEffort()+" · "+locales.ReadingEffortLow())
	v.Frame()
	if r.a.settings.ReadingEffort != "low" {
		t.Fatal("effort choice not retained")
	}
	clickBatch(t, v, locales.ReadingThink()+" · "+locales.ReadingEffortOff())
	if r.a.settings.ReadingEffort != "off" || v.HasText(locales.ReadingEffort()) {
		t.Fatal("off should hide effort choices")
	}
	clickBatch(t, v, locales.ReadingThink()+" · "+locales.ReadingThinkOn())
	if r.a.settings.ReadingEffort != "on" {
		t.Fatal("toggle on")
	}
	clickBatch(t, v, locales.ReadingEffort()+" · "+locales.ReadingEffortLow())
	r.chooseBookMode(true)
	r.chooseBookMode(false)
	v.Frame()
	if r.a.settings.ReadingEffort != "low" {
		t.Fatal("mode change reset effort")
	}
}

func TestHistoryOptOutSurvivesReaderNavigation(t *testing.T) {
	r, _ := bookDialogFixture(t)
	a := &r.tools
	a.bound = r.positionKey()
	a.pending = &pendingQuestion{material: assistantMaterial{Scope: readingai.Document}}
	a.addReply(readingai.Preview{Mode: readingai.Ask, Question: "第一章", Requests: 1}, readingai.Answer{Text: "答复"})
	r.saveAssistantItem(readingstate.Conversation)
	item := a.item
	if item.ID == "" {
		t.Fatal(a.message)
	}
	r.newConversation()
	a.question = "未发送的问题"
	r.parkDraft()
	a.question = ""
	a.keep = false
	r.restoreDraft(0)
	if a.keep || a.question != "未发送的问题" {
		t.Error("restoring a draft changed history opt-out or draft text")
	}
	a.keep = false
	r.openAssistantItemKind(readingstate.Conversation, item)
	if a.keep || a.item.ID != item.ID {
		t.Error("opening a saved conversation changed history opt-out")
	}
	a.keep = false
	r.browseAssistant(readingstate.Conversation)
	r.removeAssistant(item)
	if a.keep || a.item.ID != "" {
		t.Error("deleting the current conversation changed history opt-out")
	}
}

func TestBookDialogRefreshAfterModelChange(t *testing.T) {
	for _, state := range []string{"open", "notes", "hidden", "saving", "plain"} {
		t.Run(state, func(t *testing.T) {
			r, _ := bookDialogFixture(t)
			a := r.a
			a.readers.ai.sessionSecret = "new-test-credential"
			want, err := a.access(sectionAI).bookClient()
			if err != nil {
				t.Fatal(err)
			}
			r.history.account = "previous"
			r.tools.question = "保留草稿"
			var notes, save toolTask
			switch state {
			case "notes":
				r.toggleTools(sectionNotes)
				notes = r.startTool()
			case "hidden":
				r.hideTools()
			case "saving":
				save = r.startTool()
				r.tools.saving = true
			case "plain":
				r.chooseBookMode(false)
			}
			a.refreshReaderTools(sectionAI)
			if state == "saving" {
				if save.ctx.Err() != nil || r.history.account != "" {
					t.Fatal("reconnect interrupted local save")
				}
				save.post(true, func(t *readerTools) { t.saving = false })
			}
			if state == "notes" && (r.tools.panel != sectionNotes || notes.ctx.Err() != nil) {
				t.Fatal("reconnect interrupted notes")
			}
			if state == "plain" {
				if r.history.account != "" || r.tools.inBook {
					t.Fatal("plain chat reconnected book")
				}
				return
			}
			at := r.assistantTools()
			if r.history.account != want.BookAccount() || at.question != "保留草稿" || at.checking || at.pending != nil || r.history.document != nil {
				t.Fatal("wrong account or lost draft after reconnect")
			}
		})
	}
}

func TestBookDialogReconnectKnownUploadBeforeReadingBook(t *testing.T) {
	r, _ := bookDialogFixture(t)
	a := r.a
	a.readers.ai.sessionSecret = "synthetic"
	client, err := a.access(sectionAI).bookClient()
	if err != nil {
		t.Fatal(err)
	}
	// This deliberately invalid local reference cannot produce a provider request.
	u, err := a.readers.store.RecordUpload(t.Context(), r.positionKey(), readingstate.Upload{Account: client.BookAccount(), Reference: "invalid", Title: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	var queue []func()
	a.run = func(fn func()) { queue = append(queue, fn) }
	r.authorizeBook()
	if len(queue) != 1 {
		t.Fatal("missing local lookup")
	}
	queue[0]()
	if len(queue) != 2 || !r.tools.checking {
		t.Fatal("existing upload was not rechecked")
	}
	queue[1]()
	if !r.history.checkFailed || r.history.link != u || r.tools.checking || r.bookAvailable() {
		t.Fatal("invalid file reference treated as a new upload grant")
	}
}

func TestBookDialogVerifiedQuoteLink(t *testing.T) {
	r, v := bookDialogFixture(t)
	calls := quoteEvaluator(t, r)
	a := &r.tools
	a.bound = r.positionKey()
	a.pending = &pendingQuestion{material: assistantMaterial{Scope: readingai.Document}}
	a.addReply(readingai.Preview{Mode: readingai.Ask, Question: "渡船为什么等待？", Requests: 1}, readingai.Answer{Text: quoteReply})
	v.SetSize(1120, 800)
	v.Frame()
	v.Frame()
	sidebarShot(t, v, "verified-quotation")
	if *calls != 1 || len(r.commands) != 0 || a.lastTurn().Answer != quoteReply || !a.canFollowUp() {
		t.Fatal("link changed history or navigated automatically")
	}
	clickBatch(t, v, "【1】")
	checkQuoteCommand(t, r)
	if *calls != 1 {
		t.Fatal("click triggered another lookup")
	}
	r.saveAssistantItem(readingstate.Conversation)
	data, err := r.a.readers.store.LoadItem(t.Context(), r.positionKey(), readingstate.Conversation, a.item)
	if err != nil || strings.Contains(string(data), "epubcfi") || strings.Contains(string(data), "#book-") || strings.Contains(string(data), "【1】") {
		t.Fatal("generated anchors in history", err)
	}
	saved := a.item
	r.newConversation()
	v.Frame()
	r.openAssistantItemKind(readingstate.Conversation, saved)
	v.Frame()
	v.Frame()
	if *calls != 2 {
		t.Fatal("reopened conversation not rechecked")
	}
	clickBatch(t, v, "【1】")
	checkQuoteCommand(t, r)
}

func TestBookQuoteStreamingAndPlainRepliesStayUnlinked(t *testing.T) {
	r, _ := bookDialogFixture(t)
	calls := quoteEvaluator(t, r)
	turn := assistantTurn{Exchange: readingai.Exchange{Question: "原文里怎么说？", Mode: readingai.Ask, Answer: quoteReply}, Material: assistantMaterial{Scope: readingai.Document}}
	streaming := true
	v := ui.NewTester(func(c *ui.Context) {
		r.answerContent(c, turn, streaming)
		r.finishQuoteFrame()
	}, 510, 680)
	v.Frame()
	streaming = false
	turn.Material.Scope = readingai.Chat
	v.Frame()
	if *calls != 0 || r.quotes.answers != nil {
		t.Fatal("streaming or plain-chat content read a book")
	}
	turn.Material.Scope = readingai.Document
	turn.Answer = "这是一句不带引文的个人理解。[1]"
	v.Frame()
	if _, ok := v.Find("【1】"); ok || *calls != 0 {
		t.Fatal("a model-generated number became evidence")
	}
}

func TestBookQuoteSavedAnswerSurvivesDeletedChat(t *testing.T) {
	r, v := bookDialogFixture(t)
	a := &r.tools
	a.bound = r.positionKey()
	a.pending = &pendingQuestion{material: assistantMaterial{Scope: readingai.Document}}
	a.addReply(readingai.Preview{Mode: readingai.Ask, Question: "为什么要等？", Requests: 1}, readingai.Answer{Text: quoteReply})
	r.saveAssistantItem(readingstate.Conversation)
	chat := a.item
	r.saveAnswer(*a.lastTurn())
	if len(r.notes.items) != 1 || chat.ID == "" {
		t.Fatal("fixture missing conversation or saved note")
	}
	item := r.notes.items[0].Item
	r.browseAssistant(readingstate.Conversation)
	r.removeAssistant(chat)
	r.selectTab(sectionNotes)
	r.openNote(item)
	calls := quoteEvaluator(t, r)
	v.Frame()
	v.Frame()
	if *calls != 1 || r.notes.opened == nil || len(r.notes.opened.data.Sources) != 0 {
		t.Fatal("offline note depended on its original conversation")
	}
	clickBatch(t, v, "【1】")
	checkQuoteCommand(t, r)
}
