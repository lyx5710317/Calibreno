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
		history = append(history, Exchange{Translate, "问", a})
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
		if n < 3 && (strings.Contains(system, "[1]") || !strings.Contains(system, "留待合并")) {
			t.Error("partial source received final-answer instructions")
		}
		if n == 3 && (!strings.Contains(system, "[1]") || !strings.Contains(system, "整章仍无依据")) {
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
