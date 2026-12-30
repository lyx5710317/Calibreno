package readingai

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"dalibre/internal/readingservice"
)

func TestShortenLastOnlySendsOneExchange(t *testing.T) {
	sources := []Fragment{
		{Text: "第一份原文", Section: 1, Locator: "epubcfi(/6/2)", Range: "epubcfi(/6/2!/4,/2:0,/2:1)"},
		{Text: "第二份原文", Section: 2, Locator: "epubcfi(/6/4)", Range: "epubcfi(/6/4!/4,/2:0,/2:1)"},
	}
	last := Exchange{Mode: Ask, Question: "结果呢？", Answer: "两盏灯都亮了，闸门仍未打开。[2]"}
	history := []Exchange{
		{Mode: Ask, Question: "旧提问", Answer: "旧回答"},
		{Mode: Ask, Question: "旧提问二", Answer: "旧回答二"},
		{Mode: Ask, Question: "旧提问三", Answer: "旧回答三"},
		{Mode: Ask, Question: "旧提问四", Answer: "旧回答四"},
		last,
	}
	for _, scope := range []Scope{Digest, ReadSoFar} {
		t.Run(string(scope), func(t *testing.T) {
			const prompt = "简短一点"
			c := mock(t, func(w http.ResponseWriter, r *http.Request) {
				var wire struct{ Messages []message }
				if json.NewDecoder(r.Body).Decode(&wire) != nil || len(wire.Messages) != 2 {
					t.Error("incorrect request shape")
					return
				}
				system, body := wire.Messages[0].Content, wire.Messages[1].Content
				var sent Preview
				if json.Unmarshal([]byte(body), &sent) != nil || sent.Question != prompt || sent.Mode != Ask || !slices.Equal(sent.History, []Exchange{last}) {
					t.Error("changed question or history")
				}
				for _, excluded := range []string{"原文", "分段摘要", "旧提问", "旧回答", "sources", "memory", "epubcfi"} {
					if strings.Contains(body, excluded) {
						t.Error("unexpected context in payload", excluded)
					}
				}
				if !strings.Contains(system, "[2]") || strings.Contains(system, "[1]") || strings.Contains(system, "不沿用旧编号") ||
					!strings.Contains(system, "本轮没有附带原文") || strings.Contains(system, last.Answer) {
					t.Error("incorrect citation instructions", system)
				}
				io.WriteString(w, `{"choices":[{"message":{"content":"未开闸 [2]"}}]}`)
			})
			var p *Prepared
			var err error
			if scope == ReadSoFar {
				p, err = c.PrepareEvidence(scope, Ask, prompt, sources)
				if err == nil {
					p, err = p.WithHistory(history)
				}
			} else {
				parts := slices.Clone(sources)
				for i := range parts {
					parts[i].Section, parts[i].Quote = 0, parts[i].Text
					parts[i].Text = "分段摘要"
				}
				p, err = c.PrepareTurn(Ask, prompt, parts, history)
			}
			if err != nil {
				t.Fatal(err)
			}
			before := p.Preview()
			q, ok := p.ShortenLast()
			if !ok || p == q {
				t.Fatal("no shortening")
			}
			v := q.Preview()
			if len(v.Sources) != 0 || len(v.Memory) != 0 || !slices.Equal(v.History, []Exchange{last}) || v.Question != prompt || v.Requests != 1 ||
				len(before.Memory) == 0 || len(before.Sources) != 2 || len(before.History) <= 1 || !slices.Equal(before.Sources, p.Preview().Sources) ||
				!slices.Equal(before.Memory, p.Preview().Memory) || !slices.Equal(before.History, p.Preview().History) {
				t.Fatal("wrong preview or mutated original request")
			}
			v.History[0].Answer = "篡改"
			if again, ok := q.ShortenLast(); ok || again != q {
				t.Fatal("source-free request shortened twice")
			}
			signed, err := q.WithKey("confirmed")
			if err != nil {
				t.Fatal(err)
			}
			a, err := signed.Send(t.Context(), nil)
			if err != nil || len(a.References) != 1 || !a.References[0].Valid || a.References[0].Locator != sources[1].Locator ||
				!slices.Equal(a.Context, p.locations) {
				t.Fatal("lost local source map", err)
			}
		})
	}
}

