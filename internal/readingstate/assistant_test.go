package readingstate

import (
	"database/sql"
	"errors"
	"testing"
)

func TestLocalAssistantIsolation(t *testing.T) {
	ctx := t.Context()
	key := Key{"books", 9, "epub", "revision"}
	root := t.TempDir()
	s := NewStore(root)
	save := func(kind ItemKind) Item {
		item, err := s.SaveItem(ctx, key, kind, Item{Title: "question"}, []byte(`{"text":"first"}`))
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	chat, note, prompt := save(Conversation), save(Note), save(Prompt)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = NewStore(root)
	defer s.Close()
	for _, other := range []Key{{"other", 9, "EPUB", "revision"}, {"books", 10, "EPUB", "revision"}, {"books", 9, "MOBI", "revision"}, {"books", 9, "EPUB", "new"}} {
		for _, kind := range []ItemKind{Note, Conversation} {
			items, err := s.ListItems(ctx, other, kind)
			if err != nil || len(items) > 0 {
				t.Fatal("book data visible across revisions", err)
			}
		}
		if _, err := s.LoadItem(ctx, other, Prompt, prompt); err != nil {
			t.Fatal(err)
		}
		if err := s.DeleteItem(ctx, other, Conversation, chat); !errors.Is(err, sql.ErrNoRows) {
			t.Fatal(err)
		}
	}
	key.Format = "EPUB"
	latest, err := s.SaveItem(ctx, key, Conversation, chat, []byte(`{"text":"followup"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveItem(ctx, key, Conversation, chat, []byte("1")); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("stale overwrite", err)
	}
	if err := s.DeleteItem(ctx, key, Conversation, latest); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveItem(ctx, key, Conversation, latest, []byte("1")); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("resurrected deleted chat", err)
	}
	data, err := s.LoadItem(ctx, key, Note, note)
	if err != nil || string(data) != `{"text":"first"}` {
		t.Fatal("lost independent note", err)
	}
	if err := s.DeleteItem(ctx, key, Prompt, prompt); err != nil {
		t.Fatal(err)
	}
}
