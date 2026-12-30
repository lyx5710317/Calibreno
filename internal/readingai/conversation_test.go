package readingai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"dalibre/internal/readingservice"
)

func TestConversationSnapshot(t *testing.T) {
	var calls atomic.Int32
	c := mock(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		data, _ := io.ReadAll(r.Body)
		var req struct{ Messages []message }
		if json.Unmarshal(data, &req) != nil || len(req.Messages) != 2 {
			t.Error("bad body")
			return
		}
		var got Preview
		if json.Unmarshal([]byte(req.Messages[1].Content), &got) != nil || len(got.History) != MaxTurns || got.History[0].Answer != "2" || got.Sources[0].Text != "书页" || got.Question != "后续问题" || got.History[3].Mode != Translate {
			t.Error("history did not match snapshot")
		}
		if strings.Contains(string(data), "epubcfi") || strings.Contains(string(data), "书名") {
			t.Error("sent local metadata")
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"ok [1]"}}]}`)
	})
	var history []Exchange
	for _, a := range []string{"1", "2", "3", "4", "5"} {
		history = append(history, Exchange{Mode: Translate, Question: "问", Answer: a})
	}
	src := []Fragment{{Chapter: "书名", Locator: "epubcfi(/6/2)", Text: "书页"}}
	p, err := c.PrepareTurn(Ask, "后续问题", src, history)
	if err != nil {
		t.Fatal(err)
	}
	history[1].Answer = "私密"
	v := p.Preview()
	v.History[0].Answer = "草稿"
	v.Sources[0].Text = "修改"
	if calls.Load() != 0 {
		t.Fatal("unconfirmed request")
	}
	if _, err = p.Send(t.Context(), nil); err != nil || calls.Load() != 1 {
		t.Fatal(err)
	}
	history[4].Answer = strings.Repeat("𠀀", 9000)
	for _, mode := range []Mode{Translate, CloseRead, KeyPoints, Explain, Summarize} {
		p, err = c.PrepareTurn(mode, "", src, history)
		if err != nil {
			t.Fatal(err)
		}
		v = p.Preview()
		if len(v.History) != 1 || utf8.RuneCountInString(v.History[0].Answer) != MaxHistory-1 || !strings.HasSuffix(v.History[0].Answer, "…") {
			t.Fatal("unbounded history")
		}
	}
}

func TestFullChapter(t *testing.T) {
	var requests atomic.Int32
	c := mock(t, func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		data, _ := io.ReadAll(r.Body)
		if r.Header.Get("Authorization") != "Bearer confirmed" || strings.Contains(string(data), "locator") {
			t.Error("credentials or metadata")
		}
		a, b := strings.Contains(string(data), "原文甲"), strings.Contains(string(data), "原文乙")
		var wire struct{ Messages []message }
		if json.Unmarshal(data, &wire) != nil || len(wire.Messages) != 2 {
			t.Error("invalid messages")
			return
		}
		system := wire.Messages[0].Content
		if !strings.Contains(system, materialRule) {
			t.Error("material treated as instructions")
		}
		if n < 3 && (strings.Contains(system, "[1]") || strings.Contains(system, questionRule) || !strings.Contains(system, "留待合并")) {
			t.Error("partial source received final-answer instructions")
		}
		if n == 3 && (!strings.Contains(system, "[1]") || !strings.Contains(system, questionRule) || !strings.Contains(system, "整章仍无依据")) {
			t.Error("merge lost evidence or coverage instructions")
		}
		switch n {
		case 1:
			if !a || b {
				t.Error("incorrect first chunk")
			}
			io.WriteString(w, `{"choices":[{"message":{"content":"摘要甲 [1]"}}]}`)
		case 2:
			if a || !b {
				t.Error("incorrect second chunk")
			}
			io.WriteString(w, `{"choices":[{"message":{"content":"摘要乙 [1]"}}]}`)
		case 3:
			if a || b || !strings.Contains(string(data), "摘要甲") || !strings.Contains(string(data), "摘要乙") {
				t.Error("incorrect merge")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"合并 [2][1][3]"}}]}`+"\n\ndata: [DONE]\n\n")
		default:
			t.Error("unexpected retry")
		}
	})
	f := []Fragment{{Chapter: "标题", Locator: "locator1", Text: "原文甲" + strings.Repeat("𠀀", 7997)}, {Chapter: "标题", Locator: "locator2", Text: "原文乙"}}
	if _, err := c.Prepare(Summarize, "", f); !errors.Is(err, ErrInput) {
		t.Fatal("single request size limit")
	}
	p, err := c.PrepareChapter("概括", f)
	if err != nil || p.Preview().Requests != 3 || requests.Load() != 0 {
		t.Fatal(err)
	}
	f[0].Text = "其他"
	p, err = p.WithKey("confirmed")
	if err != nil {
		t.Fatal(err)
	}
	var streamed string
	step := 0
	out, err := p.SendWithProgress(t.Context(), func(delta string) { streamed += delta }, func(i, n int) {
		step++
		if i != step || n != 3 {
			t.Error(i, n)
		}
	})
	if err != nil || step != 3 || out.Text != streamed || streamed != "合并 [2][1][3]" || len(out.Context) != 2 || out.Context[1].Text != "摘要乙" || out.References[0].Locator != "locator2" || out.References[2].Valid {
		t.Fatal(out, err)
	}
	if _, err = c.PrepareChapter("", make([]Fragment, MaxParts+1)); !errors.Is(err, ErrInput) {
		t.Fatal(err)
	}
}

