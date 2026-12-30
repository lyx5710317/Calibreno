//go:build !lite

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"dalibre/internal/readingai"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

// Exercise the full passage and merge budgets, including supplementary-plane
// text, then continue the saved conversation beyond its outbound history window.
func TestAssistantLongChapterAndSavedFollowUps(t *testing.T) {
	const parts, followUps, longTurn = readingai.MaxParts, 12, 6
	passages := make([]readingtext.Passage, parts)
	digest := make([]readingai.Source, parts)
	for i := range passages {
		marker := fmt.Sprintf("%02d", i+1)
		passages[i] = readingtext.Passage{
			Part: i, Parts: parts, Href: "private.xhtml",
			Fragment: readingtext.Fragment{
				Text:    marker + strings.Repeat("𠀀", readingai.MaxText-len(marker)),
				Locator: fmt.Sprintf("epubcfi(/6/%d)", (i+1)*2), Chapter: "本地章名",
			},
		}
		digest[i] = readingai.Source{ID: i + 1, Text: marker + strings.Repeat("摘", readingai.MaxText/parts-len(marker))}
	}
	raw, err := json.Marshal(passages)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	sent := make(chan readingai.Preview, 1)
	r, _ := assistantFixture(t, func(w http.ResponseWriter, req *http.Request) {
		n := int(calls.Add(1))
		var wire struct {
			Messages []struct{ Content string }
		}
		var payload readingai.Preview
		body, err := io.ReadAll(req.Body)
		if err != nil || json.Unmarshal(body, &wire) != nil || len(wire.Messages) != 2 ||
			json.Unmarshal([]byte(wire.Messages[1].Content), &payload) != nil {
			t.Error("malformed request")
			http.Error(w, "invalid", 400)
			return
		}
		data := string(body)
		if strings.Contains(data, "epubcfi") || strings.Contains(data, "本地章名") || strings.Contains(data, "private.xhtml") {
			t.Error("sent local chapter metadata")
		}
		if n <= parts {
			if len(payload.Sources) != 1 || payload.Sources[0].Text != passages[n-1].Text || len(payload.History) != 0 {
				t.Errorf("part %d missing, reordered or mixed with history", n)
			}
			fmt.Fprintf(w, `{"choices":[{"message":{"content":"%s [1]"}}]}`, digest[n-1].Text)
			return
		}
		if !slices.Equal(payload.Sources, digest) || strings.Contains(data, "𠀀") {
			t.Errorf("request %d lost a summary or resent original text", n)
		}
		select {
		case sent <- payload:
		default:
			t.Error("duplicate merge or follow-up request")
		}
		answer := fmt.Sprintf("答复%d [%d]", n-parts-1, parts)
		if n == parts+1+longTurn {
			answer += strings.Repeat("长", readingai.MaxHistory)
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":"%s"}}]}`, answer)
	})
	r.evaluate = func(_ context.Context, script string) (any, error) {
		if script != "globalThis.calibrenoReader?.passage(true,-1)" {
			return nil, fmt.Errorf("unexpected chapter request %s", script)
		}
		return string(raw), nil
	}
	r.readPassage(true, -1)
	var item readingstate.Item
	for i := 0; i <= followUps; i++ {
		before := calls.Load()
		r.tools.question = fmt.Sprintf("问题%d", i)
		r.prepareQuestion()
		if calls.Load() != before || r.tools.pending == nil {
			t.Fatalf("turn %d preview: %s", i, r.tools.message)
		}
		v := r.tools.pending.request.Preview()
		if i == 0 {
			if v.Requests != parts+1 || len(v.Sources) != parts {
				t.Fatal("incomplete chapter preview")
			}
		} else if !r.tools.canFollowUp() || v.Requests != 1 || !slices.Equal(v.Sources, digest) {
			t.Fatalf("turn %d lost its summary context", i)
		}
		want := min(i, readingai.MaxTurns)
		if i > longTurn {
			// Only the most recent reply can be shortened. Later requests
			// contain complete exchanges after the oversized reply.
			want = min(max(1, i-longTurn-1), readingai.MaxTurns)
		}
		if len(v.History) != want {
			t.Fatalf("turn %d: history=%d, want %d", i, len(v.History), want)
		}
		for j, h := range v.History {
			if h.Question != fmt.Sprintf("问题%d", i-want+j) {
				t.Fatalf("turn %d: stale context", i)
			}
		}
		if i == longTurn+1 && (!strings.HasSuffix(v.History[0].Answer, "…") || utf8.RuneCountInString(v.History[0].Question+v.History[0].Answer) != readingai.MaxHistory) {
			t.Fatal("oversized previous answer exceeded the review budget")
		}
		r.sendQuestion()
		if r.tools.bad || r.tools.item.ID == "" || len(r.tools.thread.Turns) != i+1 || calls.Load() != int32(parts+1+i) {
			t.Fatalf("turn %d save: %s, requests=%d", i, r.tools.message, calls.Load())
		}
		actual := <-sent
		if actual.Question != v.Question || !slices.Equal(actual.History, v.History) {
			t.Fatalf("turn %d sent unreviewed history", i)
		}
		if i > 0 && (item.ID != r.tools.item.ID || item.Updated >= r.tools.item.Updated) {
			t.Fatalf("turn %d failed to advance the saved conversation", i)
		}
		item = r.tools.item
		if i == longTurn || i == followUps {
			r.newConversation()
			r.browseAssistant(readingstate.Conversation)
			if len(r.tools.entries) != 1 || r.tools.entries[0] != item {
				t.Fatalf("turn %d history missing or duplicated", i)
			}
			r.openAssistantItem(r.tools.entries[0])
			turns := r.tools.thread.Turns
			if len(turns) != i+1 || !r.tools.canFollowUp() || len(turns[0].Sources) != parts ||
				turns[0].Sources[parts-1].Locator != passages[parts-1].Locator ||
				utf8.RuneCountInString(turns[longTurn].Answer) <= readingai.MaxHistory || calls.Load() != int32(parts+1+i) {
				t.Fatal("offline reopen lost history, locator, or original long answer")
			}
		}
	}
}
