package readingai

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"
)

func memoryHistory() []Exchange {
	return []Exchange{
		{Mode: Ask, Question: "最初的称呼 [7]", Answer: "小满 [7]"},
		{Mode: Ask, Question: "全名是什么", Answer: strings.Repeat("𠀀", 1500) + "陆青 [8]"},
		{Mode: Ask, Question: "一条别的消息", Answer: "不相关"},
		{Mode: Ask, Question: "近一", Answer: "答一"},
		{Mode: Ask, Question: "近二", Answer: "答二"},
		{Mode: Ask, Question: "近三", Answer: "答三"},
		{Mode: Ask, Question: "近四", Answer: "答四"},
	}
}

func TestMemorySnapshotAndRelevance(t *testing.T) {
	c := mock(t, func(http.ResponseWriter, *http.Request) { t.Error("history selection made a request") })
	for _, chat := range []bool{false, true} {
		history := memoryHistory()
		var p *Prepared
		var err error
		if chat {
			p, err = c.PrepareChat("陆青是谁", history)
		} else {
			p, err = c.PrepareTurn(Ask, "陆青是谁", []Fragment{{Locator: "private", Text: "陆青是闸工。"}}, history)
		}
		if err != nil {
			t.Fatal(err)
		}
		want := p.Preview()
		if !slices.Equal(want.History, history[len(history)-MaxTurns:]) || len(want.Memory) != 2 ||
			want.Memory[0].Question != "最初的称呼" || want.Memory[0].Answer != "小满" ||
			!strings.HasPrefix(want.Memory[1].Answer, "…") || !strings.HasSuffix(want.Memory[1].Answer, "陆青") {
			t.Fatal("opening or matching excerpt missing", want)
		}
		history[0].Question = "mutated"
		review := p.Preview()
		review.Memory[0].Question = "mutated"
		review.History[0].Answer = "mutated"
		keyed, err := p.WithKey("confirmed")
		if err != nil {
			t.Fatal(err)
		}
		var wire struct{ Messages []message }
		var got Preview
		if json.Unmarshal(keyed.payload(true), &wire) != nil || len(wire.Messages) != 2 ||
			!strings.Contains(wire.Messages[0].Content, "memory") ||
			json.Unmarshal([]byte(wire.Messages[1].Content), &got) != nil ||
			!slices.Equal(want.Memory, got.Memory) || !slices.Equal(want.History, got.History) ||
			!slices.Equal(want.Sources, got.Sources) || got.Question != want.Question {
			t.Fatal("memory was not bound to the preview")
		}
		for _, forbidden := range []string{"[7]", "[8]", "mutated", "不相关", "private"} {
			if strings.Contains(wire.Messages[1].Content, forbidden) {
				t.Fatal("unexpected content", forbidden)
			}
		}
	}
}

