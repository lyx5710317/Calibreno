package readingtext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAnswerQuotesPreservesOffsets(t *testing.T) {
	const first = "回答 📙 “风从东边吹过来”"
	const second = first + "。重复「风 从东边吹过来」，随后『书页翻到第七页』"
	const third = second + "\n第四段写着‘几只小船靠岸了’"
	const last = third + "，还有 \"another  phrase\""
	got := AnswerQuotes(last + "。未闭合的“文字不应计入")
	want := []Quote{
		{"风从东边吹过来", len(first)},
		{"书页翻到第七页", len(second)},
		{"几只小船靠岸了", len(third)},
		{"another  phrase", len(last)},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("candidate offsets %v, want %v", got, want)
	}
}

func TestQuoteKeyPreservesPunctuationAndCase(t *testing.T) {
	got := AnswerQuotes("“第一\u3000段：HeLLo”「第一段：He\uFEFFLLo」「第一段：hello」「第一段，HeLLo」")
	if len(got) != 3 || got[0].Key() != "第一段：HeLLo" || got[1].Key() != "第一段：hello" || got[2].Key() != "第一段，HeLLo" {
		t.Fatal(got)
	}
}

func TestAnswerQuotesSkipsMarkupAndShortFragments(t *testing.T) {
	const quote = "“字数足够的原句”"
	for _, s := range []string{
		"[1] 《字数足够的书名》", "“第一章”", "“     ”", "“a   b   c”", "“。。。。。。。”",
		"“断成两行的\n句子”", "“**加粗的引文**”", "“不应添加链接[3]”",
		"\\" + quote, "`" + quote + "`", "``" + quote + "``", "`code\n" + quote + "\n`",
		"```txt\n" + quote + "\n```", "~~~\n" + quote,
		"[" + quote + "](#target)", "[文字](url \"" + quote + "\")", "[1]: url " + quote,
		"<span title=\"" + quote + "\">", "https://example.org/" + quote,
		"“" + strings.Repeat("𠀀", 121) + "”", "“字数足够的\x00原句”", "“字数足够的\xff原句”",
	} {
		if got := AnswerQuotes(s); len(got) != 0 {
			t.Fatalf("unexpected candidates %v for %q", got, s)
		}
	}
	long := strings.Repeat("𠀀", 120)
	answer := "“" + long + "”"
	for i := range 12 {
		answer += fmt.Sprintf("「第%d句正文段落」", i)
	}
	if got := AnswerQuotes(answer); len(got) != 8 || got[0].Text != long || got[7].Text != "第6句正文段落" {
		t.Fatal(got)
	}
}

func TestMatchQuotesOnlyBindsExactCandidates(t *testing.T) {
	quotes := AnswerQuotes("正文之外“无对应的文字呀”还有“风从东边吹过来”。")
	const point = "epubcfi(/6/4[sec^,一]!/4/2[文^]本]/2/1:3)"
	const span = "epubcfi(/6/4[sec^,一]!/4/2[文^]本],/2/1:3,/4/1:30)"
	var id string
	eval := func(_ context.Context, script string) (any, error) {
		const prefix = "globalThis.calibrenoReader?.matchQuotes("
		call, ok := strings.CutPrefix(script, prefix)
		rawID, terms, hasArgs := strings.Cut(call, ",")
		var current string
		if !ok || !hasArgs || json.Unmarshal([]byte(rawID), &current) != nil || current == "" || id == current ||
			terms != `["无对应的文字呀","风从东边吹过来"])` {
			t.Fatal("unexpected WebView arguments", script)
		}
		id = current
		return `[{"index":1,"text":"风从东边吹过来","locator":"` + point + `","range":"` + span + `"}]`, nil
	}
	for range 2 {
		got, err := MatchQuotes(t.Context(), eval, quotes)
		if err != nil || len(got) != 1 || got[1] != (Fragment{Text: quotes[1].Text, Locator: point, Range: span}) {
			t.Fatal(got, err)
		}
	}
	got, err := MatchQuotes(t.Context(), func(context.Context, string) (any, error) { return "[]", nil }, quotes)
	if err != nil || len(got) != 0 {
		t.Fatal("empty search failed", got, err)
	}
}

