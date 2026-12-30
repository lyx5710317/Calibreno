package readingai

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestEvidencePromptAndPayload(t *testing.T) {
	c := mock(t, func(http.ResponseWriter, *http.Request) { t.Error("preparing a request contacted the service") })
	sources := []Fragment{{Text: "阿南", Section: 1, Locator: "epubcfi(/6/2)", Range: "epubcfi(/6/2!/4,/2:0,/2:2)"}}
	for mode, hint := range map[Mode]string{Ask: "缺口", Characters: "区分过去与现在", Outline: "对应的人、职务或事件", Report: "局限与追问"} {
		req, err := c.PrepareEvidence(ReadSoFar, mode, "依据是什么？", sources)
		if err != nil {
			t.Fatal(err)
		}
		if req.Preview().Requests != 1 || req.Preview().Mode != mode {
			t.Fatal(req.Preview())
		}
		var wire struct{ Messages []message }
		if json.Unmarshal(req.payload(false), &wire) != nil || len(wire.Messages) != 2 {
			t.Fatal("bad wire")
		}
		system, body := wire.Messages[0].Content, wire.Messages[1].Content
		if !strings.Contains(system, hint) || !strings.Contains(system, "避免剧透") || !strings.Contains(body, "阿南") ||
			!strings.Contains(system, "不要把先后发生写成因果") || !strings.Contains(system, materialRule) || !strings.Contains(system, questionRule) ||
			strings.Contains(body, "history") || strings.Contains(body, "epubcfi") || strings.Contains(body, "section") {
			t.Fatal(mode, system, body)
		}
	}
	if _, err := c.Prepare(Outline, "", sources); err == nil {
		t.Fatal("accepted deep task without search scope")
	}
	if _, err := c.PrepareEvidence(Digest, Outline, "", sources); err == nil {
		t.Fatal("used an old digest as evidence")
	}
	sources[0].Quote = "改写前"
	if _, err := c.PrepareEvidence(WholeBook, Report, "", sources); err == nil {
		t.Fatal("accepted edited evidence")
	}
}

func TestEvidenceSharedModesPreserveEditedQuestion(t *testing.T) {
	c := mock(t, func(http.ResponseWriter, *http.Request) { t.Error("preparing evidence contacted provider") })
	// Search results can be ranked independently of book order. Numbering
	// must still match the local source links in the reader.
	sources := []Fragment{
		{Text: "城西的船夫阿南在渡口任职三个月，旧业是木匠。", Section: 7, Locator: "epubcfi(/6/14)", Range: "epubcfi(/6/14!/4,/2:0,/2:4)"},
		{Text: "城东另有一位阿南。阿宁向他借了伞。", Section: 2, Locator: "epubcfi(/6/4)", Range: "epubcfi(/6/4!/4,/2:0,/2:4)"},
	}
	for _, tc := range []struct {
		name     string
		scope    Scope
		mode     Mode
		question string
		hints    []string
	}{
		{"analysis", ReadSoFar, Characters, "只用 40 字分析城西阿南的言行。", []string{"人物分析", "所问对象", "避免剧透"}},
		{"roster", ReadSoFar, Characters, "List the people and who borrowed from whom in 35 words.", []string{"提取角色", "同名", "关系双方及方向"}},
		{"summary", WholeBook, Outline, "根据抽样用一段话概括，不列大纲。", []string{"取样局限", "概括时", "不补写"}},
		{"outline", ReadSoFar, Outline, "只列已读部分的两点大纲。", []string{"分层", "避免剧透"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := c.PrepareEvidence(tc.scope, tc.mode, tc.question, sources)
			if err != nil {
				t.Fatal(err)
			}
			var wire struct{ Messages []message }
			if err := json.Unmarshal(p.payload(true), &wire); err != nil || len(wire.Messages) != 2 || p.Preview().Requests != 1 {
				t.Fatal("invalid evidence request", err)
			}
			system := wire.Messages[0].Content
			for _, hint := range append(tc.hints, questionRule, "编号仅用于引用", "未提及不等于从未发生") {
				if !strings.Contains(system, hint) {
					t.Errorf("missing %q in %s", hint, system)
				}
			}
			if strings.Contains(system, "避免剧透") != (tc.scope == ReadSoFar) || strings.Contains(system, "取样局限") != (tc.scope == WholeBook) {
				t.Error("scope leaked across requests")
			}
			var body struct {
				Mode     Mode
				Question string
				Sources  []Source
			}
			if err := json.Unmarshal([]byte(wire.Messages[1].Content), &body); err != nil {
				t.Fatal(err)
			}
			if body.Question != tc.question || body.Mode != tc.mode || len(body.Sources) != len(sources) {
				t.Fatal("edited question or scope changed", body)
			}
			for i, src := range body.Sources {
				if src.ID != i+1 || src.Text != sources[i].Text {
					t.Fatal("citation order changed", body.Sources)
				}
			}
		})
	}
}
