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
			!strings.Contains(system, "不要把先后发生写成因果") || !strings.Contains(system, materialRule) ||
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
