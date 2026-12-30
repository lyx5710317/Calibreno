package readingrecord

import (
	"encoding/json"
	"testing"
)

func TestChatExchangeWireFormat(t *testing.T) {
	const saved = `{"mode":"ask","question":"问","answer":"答"}`
	var e Exchange
	if err := json.Unmarshal([]byte(saved), &e); err != nil || !e.ValidChat() {
		t.Fatal(e, err)
	}
	raw, err := json.Marshal(e)
	if err != nil || string(raw) != saved || Chat != "chat" || Chat.IsSearch() {
		t.Fatal(string(raw), err)
	}
}
