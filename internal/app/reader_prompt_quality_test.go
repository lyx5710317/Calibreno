//go:build !lite

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingtext"
)

// These excerpts are invented. A later identity, two namesakes and a
// corrected observation make accidental mixing of reading scopes visible.
const (
	stationOpen    = "三月初，东站站长方苇和闸工陆青约定，两盏绿灯都亮才能提闸。站里的人叫陆青“小满”。陆青以前是校对员，到东站当闸工才三个月。每天上班，陆青都把帽子挂在第二枚钩子上。"
	stationMid     = "方苇看见一盏绿灯，以为第二盏也亮了，催陆青开闸。陆青说：“我只看见一盏。”方苇擦去玻璃上的水汽，才看清另一点绿光是倒影。陆青没有提闸。"
	stationEnd     = "午后两盏绿灯都亮了。方苇却收到河床塌陷的通报，下令封闸。当天闸门始终没有打开。方苇把记录簿上的“信号灯坏了”划掉，改为“隔窗误判”。"
	stationNames   = "西站另有一位同名的陆青，是木匠。木匠陆青的师父叫杜衡。杜衡去过东站，和东站闸工是否相识，簿上没写。"
	stationLater   = "入冬，方苇在旧档案中读到闸工陆青当年校对时的笔名“雪汀”。档案在此缺失两页。"
	stationMystery = "值班室每天六点换班。钟停在五点五十七分，门口的交接簿上却有两行六点的签名。方苇把交接簿翻到昨天，昨天那一页也有两行六点的签名。墙上有一张告示：“交接双方各签一次。”她给钟换了电池。钟又走了三分钟，停在六点整。她把旧电池装进一个写着“周二”的信封，抽屉里还有六个这样的信封。"
)

func stationSample(id string) ([]string, readingai.Scope) {
	switch id {
	case "chapter":
		// Exercise a real multi-part budget with unrelated intervening entries.
		var log strings.Builder
		log.WriteString(stationOpen + "\n附录是往年各日测风记录，以下抄录部分存档。\n")
		for day, size := 1, utf8.RuneCountInString(log.String()); size < 7860; day++ {
			line := fmt.Sprintf("去年第%d日，北岸测风点记录%s风，风速每秒%d米，观测簿当日归档。\n", day, []string{"东", "南", "西", "北"}[day%4], day%7+1)
			log.WriteString(line)
			size += utf8.RuneCountInString(line)
		}
		first := log.String() + "\n测风记录到此为止。\n" + stationMid
		return []string{first, stationEnd}, readingai.Chapter
	case "foreshadow", "annotate":
		return []string{stationMystery}, readingai.Chapter
	case "book":
		return []string{stationOpen, stationEnd, stationLater}, readingai.WholeBook
	case "people", "roles":
		return []string{stationOpen, stationMid, stationEnd, stationNames}, readingai.ReadSoFar
	}
	panic("unknown sample")
}

func stationRead(t *testing.T, sources []string, scope readingai.Scope) readingtext.Evaluate {
	return func(_ context.Context, script string) (any, error) {
		if strings.Contains(script, ".withinReadBoundary(") && scope == readingai.ReadSoFar {
			return true, nil
		}
		var parts []readingtext.Passage
		evidence := readingtext.Evidence{Whole: scope == readingai.WholeBook, Through: len(sources)}
		for i, s := range sources {
			f := readingtext.Fragment{Text: s, Locator: fmt.Sprintf("epubcfi(/6/%d)", 2*i+2)}
			if scope.IsSearch() {
				f.Section = i + 1
				f.Range = fmt.Sprintf("epubcfi(/6/%d!/4,/2:0,/2:12)", 2*i+2)
				evidence.Sources = append(evidence.Sources, f)
			} else {
				parts = append(parts, readingtext.Passage{Fragment: f, Href: "station", Part: i, Parts: len(sources)})
			}
		}
		var data any = parts
		if scope.IsSearch() {
			if !strings.Contains(script, ".searchBook(") || !strings.HasSuffix(script, fmt.Sprintf(",[],%t)", evidence.Whole)) {
				t.Fatalf("unexpected scope %q", script)
			}
			if !evidence.Whole {
				evidence.Boundary = "epubcfi(/6/8!/4/2:120)"
			}
			data = evidence
		} else if !strings.HasSuffix(script, ".passage(true,-1)") {
			t.Fatal("expected chapter")
		}
		b, err := json.Marshal(data)
		return string(b), err
	}
}

// The same six buttons have distinct drafts for an attached book and
// local excerpts. Only the latter may rely on sampling or a name filter.
func TestHomePromptReadingScopes(t *testing.T) {
	const chapter = "QT731"
	for _, tc := range []struct{ lang, sample, names, quote string }{
		{"zh-Hans", "抽样", "人物：陆青、小满。", "双引号"},
		{"zh-Hant", "抽樣", "角色：陆青、小满。", "雙引號"},
		{"en", "sample", " Characters: 陆青、小满.", "double quotes"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			i18n.SetLocaleFunc(func() string { return tc.lang })
			t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
			for _, id := range quickHome {
				local, book := quickPrompts[id].text(), bookPrompt(id, chapter)
				if local == "" || book == "" || strings.Contains(book, tc.sample) ||
					strings.Contains(local, tc.sample) != (id == "book") {
					t.Errorf("%s: incorrect sampling disclosure", id)
				}
				title := promptLabel(id)
				switch id {
				case "chapter", "foreshadow", "annotate":
					title = chapter + " · " + title
					if !strings.HasPrefix(book, locales.ReadingBookChapter()+" · "+chapter+"\n") {
						t.Errorf("%s: missing editable chapter name", id)
					}
				case "book":
					title = locales.ReadingBookTitle()
				case "people", "roles":
					if characterQuery(local) != "" || characterQuery(local+tc.names) != "陆青、小满" {
						t.Errorf("%s: name lookup must use only the reader's explicit names", id)
					}
				}
				if id == "annotate" && (!strings.Contains(local, tc.quote) || !strings.Contains(book, tc.quote)) {
					t.Error("marking should ask for quoted text in both modes")
				}
				if conversationTitle(local) != promptLabel(id) || conversationTitle(book) != title {
					t.Errorf("%s: preset no longer recognized in history", id)
				}
			}
		})
	}
}