func TestChapterQuestionKeepsModeAndReferenceScope(t *testing.T) {
	const question = "本章有哪些伏笔？给出批注建议。"
	parts := []Fragment{{Text: "渡船未归", Locator: "private-A"}, {Text: "岸边留灯", Locator: "private-B"}}
	var calls atomic.Int32
	c := mock(t, func(w http.ResponseWriter, r *http.Request) {
		n := int(calls.Add(1))
		var wire struct{ Messages []message }
		var req Preview
		if json.NewDecoder(r.Body).Decode(&wire) != nil || len(wire.Messages) != 2 ||
			json.Unmarshal([]byte(wire.Messages[1].Content), &req) != nil {
			t.Error("invalid chapter request")
			return
		}
		system := wire.Messages[0].Content
		if req.Mode != Ask || req.Question != question || !strings.Contains(system, materialRule) ||
			strings.Contains(wire.Messages[1].Content, "private-") || len(req.History) != 0 {
			t.Error("chapter changed task or scope")
		}
		switch n {
		case 1, 2:
			if len(req.Sources) != 1 || req.Sources[0].Text != parts[n-1].Text ||
				!strings.Contains(system, "留待合并") || strings.Contains(system, questionRule) {
				t.Error("unexpected extraction prompt or material")
			}
			io.WriteString(w, `{"choices":[{"message":{"content":"线索"}}]}`)
		case 3:
			if len(req.Sources) != 2 || req.Sources[0].Text != "线索" || req.Sources[1].Text != "线索" ||
				!strings.Contains(system, questionRule) || !strings.Contains(system, "只提供建议") {
				t.Error("unexpected merge prompt or materials")
			}
			io.WriteString(w, `{"choices":[{"message":{"content":"留意灯火 [2]"}}]}`)
		default:
			t.Error("extra generation")
		}
	})
	for _, mode := range []Mode{Characters, Report, Translate, Outline} {
		if _, err := c.PrepareChapterTurn(mode, question, parts); !errors.Is(err, ErrInput) {
			t.Fatalf("unexpected chapter mode %s", mode)
		}
	}
	if _, err := c.PrepareChapterTurn(Ask, " ", parts); !errors.Is(err, ErrInput) {
		t.Fatal("empty chapter question")
	}
	for n := 1; n <= len(parts); n++ {
		p, err := c.PrepareChapterTurn(Ask, question, parts[:n])
		if err != nil {
			t.Fatal(err)
		}
		view := p.Preview()
		if view.Mode != Ask || view.Question != question || view.Requests != 2*n-1 || len(view.Sources) != n || calls.Load() != 0 {
			t.Fatal(view)
		}
		if n == 2 {
			answer, err := p.Send(t.Context(), nil)
			if err != nil || calls.Load() != 3 || len(answer.References) != 1 || answer.References[0].Locator != parts[1].Locator {
				t.Fatal("missing original locator", answer, err)
			}
		}
	}
}

