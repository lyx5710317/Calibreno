package app

import (
	"encoding/json"
	"strings"
	"testing"

	"dalibre/internal/readingrecord"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

func TestPlainChatRecords(t *testing.T) {
	ctx := t.Context()
	key := readingstate.Key{Library: "test", BookID: 1, Format: "EPUB", Fingerprint: "first"}
	root := t.TempDir()
	store := readingstate.NewStore(root)
	chat := assistantTurn{
		Exchange: readingrecord.Exchange{Mode: readingrecord.Ask, Question: "问题", Answer: "回答 [1]"},
		Material: assistantMaterial{Scope: readingrecord.Chat},
	}
	page := assistantTurn{
		Exchange: readingrecord.Exchange{Mode: readingrecord.Ask, Question: "材料是什么？", Answer: "原句 [1]"},
		Material: assistantMaterial{Scope: readingrecord.Page},
		Sources:  []readingtext.Fragment{{Text: "原句", Locator: "epubcfi(/6/2)"}},
	}
	thread := assistantThread{Version: threadVersion, Turns: []assistantTurn{chat, page, chat}}
	payload, err := json.Marshal(thread)
	if err != nil {
		t.Fatal(err)
	}
	item, err := store.SaveItem(ctx, key, readingstate.Conversation, readingstate.Item{Title: chat.Question}, payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = readingstate.NewStore(root)
	defer store.Close()
	labels, err := store.ConversationLabels(ctx, key)
	if err != nil || labels[item.ID] != (readingstate.ConversationLabel{Question: chat.Question}) {
		t.Fatal("history leaked another turn's text", labels, err)
	}
	raw, err := store.LoadItem(ctx, key, readingstate.Conversation, item)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := decodeThread(raw)
	if !ok || len(got.Turns) != 3 || !got.Turns[0].validChat() || !got.Turns[2].validChat() ||
		len(got.Turns[1].Sources) != 1 || got.Turns[1].Sources[0] != page.Sources[0] {
		t.Fatal("mixed chat and material thread did not round trip", got)
	}
	n := localAnswer(got.Turns[2])
	if !n.Valid() || n.Identity() != got.Turns[0].noteID || n.Scope != "chat" || len(n.Sources) != 0 || n.Body != chat.Answer {
		t.Fatal("wrong local note", n)
	}
	saved, err := store.SaveNote(ctx, key, readingstate.Item{Title: chat.Question}, n)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.DeleteItem(ctx, key, readingstate.Conversation, item); err != nil {
		t.Fatal(err)
	}
	data, err := store.LoadItem(ctx, key, readingstate.Note, saved)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := decodeLocalNote(data, saved.Updated)
	if err != nil || restored.Identity() != saved.ID || restored.Question != chat.Question || restored.Answer != chat.Answer {
		t.Fatal(restored, err)
	}
}

func TestRejectImplicitChatRecords(t *testing.T) {
	chat := assistantTurn{
		Exchange: readingrecord.Exchange{Mode: readingrecord.Ask, Question: "问", Answer: "答"},
		Material: assistantMaterial{Scope: readingrecord.Chat},
	}
	for _, change := range []func(*assistantTurn){
		func(h *assistantTurn) { h.Mode = "system" },
		func(h *assistantTurn) { h.Mode = "explain" },
		func(h *assistantTurn) { h.Question = " " },
		func(h *assistantTurn) { h.Question = strings.Repeat("字", readingrecord.MaxQuestion+1) },
		func(h *assistantTurn) { h.Answer = " " },
		func(h *assistantTurn) { h.Coverage = readingrecord.Chat },
		func(h *assistantTurn) { h.Coverage = readingrecord.Chapter },
		func(h *assistantTurn) { h.Access.Contents = true },
		func(h *assistantTurn) { h.Access.Position = true },
		func(h *assistantTurn) { h.Material.Href = "chapter" },
		func(h *assistantTurn) { h.Material.Progress = "50%" },
		func(h *assistantTurn) { h.Material.Scope = readingrecord.Page },
		func(h *assistantTurn) { h.Material.Scope = "" },
		func(h *assistantTurn) { h.Material.Scope = "unknown" },
		func(h *assistantTurn) { h.Edited = true },
		func(h *assistantTurn) { h.ChapterSummary = true },
		func(h *assistantTurn) { h.Template = "{{title}}" },
		func(h *assistantTurn) { h.Sources = []readingtext.Fragment{{Text: "原句", Locator: "epubcfi(/6/2)"}} },
	} {
		h := chat
		change(&h)
		data, err := json.Marshal(assistantThread{Version: threadVersion, Turns: []assistantTurn{chat, h}})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := decodeThread(data); ok || h.validRecord() || localAnswer(h).Valid() {
			t.Fatalf("accepted invalid chat %+v", h)
		}
	}
	legacy, err := json.Marshal(assistantThread{Turns: []assistantTurn{chat}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := decodeThread(legacy); ok {
		t.Fatal("accepted source-free legacy thread")
	}
}
