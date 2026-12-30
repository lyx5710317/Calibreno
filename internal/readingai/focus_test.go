package readingai

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFocusFollowUpWireAndLocalContext(t *testing.T) {
	src := Fragment{
		Locator: "epubcfi(/6/2)", Range: "epubcfi(/6/2!/4,/2:0,/2:6)", Chapter: "私有章名",
		Text: "开头标记。" + strings.Repeat("甲𠀀乙。", 750) + "暮色苍茫，群鸟归巢。" + strings.Repeat("🦉飞走。", 750) + "结尾标记。",
	}
	history := []Exchange{{Mode: Ask, Question: "写了什么？", Answer: "晚景。"}}
	var preview Preview
	c := mock(t, func(w http.ResponseWriter, r *http.Request) {
		var wire struct{ Messages []message }
		if json.NewDecoder(r.Body).Decode(&wire) != nil || len(wire.Messages) != 2 {
			t.Error("malformed request")
			return
		}
		var v Preview
		body := wire.Messages[1].Content
		if json.Unmarshal([]byte(body), &v) != nil || !slices.Equal(v.Sources, preview.Sources) ||
			!slices.Equal(v.History, history) || v.Question != preview.Question || v.Mode != Ask {
			t.Error("wire content differs from preview")
		}
		if !strings.Contains(wire.Messages[0].Content, "节选") || strings.Contains(body, "开头标记") ||
			strings.Contains(body, "结尾标记") || strings.Contains(body, "epubcfi") || strings.Contains(body, src.Chapter) {
			t.Error("undisclosed excerpt or location sent")
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"黄昏 [1]"}}]}`)
	})
	p, err := c.PrepareTurn(Ask, "「暮色苍茫」和“群鸟归巢”各是什么意思？", []Fragment{src}, history)
	if err != nil {
		t.Fatal(err)
	}
	q, ok := p.FocusFollowUp()
	if !ok || q == p {
		t.Fatal("not focused")
	}
	preview = q.Preview()
	part := preview.Sources[0]
	size := utf8.RuneCountInString(part.Text)
	if size < 1200 || size > 1800 || size*3 >= utf8.RuneCountInString(src.Text) ||
		part.ID != 1 || !strings.Contains(src.Text, part.Text) || !strings.Contains(part.Text, "暮色苍茫，群鸟归巢。") ||
		!strings.HasPrefix(part.Text, "甲") || !strings.HasSuffix(part.Text, "。") {
		t.Fatal("bad local window", size)
	}
	again, ok := q.FocusFollowUp()
	if ok || again != q || p.Preview().Sources[0].Text != src.Text || p.system == q.system {
		t.Fatal("request mutation")
	}
	signed, err := q.WithKey("confirmed")
	if err != nil {
		t.Fatal(err)
	}
	a, err := signed.Send(t.Context(), nil)
	if err != nil || len(a.Context) != 1 || a.Context[0] != src || len(a.References) != 1 ||
		!a.References[0].Valid || a.References[0].Locator != src.Locator {
		t.Fatal("original context lost", err)
	}
}

func TestFocusFollowUpAnchors(t *testing.T) {
	c := mock(t, func(http.ResponseWriter, *http.Request) { t.Error("preview contacted provider") })
	history := []Exchange{{Mode: Ask, Question: "?", Answer: "上文"}}
	text := "初见🌧" + strings.Repeat("江", 3000) + "don't stop" + strings.Repeat("云", 3000) + "余晖𠀀"
	for _, question := range []string{"说说‘初见🌧’的含义。", "这里的'初见🌧'呢？", "解释『余晖𠀀』", "What's meant by \"don't stop\"?", "Why ‘don’t stop’?"} {
		t.Run(question, func(t *testing.T) {
			p, err := c.PrepareTurn(Ask, question, []Fragment{{Text: text, Locator: "loc"}}, history)
			if err != nil {
				t.Fatal(err)
			}
			f, ok := p.FocusFollowUp()
			if question == "Why ‘don’t stop’?" {
				if ok {
					t.Fatal("curly and straight apostrophes differ")
				}
				return
			}
			if !ok || !strings.Contains(text, f.view.Sources[0].Text) || utf8.RuneCountInString(f.view.Sources[0].Text) != 1500 {
				t.Fatal("unexpected excerpt")
			}
		})
	}
}

func TestFocusFollowUpKeepsBroaderOrAmbiguousQuestions(t *testing.T) {
	c := mock(t, func(http.ResponseWriter, *http.Request) { t.Error("preview contacted provider") })
	const local = "解释“回声”。"
	src := Fragment{Text: "出发。" + strings.Repeat("小雨。", 1500) + "回声。山山山", Locator: "local"}
	h := []Exchange{{Mode: Ask, Question: "?", Answer: "!"}}
	unchanged := func(p *Prepared, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if f, ok := p.FocusFollowUp(); ok || f != p {
			t.Error("unexpected focus", p.view.Question)
		}
	}
	for _, q := range []string{"继续讲。", "“小雨”", "“山山”", "“回声”和「不存在」", "“回声”和“出发”", "“回声”及「", "“回声”或“ ”", "“回声”或‘重复”", "请结合全文分析“回声”", "总结“回声”这一段", "翻譯「回声」", "Explain \"回声\" throughout the book.", "Summarize \"回声\"", "Translate \"回声\"."} {
		unchanged(c.PrepareTurn(Ask, q, []Fragment{src}, h))
	}
	unchanged(c.PrepareChat(local, h))
	unchanged(c.PrepareTurn(Ask, local, []Fragment{src}, nil))
	unchanged(c.PrepareTurn(Translate, local, []Fragment{src}, h))
	unchanged(c.PrepareTurn(Ask, local, []Fragment{src, {Text: "旁白", Locator: "local2"}}, h))
	unchanged(c.PrepareTurn(Ask, local, []Fragment{{Text: "回声", Locator: "local"}}, h))
	edited := src
	edited.Quote = "未改内容"
	unchanged(c.PrepareTurn(Ask, local, []Fragment{edited}, h))
	src.Section = 2
	src.Range = "epubcfi(/6/4)"
	src.Locator = "epubcfi(/6/4)"
	unchanged(c.PrepareTurn(Ask, local, []Fragment{src}, h))
	search, err := c.PrepareEvidence(ReadSoFar, Ask, local, []Fragment{src})
	if err != nil {
		t.Fatal(err)
	}
	unchanged(search.WithHistory(h))
}
