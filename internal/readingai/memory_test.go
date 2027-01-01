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

func TestMemoryPrefersReaderCorrectionAndResolvesFollowUp(t *testing.T) {
	opening := Exchange{Mode: Ask, Question: "先讨论灯塔", Answer: "好。"}
	update := Exchange{Mode: Ask, Question: "更正，陆青改称蓝鹊。", Answer: "收到。"}
	older := []Exchange{
		opening,
		{Mode: Ask, Question: "更正，陆青在渡口的代号是竹桨。", Answer: "已记下。"},
		update,
		{Mode: Ask, Question: "陆青在渡口的代号是什么？", Answer: "还不确定。"},
		{Mode: Ask, Question: "更正，船期推迟了。", Answer: "陆青在渡口的代号是竹桨。"},
	}
	recent := []Exchange{
		{Mode: Ask, Question: "陆青在渡口的代号是什么？", Answer: "有两种说法。"},
		{Mode: Ask, Question: "继续", Answer: "还需要区分称呼和代号。"},
	}
	for _, question := range []string{"陆青在渡口的代号是什么？", "那他呢？", "为什么？"} {
		got := earlierMemory(question, older, recent, MaxMemory, true)
		if !slices.Equal(got, []Exchange{opening, update}) {
			t.Fatalf("lost reader's most recent relevant correction for %q: %#v", question, got)
		}
	}
	if got := earlierMemory("那他呢？", older, nil, MaxMemory, true); !slices.Equal(got, []Exchange{opening}) {
		t.Fatal("reused a subject outside the supplied recent history", got)
	}
}

func TestBookMemoryRepeatedCorrectionAcrossHistoryBoundary(t *testing.T) {
	c := mock(t, func(http.ResponseWriter, *http.Request) { t.Error("local selection made a request") })
	b := &BookFile{client: c, id: "file-local"}
	a := Exchange{Mode: Ask, Question: "更正，青柿指道具师。", Answer: "记下了。"}
	other := Exchange{Mode: Ask, Question: "更正，青柿指摄影师。", Answer: "记下了。"}
	// Move the final correction from the recent window to earlier memory.
	h := []Exchange{a, other, a}
	for i := 0; i <= MaxTurns; i++ {
		p, err := b.Prepare("青柿指谁？", h, "off")
		if err != nil {
			t.Fatal(err)
		}
		v := p.Preview()
		if !slices.Equal(v.History, h[max(0, len(h)-MaxTurns):]) {
			t.Fatal("changed recent chronology", v.History)
		}
		if i == MaxTurns && !slices.Equal(v.Memory, []Exchange{a}) {
			t.Fatal("repeated correction lost to intervening change", v.Memory)
		}
		var latest Exchange
		for _, turn := range slices.Concat(v.Memory, v.History) {
			if turn == a || turn == other {
				latest = turn
			}
		}
		if latest != a {
			t.Fatalf("after %d later turns, latest correction is %#v", i, latest)
		}
		h = append(h, Exchange{Mode: Ask, Question: fmt.Sprintf("无关问题 %d", i), Answer: "略。"})
	}
}

func TestMemoryKeepsCorrectionWholeOrOmitsStaleOpening(t *testing.T) {
	first := Exchange{Mode: Ask, Question: "青柿指摄影师。", Answer: "好。"}
	edit := Exchange{Mode: Ask, Question: "更正，青柿指道具师。", Answer: "好。"}
	size := utf8.RuneCountInString(edit.Question + edit.Answer)
	for _, left := range []int{size, size + 5, MaxMemory} {
		got := earlierMemory("青柿指谁？", []Exchange{first, edit}, nil, left, true)
		if len(got) == 0 || got[len(got)-1] != edit {
			t.Fatal("latest change cropped although it fits", left, got)
		}
	}
	if got := earlierMemory("青柿指谁？", []Exchange{first, edit}, nil, 8, true); len(got) != 0 {
		t.Fatal("sent old context without room for the correction", got)
	}
	edit.Question += strings.Repeat("补充理由。", MaxMemory/8)
	if got := earlierMemory("青柿指谁？", []Exchange{first, edit}, nil, MaxMemory, true); len(got) != 0 {
		t.Fatal("sent an obsolete opening despite a superseding long update", got)
	}
}

