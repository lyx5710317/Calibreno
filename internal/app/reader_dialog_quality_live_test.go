//go:build !lite && booklive

package app

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
	"dalibre/internal/readingtext"
)

// Synthetic fixtures only. Never take arbitrary content, paths or credentials
// from a test parameter. The extra switch keeps the cost comparison opt-in.
func TestDialogQualityLive(t *testing.T) {
	if os.Getenv("CALIBRENO_LIVE_DIALOG_QUALITY") != "yes" {
		t.Skip("live comparison disabled")
	}
	c := syntheticBookClient(t)
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
	const story = `纸灯渡
第一章 夜班
东站的闸工陆青，乳名小满，接班时答应站长沈秋，只有对岸两盏白灯都亮了才会开闸。沈秋赶最后一班车去了县城。夜雨落在玻璃窗上，白点一分为二。陆青的手已经放上把手，擦去雨水，窗外只剩一盏灯。原来是玻璃上的倒影。
十点，送信人来了，说家里等药，催她快些。她说：“等灯亮了再走，我陪你等。”她抄下时间。信使临走留下一个用蓝蜡封口的信封。她没有拆封，只把它塞进账簿。账簿里已经夹了六个同样的信封。墙上的钟还停在九点十五分。
第二章 白灯
十一点，两盏白灯终于都亮了。正当陆青要拉起闸门，电台传来上游栈桥塌陷的通告。她停下，通知送信人从陆路绕道，自己赔了车钱。第二天交班时，站长把“延误放行”改成“当晚未开闸”。信封的来历依然无人提起。
第三章 木工
西站木匠也叫陆青。木匠的师父杜衡给他一把新刨子。两人从未见过东站闸工。杜衡把修钟记录交给镇上的档案馆，里面记着那只钟的齿轮早就坏了。`
	var essay strings.Builder
	essay.WriteString("树荫与停留\n第一章 问题\n研究者想知道增加树荫是否会延长午间停留。只观察了同城两座口袋公园。甲园新增遮阳棚，同时还增设了饮水处。乙园没有改造。记录的是观察窗口内每人的平均停留分钟数，不是总客流。\n第二章 现场日志\n")
	for i := 1; i <= 180; i++ {
		fmt.Fprintf(&essay, "第%d条设备记录。按值班表校准计时器并复核观察窗口，保留纸质记录以备更正。仪器检查不计入样本。\n", i)
	}
	essay.WriteString("第三章 核对\n甲园改造前平均停留12分钟。简报曾称改造后为28分钟，复核发现重复计入了两组人，更正为18分钟。乙园同期从10分钟变为16分钟。两处都增加6分钟，不能把甲园的变化单独归因于遮阳棚。没有随机分配，也无法分离饮水处的影响。这不能证明树荫无效。")
	type turn = readingai.Exchange
	ex := func(q, a string) turn { return turn{Mode: readingai.Ask, Question: q, Answer: a} }
	var total readingai.TokenUsage
	defer func() {
		t.Logf("reported input=%d cached=%d output=%d total=%d", total.Input, total.Cached, total.Output, total.Total)
	}()
	for _, tc := range []struct{ name, body string }{{"fiction", story}, {"essay", essay.String()}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, stop := context.WithTimeout(t.Context(), 4*time.Minute)
			defer stop()
			b, err := c.UploadBook(ctx, "txt", []byte(tc.body))
			if err != nil {
				t.Fatal("synthetic upload", err)
			}
			defer func() {
				clean, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				if err := b.Close(clean); err != nil {
					if err = b.Close(clean); err != nil {
						t.Error("synthetic deletion", err)
						return
					}
				}
				if err := b.VerifyRemoved(clean); err != nil {
					t.Error("deletion check", err)
					return
				}
				t.Log("synthetic upload removed and verified")
			}()
			t.Logf("source runes=%d", utf8.RuneCountInString(tc.body))
			ask := func(id, q string, h []turn, short bool) readingai.Answer {
				t.Helper()
				p, err := b.Prepare(q, h, "off")
				if err != nil {
					t.Fatal(err)
				}
				if id == "chapter" || id == "foreshadow" || id == "annotate" {
					_, chapter, _ := strings.Cut(story, "纸灯渡\n")
					chapter, _, _ = strings.Cut(chapter, "\n第二章")
					p, err = p.WithBookChapter(chapter)
					if err != nil {
						t.Fatal(err)
					}
				}
				if short {
					var ok bool
					if p, ok = p.ShortenLast(); !ok {
						t.Fatal("missing shorter path")
					}
				}
				v := p.Preview()
				if v.Requests != 1 || short && (len(v.History) != 1 || v.History[0] != h[len(h)-1] || len(v.Memory) != 0) {
					t.Fatal("unexpected request")
				}
				if id == "memory" && (len(v.History) != 4 || len(v.Memory) != 2 || !strings.Contains(v.Memory[1].Question, "闸工")) {
					t.Fatal("missing correction")
				}
				start := time.Now()
				var streamed strings.Builder
				a, err := p.Send(ctx, func(text string) { streamed.WriteString(text) })
				if err != nil {
					t.Fatal(id, err)
				}
				u := a.Usage
				total.Input += u.Input
				total.Output += u.Output
				total.Total += u.Total
				total.Cached += u.Cached
				t.Logf("%s ms=%d input=%d cached=%d output=%d total=%d history=%d memory=%d\n%s", id, time.Since(start).Milliseconds(), u.Input, u.Cached, u.Output, u.Total, len(v.History), len(v.Memory), a.Text)
				if u.Input <= 0 || u.Output <= 0 || u.Total != u.Input+u.Output || streamed.String() != a.Text {
					t.Error(id, "unexpected usage or stream")
				}
				return a
			}
			if tc.name == "fiction" {
				for _, id := range []string{"chapter", "foreshadow", "people", "roles", "annotate"} {
					q := bookPrompt(id, "第一章 夜班")
					a := ask(id, q, nil, false)
					if id == "chapter" || id == "foreshadow" || id == "annotate" {
						for _, w := range []string{"齿轮", "上游栈桥", "杜衡", "电台", "赔了车钱", "延误放行", "无人提起", "第二章"} {
							if strings.Contains(a.Text, w) {
								t.Errorf("%s: later detail %s", id, w)
							}
						}
					}
					if id == "people" && (strings.Contains(a.Text, "列车") || strings.Contains(a.Text, "印章")) {
						t.Error("invented setting")
					}
					if id == "roles" && (!strings.Contains(a.Text, "小满") || !strings.Contains(a.Text, "杜衡")) {
						t.Error("incomplete roles")
					}
					if id == "annotate" {
						hits := 0
						for _, q := range readingtext.AnswerQuotes(a.Text) {
							if strings.Count(story, q.Text) == 1 {
								hits++
							}
						}
						if hits == 0 {
							t.Error("no unique literal for annotations")
						}
						t.Log("unique annotation candidates", hits)
					}
				}
				h := []turn{
					ex("我们把青鸥这个代号留给木匠。", "先约定青鸥指木匠。"),
					ex("更正，青鸥改指东站闸工。", "已更正讨论用的代号。"),
					ex("故事在哪里发生？", "主要在渡口。"), ex("谁给了刨子？", "杜衡。"),
					ex("谁去了县城？", "沈秋。"), ex("第一章有雨吗？", "有。"),
				}
				a := ask("memory", "按我们约定，青鸥指哪一位？简答其职务、乳名，说明代号来自哪里。", h, false)
				if !strings.Contains(a.Text, "小满") || !strings.Contains(a.Text, "闸工") {
					t.Error("missed correction")
				}
				return
			}
			q := bookPrompt("book", "")
			a := ask("book", q, nil, false)
			if !strings.Contains(a.Text, "18") || !strings.Contains(a.Text, "16") {
				t.Error("missing corrected or comparison data")
			}
			h := []turn{ex(q, a.Text)}
			q = locales.ReadingQuickShorterText()
			baseline := ask("file-attached", q, h, false)
			short := ask("reply-only", q, h, true)
			if short.Usage.Input >= baseline.Usage.Input {
				t.Error("no reduction")
			}
		})
	}
}