func TestHomePromptQualityInputs(t *testing.T) {
	for _, id := range quickHome {
		t.Run(id, func(t *testing.T) {
			r, _ := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("preview sent a request") })
			texts, scope := stationSample(id)
			if id == "chapter" && utf8.RuneCountInString(strings.Join(texts, "")) <= readingtext.MaxText {
				t.Fatal("missing long chapter")
			}
			r.evaluate = stationRead(t, texts, scope)
			r.applyQuickPrompt(id)
			draft := r.tools.question
			if draft == "" || strings.Contains(draft, "{{") || utf8.RuneCountInString(draft) > readingai.MaxQuestion {
				t.Fatal("expected a complete editable question", draft)
			}
			edited := draft + " 请用英文作答。"
			r.tools.onQuestionEdit(draft, edited)
			r.resolveSubmission(r.prepareQuestion)
			p := r.tools.pending
			if p == nil || p.material.Scope != scope {
				t.Fatal("scope mismatch", r.tools.message)
			}
			v := p.request.Preview()
			calls := 1
			if id == "chapter" {
				calls = 3
			}
			if v.Question != edited || len(v.History) != 0 || len(v.Sources) != len(texts) || v.Requests != calls {
				t.Fatal("changed task or scope")
			}
			for i, s := range v.Sources {
				if s.Text != texts[i] || s.ID != i+1 || scope != readingai.WholeBook && strings.Contains(s.Text, "雪汀") {
					t.Fatal("incorrect source", i)
				}
			}
		})
	}
}

func TestCharacterPromptLocalFocus(t *testing.T) {
	for draft, want := range map[string]string{
		"人物：方苇。":                                          "方苇",
		"提取角色。角色：陆青、小满。":                                  "陆青、小满",
		"分析这本书。\n人物: 叶清":                                  "叶清",
		"Only named people. Characters: Anne Marie, Kai.": "Anne Marie, Kai",
		"请说说主要人物：不要剧透。":                                   "",
		"角色：陆青。重点分析变化。":                                   "",
		"提取角色时注明引用。":                                      "",
	} {
		if got := characterQuery(draft); got != want {
			t.Errorf("%q: %q, want %q", draft, got, want)
		}
	}
	for _, id := range []string{"people", "roles"} {
		t.Run(id, func(t *testing.T) {
			r, _ := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("attempted generation") })
			reads := 0
			r.evaluate = func(_ context.Context, js string) (any, error) {
				reads++
				if !strings.HasSuffix(js, `,["陆青","小满"],false)`) {
					t.Fatal("not focused on the requested names within the read boundary", js)
				}
				if reads == 1 {
					return `{"boundary":"epubcfi(/6/4)","through":1,"sources":[]}`, nil
				}
				return `{"boundary":"epubcfi(/6/4)","through":1,"sources":[{"text":"陆青也叫小满。","section":1,"locator":"epubcfi(/6/2)","range":"epubcfi(/6/2!/4,/2:0,/2:8)"}]}`, nil
			}
			r.applyQuickPrompt(id)
			d := &r.tools
			question := d.question + "人物：陆青、小满。"
			d.onQuestionEdit(d.question, question)
			if reads != 0 {
				t.Fatal("read before submit")
			}
			r.submitComposer()
			if reads != 1 || !d.bad || d.question != question || d.pending != nil || d.lookup.open {
				t.Fatal("no hits should keep the question without falling back or sending")
			}
			r.resolveSubmission(r.prepareQuestion)
			if reads != 2 || d.pending == nil || d.pending.request.Preview().Question != question || d.pending.material.Sample || d.pending.material.Scope != readingai.ReadSoFar {
				t.Fatal("wrong match scope, task or preview")
			}
			r.backInAssistant()
			d.onQuestionEdit(d.question, "")
			d.onQuestionEdit("", "人物：陆青。")
			r.resolveSubmission(r.prepareQuestion)
			if reads != 2 || d.pending == nil || d.pending.material.Scope != readingai.Chat {
				t.Fatal("ordinary chat searched the book")
			}
		})
	}
}

func TestHomePromptWholeBookDraftNarrowsBeforeSend(t *testing.T) {
	r, _ := assistantFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("restored whole-book question skipped confirmation") })
	texts, scope := stationSample("people")
	r.evaluate = stationRead(t, texts, scope)
	r.applyQuickPrompt("book")
	draft := r.tools.question
	r.parkDraft()
	r.tools.resetAssistant()
	r.restoreDraft(0)
	for i := 0; i < 2; i++ {
		r.submitComposer()
		p := r.tools.pending
		if p == nil || !p.inline || p.material.Scope != readingai.ReadSoFar || p.request.Preview().Question != draft {
			t.Fatal("narrower scope must be visible before sending")
		}
		r.backInAssistant()
	}
	r.applyQuickPrompt("people")
	if r.tools.scopeNarrowed {
		t.Fatal("previous scope warning persisted on a new task")
	}
}