func TestMatchQuotesRejectsInvalidInputs(t *testing.T) {
	eval := func(context.Context, string) (any, error) { t.Fatal("invalid terms reached reader"); return nil, nil }
	good := Quote{Text: "风从东边吹过来"}
	var tooMany []Quote
	for i := range 9 {
		tooMany = append(tooMany, Quote{Text: fmt.Sprintf("第%d句正文段落", i)})
	}
	for _, terms := range [][]Quote{
		nil, tooMany, {good, good}, {good, {Text: "风 从东边吹过来"}}, {{Text: "太短"}}, {{Text: strings.Repeat("x", 121)}},
	} {
		if _, err := MatchQuotes(t.Context(), eval, terms); !errors.Is(err, ErrNoText) {
			t.Fatal(terms, err)
		}
	}
	if _, err := MatchQuotes(t.Context(), nil, []Quote{good}); !errors.Is(err, ErrNoText) {
		t.Fatal(err)
	}
}

func TestMatchQuotesRejectsUntrustedResult(t *testing.T) {
	const item = `{"index":0,"text":"风从东边吹过来","locator":"epubcfi(/6/2!/4/1:3)","range":"epubcfi(/6/2!/4,/1:3,/1:10)"}`
	const ok = "[" + item + "]"
	terms := AnswerQuotes("“风从东边吹过来”“另外一段话原文”")
	other := strings.NewReplacer("风从东边吹过来", terms[1].Text, "index\":0", "index\":1").Replace(item)
	for i, value := range []any{
		true, nil, "null", "{}", "[", "[null]", ok + "[]", strings.Repeat(" ", maxResponse) + ok,
		"[" + item + "," + item + "]", "[" + item + "," + other + "]",
		strings.Replace(ok, `"index":0,`, "", 1), strings.Replace(ok, ":0,", ":null,", 1),
		strings.Replace(ok, ":0,", ":-1,", 1), strings.Replace(ok, ":0,", ":2,", 1),
		strings.Replace(ok, ":0,", `:0,"chapter":"forged",`, 1), strings.Replace(ok, "风", "雪", 1),
		strings.Replace(ok, "epubcfi(", "file://", 1), strings.Replace(ok, "/6/2!", "/6/4!", 1),
		strings.Replace(ok, ":3)", ":2)", 1), strings.Replace(ok, ":10)", ":3)", 1),
		strings.Replace(ok, ":10)", ":1)", 1), strings.Replace(ok, ",/1:3,/1:10", "", 1),
	} {
		got, err := MatchQuotes(t.Context(), func(context.Context, string) (any, error) { return value, nil }, terms)
		if !errors.Is(err, ErrNoText) || got != nil {
			t.Fatalf("malformed response %d accepted: %v, %v", i, got, err)
		}
	}
}

func TestMatchQuotesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := make(chan string, 1)
	unblock := make(chan struct{})
	defer close(unblock)
	var id string
	eval := func(c context.Context, script string) (any, error) {
		if strings.Contains(script, ".cancelQuotes(") {
			_, bounded := c.Deadline()
			if bounded && c.Err() == nil {
				stopped <- script
			}
			<-unblock
			return nil, nil
		}
		id, _, _ = strings.Cut(strings.TrimPrefix(script, "globalThis.calibrenoReader?.matchQuotes("), ",")
		cancel()
		return "[]", nil
	}
	if got, err := MatchQuotes(ctx, eval, AnswerQuotes("“风从东边吹过来”")); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("late result", got, err)
	}
	select {
	case script := <-stopped:
		if script != "globalThis.calibrenoReader?.cancelQuotes("+id+")" {
			t.Fatal(script)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("renderer not cancelled")
	}
}
