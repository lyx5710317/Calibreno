package readingai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestBookContextChronologyAndExactRepeats(t *testing.T) {
	c := mock(t, func(http.ResponseWriter, *http.Request) { t.Error("prepare sent a request") })
	b := &BookFile{client: c, id: "file-local"}
	h := []Exchange{
		{Mode: Ask, Question: "青鸥是木匠。", Answer: "最早的约定"},
		{Mode: Ask, Question: "更正，青鸥指闸工。", Answer: "更正后的约定"},
		{Mode: Ask, Question: "第一问", Answer: "答一"},
		{Mode: Ask, Question: "第二问", Answer: "答二"},
		{Mode: Ask, Question: "第三问", Answer: "旧答案"},
		{Mode: Ask, Question: "第三问", Answer: "新答案"},
		{Mode: Ask, Question: "第三问", Answer: "新答案"},
	}
	original := slices.Clone(h)
	p, err := b.Prepare("青鸥是谁？", h, "off")
	if err != nil {
		t.Fatal(err)
	}
	v := p.Preview()
	if !slices.Equal(v.Memory, original[:2]) || !slices.Equal(v.History, original[2:6]) || !slices.Equal(h, original) {
		t.Fatal("context changed, out of order or lost correction", v)
	}
	body, err := b.payload(p, true)
	if err != nil {
		t.Fatal(err)
	}
	var req struct {
		Messages []struct{ Content json.RawMessage }
	}
	if err := json.Unmarshal(body, &req); err != nil || len(req.Messages) != 2 {
		t.Fatal("request", err)
	}
	var parts []bookPart
	if err := json.Unmarshal(req.Messages[1].Content, &parts); err != nil || len(parts) != 2 || parts[0].FileID != b.id || parts[1].Type != "text" {
		t.Fatal("parts", err)
	}
	text := parts[1].Text
	prev := -1
	for _, s := range []string{"最早的约定", "更正后的约定", "第一问", "旧答案", "新答案", "青鸥是谁？"} {
		i := strings.Index(text, s)
		if i <= prev || strings.Count(text, s) != 1 {
			t.Fatal("unexpected order or duplicated context", text)
		}
		prev = i
	}
}

