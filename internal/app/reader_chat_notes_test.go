//go:build !lite

package app

import (
	"net/http"
	"testing"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
)

func TestPlainChatHistoryAndNoteEditor(t *testing.T) {
	r, v := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("local history contacted provider") })
	r.tools.bound = r.positionKey()
	r.tools.pending = &pendingQuestion{material: assistantMaterial{Scope: readingai.Chat}}
	r.tools.addReply(readingai.Preview{Mode: readingai.Ask, Question: "举个例子？", Requests: 1}, readingai.Answer{Text: "示例 [1]"})
	r.saveAssistantItem(readingstate.Conversation)
	item := r.tools.item
	if item.ID == "" || item.Title != "举个例子？" {
		t.Fatal("missing saved chat", item, r.tools.message)
	}
	r.newConversation()
	r.openAssistantItemKind(readingstate.Conversation, item)
	v.Frame()
	if len(r.tools.thread.Turns) != 1 || !r.tools.thread.Turns[0].validChat() || r.tools.source.Locator != "" {
		t.Fatal("could not reopen plain chat", r.tools.message)
	}
	turn := r.tools.thread.Turns[0]
	r.saveAnswer(turn)
	if len(r.notes.items) != 1 || !r.notes.items[0].FromAI || r.notes.items[0].ID != turn.noteID {
		t.Fatal("chat reply not saved", r.tools.message)
	}
	r.saveAnswer(turn)
	v.Frame()
	if r.notes.opened == nil || r.notes.opened.label() != locales.ReadingChat() || len(r.notes.opened.data.Sources) != 0 || v.HasText(locales.ReadingLocate()+" [1]") {
		t.Fatal("duplicate did not open a source-free note", v.Texts())
	}
	r.editNote(*r.notes.opened)
	v.Frame()
	if len(r.notes.draft.checked) != 0 || v.HasText(locales.ReadingUnderline()) {
		t.Fatal("offered source actions for plain chat", v.Texts())
	}
	r.notes.draft.data.Body = "改写后的正文"
	r.saveNote()
	v.Frame()
	if r.notes.opened == nil || r.notes.opened.data.Answer != turn.Answer || r.notes.opened.data.Body != "改写后的正文" || len(r.notes.items) != 1 {
		t.Fatal("lost original reply or local edits", r.tools.message)
	}
}