func TestMemoryBudgetAndDeduplication(t *testing.T) {
	c := mock(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected generation") })
	h := memoryHistory()
	h[0].Question = strings.Repeat("起", MaxQuestion)
	h[0].Answer = strings.Repeat("𠀀", MaxHistory)
	for _, left := range []int{MaxHistory - 16, 700, 47, 0} {
		h[len(h)-1].Answer = strings.Repeat("字", MaxHistory-14-left)
		p, err := c.PrepareChat("陆青", h)
		if err != nil {
			t.Fatal(err)
		}
		view := p.Preview()
		if !slices.Equal(view.History, h[len(h)-MaxTurns:]) {
			t.Fatal("excerpts displaced recent turns")
		}
		size := 0
		for _, m := range view.Memory {
			n := utf8.RuneCountInString(m.Question + m.Answer)
			if n > MaxMemory/2 || !m.ValidChat() {
				t.Fatal("invalid or oversized excerpt", n)
			}
			size += n
		}
		if size != min(left, MaxMemory) {
			t.Fatal("shared history and memory budget", size, left)
		}
		if left > 0 && (len(view.Memory) != 2 || !strings.Contains(view.Memory[1].Answer, "陆青")) {
			t.Fatal("long opening displaced relevant passage")
		}
	}
	h = memoryHistory()
	h[0] = h[3]
	h[0].Answer += " [3]"
	h[1] = h[2]
	h[1].Question += " [5]"
	p, err := c.PrepareChat("一条别的消息", h)
	if err != nil || !slices.Equal(p.Preview().Memory, []Exchange{h[2]}) {
		t.Fatal("repeated an exchange or retained a stale citation", err)
	}
	h[0].Mode = Translate
	if _, err = c.PrepareChat("问题", h); err != ErrInput {
		t.Fatal("non-chat history entered memory")
	}
	p, err = c.PrepareTurn(Ask, "一条别的消息", []Fragment{{Locator: "private", Text: "片段"}}, h)
	if err != nil || !slices.Equal(p.Preview().Memory, []Exchange{h[2]}) {
		t.Fatal("duplicate text across modes should only be sent once")
	}
}

func TestReadSoFarHistoryIsExplicit(t *testing.T) {
	c := mock(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected lookup") })
	src := []Fragment{{Locator: "epubcfi(/6/2)", Range: "epubcfi(/6/2!/4,/2:0,/2:6)", Section: 1, Text: "小满是别名。"}}
	limited, err := c.PrepareEvidence(ReadSoFar, Ask, "陆青", src)
	if err != nil {
		t.Fatal(err)
	}
	h := memoryHistory()
	follow, err := limited.WithHistory(h)
	if err != nil || len(follow.Preview().History) != MaxTurns || len(follow.Preview().Memory) != 2 {
		t.Fatal("lost valid history", err)
	}
	empty, err := follow.WithHistory(nil)
	if err != nil || len(empty.Preview().Memory) != 0 || len(empty.Preview().History) != 0 || len(follow.Preview().Memory) != 2 || len(limited.Preview().History) != 0 || len(limited.Preview().Memory) != 0 {
		t.Fatal("mutated the original request")
	}
	whole, err := c.PrepareEvidence(WholeBook, Ask, "问", src)
	if err != nil {
		t.Fatal(err)
	}
	normal, err := c.Prepare(Ask, "问", src)
	if err != nil {
		t.Fatal(err)
	}
	chat, err := c.PrepareChat("问", nil)
	if err != nil {
		t.Fatal(err)
	}
	multi, err := c.PrepareChapter("问", []Fragment{src[0], src[0]})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []*Prepared{nil, whole, normal, chat, multi} {
		if _, err = p.WithHistory(h); err != ErrInput {
			t.Fatal("history attached outside a read-so-far request")
		}
	}
	for _, p := range []*Prepared{nil, whole, limited, normal, chat} {
		if _, err = p.WithPriorContext(h[0]); err != ErrInput {
			t.Fatal("prior context attached outside a chapter request")
		}
	}
}

func TestChapterPriorContextOnlyOnFinalRequest(t *testing.T) {
	for _, count := range []int{1, 2} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			var calls atomic.Int32
			wantCalls := 1
			if count > 1 {
				wantCalls = count + 1
			}
			prior := Exchange{Mode: Summarize, Answer: "上轮称呼是小满 [42]"}
			want := []Exchange{{Mode: Summarize, Answer: "上轮称呼是小满"}}
			c := mock(t, func(w http.ResponseWriter, r *http.Request) {
				var wire struct{ Messages []message }
				var sent Preview
				if json.NewDecoder(r.Body).Decode(&wire) != nil || len(wire.Messages) != 2 ||
					json.Unmarshal([]byte(wire.Messages[1].Content), &sent) != nil || len(sent.History) != 0 {
					t.Error("invalid chapter request")
					return
				}
				if int(calls.Add(1)) < wantCalls {
					if len(sent.Memory) != 0 || strings.Contains(wire.Messages[1].Content, "小满") {
						t.Error("intermediate request received prior context")
					}
				} else if !slices.Equal(sent.Memory, want) || !strings.Contains(wire.Messages[0].Content, "来自上轮回答") {
					t.Error("final request lost prior context or its attribution rule")
				}
				io.WriteString(w, `{"choices":[{"message":{"content":"本章陆青。"}}]}`)
			})
			parts := []Fragment{{Locator: "a", Text: "陆青在东站。"}, {Locator: "b", Text: "陆青是闸工。"}}
			base, err := c.PrepareChapterTurn(Ask, "这个名字如何理解", parts[:count])
			if err != nil {
				t.Fatal(err)
			}
			for _, bad := range []Exchange{{Mode: Ask, Answer: "[4]"}, {Mode: Ask, Answer: "\xff"}, {Mode: "system", Answer: "text"}} {
				if _, err := base.WithPriorContext(bad); err != ErrInput {
					t.Fatal("accepted invalid prior context")
				}
			}
			p, err := base.WithPriorContext(prior)
			if err != nil || !slices.Equal(p.Preview().Memory, want) || len(base.Preview().Memory) != 0 || p.Preview().Requests != wantCalls {
				t.Fatal("invalid prior preview", err)
			}
			if _, err = p.WithPriorContext(prior); err != ErrInput {
				t.Fatal("overwrote prior context")
			}
			if _, err = p.Send(t.Context(), nil); err != nil || int(calls.Load()) != wantCalls {
				t.Fatal("wrong request count", err, calls.Load())
			}
		})
	}
}