func TestShortenLastValidatesReturnedReferences(t *testing.T) {
	sources := []Fragment{{Text: "上篇", Locator: "a"}, {Text: "下篇", Locator: "b"}}
	for _, tc := range []struct {
		name, previous, reply string
		stream, valid         bool
	}{
		{"in-range but new", "原答 [1]", "简答 [1][2]", true, false},
		{"uncited", "原答", "简答 [1]", false, false},
		{"invalid in previous", "原答 [9]", "简答 [9]", false, false},
		{"reused", "原答 [1][2]", "简答 [2]", true, true},
		{"no citations", "原答", "简答", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := mock(t, func(w http.ResponseWriter, _ *http.Request) {
				if tc.stream {
					w.Header().Set("Content-Type", "text/event-stream")
					cut := strings.LastIndex(tc.reply, "[") + 1
					for _, s := range []string{tc.reply[:cut], tc.reply[cut:]} {
						fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", s)
					}
					io.WriteString(w, "data: [DONE]\n\n")
					return
				}
				fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, tc.reply)
			})
			p, err := c.PrepareTurn(Ask, "简短一点", sources, []Exchange{{Mode: Ask, Question: "内容？", Answer: tc.previous}})
			if err != nil {
				t.Fatal(err)
			}
			q, ok := p.ShortenLast()
			if !ok {
				t.Fatal("no shortening")
			}
			var shown strings.Builder
			got, err := q.Send(t.Context(), func(s string) { shown.WriteString(s) })
			if tc.valid {
				if err != nil || got.Text != tc.reply || shown.String() != tc.reply || !slices.Equal(got.Context, sources) {
					t.Fatal("lost valid answer", got, err)
				}
			} else if !errors.Is(err, readingservice.ErrInvalid) || shown.Len() != 0 || got.Text != "" || len(got.References) != 0 {
				t.Fatal("unapproved citation escaped", got, shown.String(), err)
			}
			// A normal follow-up can still refer to any supplied source.
			if ordinary, err := p.Send(t.Context(), nil); err != nil || ordinary.Text != tc.reply {
				t.Fatal("changed original request", ordinary, err)
			}
		})
	}
}

func TestShortenLastBoundaries(t *testing.T) {
	c := mock(t, func(http.ResponseWriter, *http.Request) { t.Error("preview sent request") })
	const prompt = "简短一点"
	h := []Exchange{{Mode: Ask, Question: "是谁？", Answer: "无法确认 [9]"}}
	src := Fragment{Text: "原文", Locator: "epubcfi(/6/2)", Range: "epubcfi(/6/2!/4,/2:0,/2:3)", Section: 1}
	unchanged := func(p *Prepared, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if q, ok := p.ShortenLast(); ok || q != p {
			t.Fatal("unexpected source removal")
		}
	}
	unchanged(c.PrepareChat(prompt, h))
	unchanged(c.PrepareTurn(Ask, prompt, []Fragment{src}, nil))
	unchanged(c.PrepareTurn(Summarize, prompt, []Fragment{src}, h))
	unchanged(c.PrepareChapterTurn(Ask, prompt, []Fragment{src, src}))
	whole, err := c.PrepareEvidence(WholeBook, Ask, prompt, []Fragment{src})
	if err != nil {
		t.Fatal(err)
	}
	whole.view.History = h
	unchanged(whole, nil)
	p, err := c.PrepareTurn(Ask, prompt, []Fragment{src}, h)
	if err != nil {
		t.Fatal(err)
	}
	short, ok := p.ShortenLast()
	if !ok || strings.Contains(short.system, "[9]") || !strings.Contains(short.system, "不要添加引用编号") {
		t.Fatal("unverified citation encouraged")
	}
}