func TestMemoryDoesNotInvertClippedFacts(t *testing.T) {
	for _, answer := range []string{"周一并未获准开闸。", "下周三才获准开闸。", "尚未获准开闸。"} {
		h := Exchange{Mode: Ask, Question: "开闸", Answer: answer}
		if got := earlierMemory("开闸？", []Exchange{h}, nil, 8, true); len(got) != 0 {
			t.Fatal("clipping removed a time or negation", got)
		}
	}
	got := excerpt("周一并未获准开闸。周三获准开闸。", 10, memoryTerms("开闸", nil))
	if got != "…周三获准开闸。" {
		t.Fatal("expected a complete dated sentence", got)
	}
	if got := excerpt("周一未开闸。次日才开闸。", 10, nil); got != "周一未开闸。…" {
		t.Fatal("the trailing sentence was cut through its date", got)
	}
}

func TestMemoryOversizedLastTurnSkipsTruncatedDatedSentence(t *testing.T) {
	c := mock(t, func(http.ResponseWriter, *http.Request) { t.Error("selection made a request") })
	const q = "简述经过。"
	const statement = "周三并未收到复航许可。"
	padding := strings.Repeat("记", MaxHistory-utf8.RuneCountInString(q+statement)-6)
	h := []Exchange{{Mode: Ask, Question: q, Answer: "周一确实未获准开闸。" + padding + "。" + statement}}
	p, err := c.PrepareChat("复航许可", h)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Preview().History; len(got) != 1 || got[0].Answer != "…"+padding+"。"+statement {
		t.Fatal("lost the intact tail or kept the clipped negation")
	}
}

func TestMemoryIgnoresLayoutDuplicatesAndQuestionFiller(t *testing.T) {
	first := Exchange{Mode: Ask, Question: "如何称呼", Answer: "小满"}
	topic := Exchange{Mode: Ask, Question: "谁先登船", Answer: "陆青"}
	older := []Exchange{
		{Mode: Ask, Question: "东岸\n码头", Answer: "一艘 [1] 船"},
		first, topic,
		{Mode: Ask, Question: "请问，为什么？", Answer: "因为台风。"},
	}
	recent := []Exchange{{Mode: Ask, Question: "东岸  码头", Answer: "一艘\t船"}}
	got := earlierMemory("请问，陆青为什么？", older, recent, MaxMemory, true)
	if !slices.Equal(got, []Exchange{first, topic}) {
		t.Fatal("duplicate or unrelated turn displaced subject", got)
	}
}

func TestMemoryExcerptUsesDistinctMatchesAndCountsEllipses(t *testing.T) {
	const phrase = "陆青在渡口听见钟声"
	body := strings.Repeat("陆青", 100) + strings.Repeat("𠀀", 500) + phrase + strings.Repeat("风", 500)
	terms := memoryTerms("陆青在渡口为什么听见钟声？", nil)
	for _, limit := range []int{15, 80, 599} {
		got := excerpt(body, limit, terms)
		if !strings.Contains(got, phrase) || !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "…") ||
			utf8.RuneCountInString(got) != limit || !utf8.ValidString(got) {
			t.Fatalf("limit %d, wrong context: %s", limit, got)
		}
	}
}

func TestMemoryOversizedLastReplyKeepsRelevantTail(t *testing.T) {
	c := mock(t, func(http.ResponseWriter, *http.Request) { t.Error("local selection made a request") })
	const tail = "渡口暗号是蓝鹊。"
	answer := "提到渡口。" + strings.Repeat("𠀀", MaxHistory) + tail
	h := []Exchange{{Mode: Ask, Question: "说说渡口暗号的约定", Answer: answer}}
	for _, question := range []string{"渡口暗号是什么？", "继续"} {
		p, err := c.PrepareChat(question, h)
		if err != nil {
			t.Fatal(err)
		}
		v := p.Preview()
		if len(v.History) != 1 || len(v.Memory) != 0 || v.Requests != 1 || h[0].Answer != answer {
			t.Fatal("invalid history window or mutated original")
		}
		got := v.History[0]
		if !strings.HasPrefix(got.Answer, "…") || !strings.HasSuffix(got.Answer, tail) ||
			utf8.RuneCountInString(got.Question+got.Answer) != MaxHistory {
			t.Fatal("oversized last reply lost its relevant tail or exceeded shared budget")
		}
	}
	h = append(h, Exchange{Mode: Ask, Question: "继续", Answer: answer})
	p, err := c.PrepareChat("为什么？", h)
	if err != nil || len(p.view.History) != 1 || !strings.HasSuffix(p.view.History[0].Answer, tail) {
		t.Fatal("short consecutive follow-ups lost the last concrete subject", err)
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