func TestBookNarrowedRequestsStayBound(t *testing.T) {
	const chapter = "这段正文可以发送。\n第二段没有删节。"
	const last = "应当保留这个条件。"
	const id = "file-must-not-send"
	for _, kind := range []string{"chapter", "shorter"} {
		t.Run(kind, func(t *testing.T) {
			c := mock(t, func(w http.ResponseWriter, r *http.Request) {
				data, _ := io.ReadAll(r.Body)
				var req struct {
					Messages []message
					Stream   bool
					Options  struct {
						Usage bool `json:"include_usage"`
					} `json:"stream_options"`
				}
				if json.Unmarshal(data, &req) != nil || len(req.Messages) != 2 || !req.Stream || !req.Options.Usage || strings.Contains(string(data), id) || strings.Contains(string(data), "file_id") {
					t.Error("unexpected file or stream")
					return
				}
				var body struct {
					Question, Chapter string
					History, Memory   []Exchange
				}
				if json.Unmarshal([]byte(req.Messages[1].Content), &body) != nil || body.Question != "当前问题" || len(body.Memory) != 0 {
					t.Error("unexpected context")
					return
				}
				if kind == "chapter" {
					if body.Chapter != chapter || len(body.History) != 0 {
						t.Error("chapter received other turns or was truncated")
					}
				} else if len(body.History) != 1 || body.History[0].Answer != last || body.Chapter != "" {
					t.Error("expected last full exchange only")
				}
				w.Header().Set("Content-Type", "Text/Event-Stream; charset=UTF-8")
				io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"回答"}}]}`+"\n\ndata: "+`{"choices":[],"usage":{"prompt_tokens":44,"prompt_cache_hit_tokens":9,"completion_tokens":5,"total_tokens":49}}`+"\n\ndata: [DONE]\n\n")
			})
			b := &BookFile{client: c, id: id}
			h := append(memoryHistory(), Exchange{Mode: Ask, Question: "上轮问题", Answer: last})
			p, err := b.Prepare("当前问题", h, "off")
			if err != nil {
				t.Fatal(err)
			}
			original := p.Preview()
			var next *Prepared
			if kind == "chapter" {
				next, err = p.WithBookChapter(chapter)
				if err != nil || len(next.Preview().Sources) != 1 || next.Preview().Sources[0].Text != chapter {
					t.Fatal("snapshot", err)
				}
			} else {
				var ok bool
				next, ok = p.ShortenLast()
				if !ok {
					t.Fatal("shorten")
				}
			}
			if !slices.Equal(p.Preview().History, original.History) || len(original.Memory) == 0 || len(p.Preview().Sources) != 0 || next.Preview().Requests != 1 {
				t.Fatal("changed original or extra request")
			}
			if _, err := next.WithBookChapter(chapter); err == nil {
				t.Fatal("switched context twice")
			}
			if _, ok := next.ShortenLast(); ok {
				t.Fatal("shortened twice")
			}
			if _, err := next.WithKey("other-account"); !errors.Is(err, ErrBookUnavailable) {
				t.Fatal("changed key")
			}
			var stream strings.Builder
			a, err := next.Send(t.Context(), func(s string) { stream.WriteString(s) })
			if err != nil || a.Text != "回答" || stream.String() != a.Text || a.Usage.Input != 44 || a.Usage.Cached != 9 || a.Usage.Total != 49 || len(a.Context) != 0 {
				t.Fatal("invalid reply", a, err)
			}
			wire, _ := json.Marshal(a)
			if strings.Contains(string(wire), "tokens") {
				t.Fatal("usage persisted")
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := next.Send(ctx, nil); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			b.closed = true
			if _, err := next.Send(t.Context(), nil); !errors.Is(err, ErrBookUnavailable) {
				t.Fatal("stale handle", err)
			}
		})
	}
}

func TestBookChapterRejectsInvalidScopeAndContent(t *testing.T) {
	c := mock(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected send") })
	b := &BookFile{client: c, id: "test"}
	p, _ := b.Prepare("问题", nil, "")
	for _, text := range []string{"", " \t ", "\xff", strings.Repeat("a", (MaxText+1)*MaxParts+1)} {
		if _, err := p.WithBookChapter(text); err != ErrInput {
			t.Fatal("invalid content accepted")
		}
	}
	plain, _ := c.PrepareChat("问题", nil)
	if _, err := plain.WithBookChapter("正文"); err != ErrInput {
		t.Fatal("ordinary chat opened a book")
	}
}

func TestReviewKeepsOneCompleteExchangeAndBook(t *testing.T) {
	c := mock(t, func(http.ResponseWriter, *http.Request) { t.Fatal("unexpected network") })
	b := &BookFile{client: c, id: "ref-book-local"}
	h := []Exchange{{Mode: Ask, Question: "旧问题", Answer: "旧结论"}, {Mode: Ask, Question: "本轮问题", Answer: "需核对的上次说法"}}
	p, err := b.Prepare("请核实", h, "off")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.ReviewLast(h[0]); err == nil {
		t.Fatal("accepted another exchange")
	}
	q, err := p.ReviewLast(h[1])
	if err != nil {
		t.Fatal(err)
	}
	body, err := b.payload(q, true)
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	if strings.Contains(s, "旧结论") || strings.Count(s, "需核对的上次说法") != 1 || strings.Count(s, b.id) != 1 || !strings.Contains(s, bookReviewInstruction) || !slices.Equal(p.Preview().History, h) {
		t.Fatal("lost book or leaked context")
	}
	if _, ok := q.ShortenLast(); ok {
		t.Fatal("stripped book from review")
	}
	if _, err = q.WithBookChapter("正文"); err == nil {
		t.Fatal("mixed chapter and review")
	}
	ch, _ := p.WithBookChapter("原文")
	if _, err = ch.ReviewLast(h[1]); err == nil {
		t.Fatal("chapter review")
	}
	plain, _ := c.PrepareChat("请核实", h)
	if _, err = plain.ReviewLast(h[1]); err == nil {
		t.Fatal("chat acquired a book")
	}
	h[1].Answer = strings.Repeat("长", MaxHistory+1)
	p, err = b.Prepare("请核实", h, "off")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.ReviewLast(h[1]); err == nil {
		t.Fatal("reviewing truncated text")
	}
}