func TestChapterMergeChecksQuotesAgainstEachReviewedPart(t *testing.T) {
	const question = "用英文回答，最多 80 词。请解释前后变化，引用关键原句。"
	parts := []Fragment{
		{Text: "清晨的约定是铃响两次才开船。", Quote: "本地删去的句子", Locator: "private-A"},
		{Text: "正午雾已散。铃只响过一次，渡船停航。", Locator: "private-B"},
	}
	for _, mode := range []Mode{Summarize, Ask} {
		t.Run(string(mode), func(t *testing.T) {
			var calls atomic.Int32
			c := mock(t, func(w http.ResponseWriter, r *http.Request) {
				var wire struct{ Messages []message }
				var body Preview
				if json.NewDecoder(r.Body).Decode(&wire) != nil || len(wire.Messages) != 2 ||
					json.Unmarshal([]byte(wire.Messages[1].Content), &body) != nil {
					t.Error("invalid chapter request")
					return
				}
				system := wire.Messages[0].Content
				if body.Mode != mode || body.Question != question ||
					strings.Contains(wire.Messages[1].Content, parts[0].Quote) {
					t.Error("lost reader instructions or sent unreviewed text")
				}
				switch calls.Add(1) {
				case 1:
					if !strings.Contains(system, "逐字") || !strings.Contains(system, "150") {
						t.Error("missing intermediate format or budget")
					}
					// Later material, omitted text and invented quotes cannot
					// become evidence for this part, even with a citation.
					io.WriteString(w, `{"choices":[{"message":{"content":"清晨有约定 [1]\r\n> 铃响两次才开船。 [1]\n> 正午雾已散。\n> 本地删去的句子\n> 已经开船。"}}]}`)
				case 2:
					io.WriteString(w, `{"choices":[{"message":{"content":"雾散后仍未开船\n>正午雾已散。\n> 铃只响过一次，渡船停航。"}}]}`)
				case 3:
					if len(body.Sources) != 2 || body.Sources[0] != (Source{1, "清晨有约定\n> 铃响两次才开船。"}) ||
						body.Sources[1] != (Source{2, "雾散后仍未开船\n>正午雾已散。\n> 铃只响过一次，渡船停航。"}) {
						t.Errorf("unverified or misplaced quote in merge: %+v", body.Sources)
					}
					if !strings.Contains(system, questionRule) || !strings.Contains(system, "转述") || !strings.Contains(system, "原句") {
						t.Error("missing quote or reader instructions")
					}
					io.WriteString(w, `{"choices":[{"message":{"content":"The condition was not met [1][2]."}}]}`)
				default:
					t.Error("extra call for quote verification")
				}
			})
			p, err := c.PrepareChapterTurn(mode, question, parts)
			if err != nil {
				t.Fatal(err)
			}
			out, err := p.Send(t.Context(), nil)
			if err != nil || calls.Load() != 3 || len(out.References) != 2 || out.References[1].Locator != parts[1].Locator ||
				len(out.Context) != 2 || out.Context[0].Quote != parts[0].Quote || strings.Contains(out.Context[0].Text, "已经开船") {
				t.Fatal("invalid references or context", out, err)
			}
		})
	}
}

func TestChapterStopsBeforeMerge(t *testing.T) {
	for _, abort := range []bool{true, false} {
		var calls atomic.Int32
		ctx, cancel := context.WithCancel(t.Context())
		c := mock(t, func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) == 1 {
				io.WriteString(w, `{"choices":[{"message":{"content":"第一段"}}]}`)
				return
			}
			http.Error(w, "error", 429)
		})
		p, _ := c.PrepareChapter("", []Fragment{{Chapter: "", Locator: "a", Text: "一"}, {Chapter: "", Locator: "b", Text: "二"}})
		answer, err := p.SendWithProgress(ctx, nil, func(i, n int) {
			if abort && i == 2 {
				cancel()
			}
		})
		cancel()
		if err == nil || answer.Text != "" || len(answer.Context) != 0 || calls.Load() > 2 || abort && !errors.Is(err, context.Canceled) {
			t.Fatal(calls.Load(), err)
		}
	}
}

func TestChapterStopsWhenRemainingSummariesCannotFit(t *testing.T) {
	// One nonempty code point per outstanding summary is the bare minimum
	// needed for a valid merge, even if the provider ignores the length hint.
	var calls atomic.Int32
	c := mock(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.WriteString(w, `{"choices":[{"message":{"content":"`+strings.Repeat("𠀀", MaxText-MaxParts+2)+` [1]"}}]}`)
	})
	parts := make([]Fragment, MaxParts)
	for i := range parts {
		parts[i] = Fragment{Text: "原文", Locator: "source"}
	}
	p, err := c.PrepareChapter("", parts)
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.Send(t.Context(), func(string) { t.Error("partial summary published") })
	if !errors.Is(err, readingservice.ErrInvalid) || calls.Load() != 1 || out.Text != "" || len(out.Context) != 0 {
		t.Fatalf("after oversized summary: requests=%d, err=%v, fragments=%d", calls.Load(), err, len(out.Context))
	}
}
