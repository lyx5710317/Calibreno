package readingstate

import (
	"testing"
)

func TestBookLinksSurviveReopenAndSeparateAccounts(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	key := Key{Library: "library", BookID: 72, Format: "epub", Fingerprint: "first"}
	s := NewStore(root)
	u := Upload{Account: "one", Title: "渡船日志", Reference: "file-one"}
	if err := s.RecordUpload(ctx, key, u); err != nil {
		t.Fatal(err)
	}
	other := u
	other.Reference = "file-two"
	other.Account = "two"
	if err := s.RecordUpload(ctx, key, other); err != nil {
		t.Fatal(err)
	}
	chat, err := s.SaveItem(ctx, key, Conversation, Item{Title: "ordinary"}, []byte(`{"Version":2,"Turns":[{"Material":{"Scope":"chat"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	book, err := s.SaveItem(ctx, key, Conversation, Item{Title: "book"}, []byte(`{"Version":4,"Turns":[{"Material":{"Scope":"document"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RememberDialog(ctx, key, "one", true, book); err != nil {
		t.Fatal(err)
	}
	if err = s.RememberDialog(ctx, key, "one", false, chat); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s = NewStore(root)
	defer s.Close()
	key.Format = "EPUB"
	files, err := s.ListUploads(ctx, "one", &key)
	if err != nil || len(files) != 1 || files[0].Reference != u.Reference || files[0].Uploaded == 0 {
		t.Fatal(files, err)
	}
	labels, err := s.ConversationLabels(ctx, key)
	if err != nil || len(labels) != 2 || !labels[book.ID].Document || labels[chat.ID].Document {
		t.Fatal(labels, err)
	}
	for mode, want := range map[bool]Item{true: book, false: chat} {
		got, _, err := s.LastDialog(ctx, key, "one", mode)
		if err != nil || got != want {
			t.Fatal("dialog mismatch", got, err)
		}
		got, _, err = s.LastDialog(ctx, key, "two", mode)
		if err != nil || got.ID != "" {
			t.Fatal("account leak", got, err)
		}
	}
	changed := key
	changed.Fingerprint = "replaced"
	if files, err = s.ListUploads(ctx, "one", &changed); err != nil || len(files) != 0 {
		t.Fatal("revision leak", files, err)
	}
	if err = s.DeleteItem(ctx, key, Conversation, book); err != nil {
		t.Fatal(err)
	}
	if got, _, err := s.LastDialog(ctx, key, "one", true); err != nil || got.ID != "" {
		t.Fatal("deleted conversation restored")
	}
	if files, err = s.ListUploads(ctx, "one", nil); err != nil || len(files) != 1 {
		t.Fatal("deleting history removed file", err)
	}
	if err = s.ForgetUpload(ctx, u); err != nil {
		t.Fatal(err)
	}
	if got, _, err := s.LastDialog(ctx, key, "one", false); err != nil || got != chat {
		t.Fatal("deleting file removed chat")
	}
	if files, err = s.ListUploads(ctx, "two", nil); err != nil || len(files) != 1 || files[0].Reference != "file-two" {
		t.Fatal("wrong account affected", files, err)
	}
}
