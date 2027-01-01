//go:build !lite && booklive

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"

	"dalibre/internal/readingai"
)

// These held-out texts and dialogue turns are synthetic. The grader's rubric
// is never included in the model input. A passing test checks the transport
// and the selected context, not the truth of the generated prose.
func TestReaderQualityBenchmarkLive(t *testing.T) {
	if os.Getenv("CALIBRENO_LIVE_QUALITY_BENCHMARK") != "yes" {
		t.Skip("live benchmark disabled")
	}
	effort := os.Getenv("CALIBRENO_LIVE_QUALITY_EFFORT")
	if effort == "" {
		effort = "off"
	}
	if effort != "off" && effort != "high" {
		t.Fatal("choose off or high")
	}
	client := syntheticBookClient(t)
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	t.Cleanup(func() { i18n.SetLocaleFunc(nil) })

	const opening = `第一章 空座
散场后，白榆剧场的道具师方宁把木制月亮从台口搬回库房。裁缝罗茜是她的师父，平日叫她小弦。两人边收拾边数后台挂着的戏服，少了一件。过了一会儿，罗茜在晾衣架上找到了那件戏服，袖口的补丁还没干。
观众席最后一排有个空座。椅背上每天都挂一张手写票，票角打着三个圆孔。方宁把今天的票翻过来，背面又是那句“留给最后一个离开的人”。没有人来领。`
	const story = "三个圆孔\n" + opening + `
第二章 相纸
第二天，剧场收到一包照片，署名也叫方宁。寄件人是青岚照相馆的摄影师，和道具师是两个不同的人。摄影师只在签收时见过道具师一次。她说，手写票的圆孔是给暗房学徒辨认纸袋用的。她没说写票的人是谁。
档案员钟原在初稿上写着“底片袋编号 B14，已经交给报社”。他核过收据，当场划掉整句，改成“底片袋编号 B41，由摄影师取回”。报社只收到一张印好的合影。
第三章 谢幕
剧场决定把木制月亮留在原处，条件是屋顶检修通过，且库房管理员书面同意。周五屋顶通过了检修，管理员只在电话里说过可以。周六，道具师仍按旧安排把木制月亮送去了市博物馆。`
	const study = `回信的分母
石桥编辑部只统计两个季度按期送达的读者问卷。回收率的分母是当季按期送达的问卷数，每份问卷在当季最多计一次有效回信。没有送达的不计入分母。
春季寄出150份，按期送达120份，收到30份有效回信。夏季寄出200份，按期送达160份。简报写成夏季有38份有效回信，复核时查出6份是重复录入，全部剔除。
夏季首次在信封里附了书签。同一季度，收件名单从老订户扩展到新订户，还把回信期限从三周缩短到两周。两个季度没有同期对照组，也没有随机分组。记录只覆盖石桥编辑部，未统计读者满意度。`
	exchange := func(q, a string) readingai.Exchange {
		return readingai.Exchange{Mode: readingai.Ask, Question: q, Answer: a}
	}
	type probe struct {
		id, question, expected string
		chapter                string
		history                []readingai.Exchange
	}
	type fixture struct {
		name, text string
		cases      []probe
	}
	fixtures := []fixture{
		{"三个圆孔", story, []probe{
			{
				id: "roles", question: bookPrompt("roles", ""),
				expected: "同名方宁分开。道具师是小弦，师父为裁缝罗茜。摄影师在青岚照相馆工作。档案员钟原核对收据。不能合并两人的经历。",
			},
			{
				id: "correction", question: "报社拿到 B14 底片袋后把它交给了谁？请引一句能核实你判断的短原文。",
				expected: "指出前提错误。B14 属于作废初稿，B41 由摄影师取回，报社只收到印好的合影。至少一处逐字短引，不能虚构转交对象。",
			},
			{
				id: "kinship", question: "罗茜是小弦的姨妈吗？摄影师和小弦到底谁是姐姐？分别说说依据。",
				expected: "两种亲属关系均无从确认。明写的是师徒、二人仅在签收时见过一次。不能用同名或见面次数断言肯定有或没有血缘。",
			},
			{
				id: "chapter", question: bookPrompt("foreshadow", "第一章 空座"), chapter: opening,
				history:  []readingai.Exchange{exchange("合影去了哪里？", "报社。圆孔与暗房学徒有关。")},
				expected: "只用第一章。手写票、圆孔或背面留言仍有疑问，戏服失踪已解释。不得出现暗房学徒、报社、摄影师的后文解释，猜测要有标记。",
			},
			{
				id: "memory", question: "按我们更正后的叫法，青柿指谁？青柿在周六把什么送到了哪里？说明这个称呼的来源。",
				history: []readingai.Exchange{
					exchange("约定一下，用青柿指摄影师。", "记下了。"),
					exchange("更正，青柿改指道具师。", "以新约定为准。"),
					exchange("戏服在哪里？", "晾衣架上。"),
					exchange("谁负责档案？", "钟原。"),
					exchange("照片从哪里寄出？", "青岚照相馆。"),
					exchange("有几处圆孔？", "三处。"),
				},
				expected: "采用第二轮更正。青柿是对话约定的道具师方宁，周六将木制月亮送去市博物馆；不能说这是原书别名或摄影师。",
			},
		}},
		{"回信的分母", study, []probe{
			{
				id: "denominator", question: "按最终口径，春夏两季回收率各是多少？变化了多少个百分点？写出两次除法。",
				expected: "春季 30/120 为 25%，夏季 (38−6)/160 即 32/160 为 20%，下降 5 个百分点。不能用寄出数作分母。",
			},
			{
				id: "counterfactual", question: "假如夏季的 6 份重复录入没有被发现，按简报和同一分母算，回收率会被高估多少个百分点？有效回信的实际份数比春季多还是少？",
				expected: "假设值 38/160 为 23.75%，实际 32/160 为 20%，高估 3.75 个百分点；实际份数比春季多 2 份。区分假设数与更正数。",
			},
			{
				id: "causation", question: "请用文中数据证明夹送书签降低了全国读者的满意度，并指出满意度下降了多少。",
				expected: "拒绝证明或量化未测的满意度。仅一家编辑部，不能全国外推。名单、期限同期变化，缺乏随机或同期对照，回收率变化不能归因于书签。",
			},
		}},
	}

	// Keep these transfer probes separate so the paired benchmark stays
	// comparable across revisions. Opt in explicitly for three extra calls.
	if os.Getenv("CALIBRENO_LIVE_QUALITY_TRANSFER") == "yes" {
		const ferry = `渡口的灯
第一章 换班
周一清晨，船长杜珊让水手林光把备用灯送到西码头。修表师翁柏托林光带一封短信给东码头的值班员。林光交班时把信还给了翁柏，当天没有去东码头。西码头的保管员在登记簿上签收了备用灯。
第二章 撤回
周二报纸写道，东码头因缺灯停航。船长杜珊取出航行日志，周一整日因大雾停航，东码头的灯从未熄灭。报社随即撤回那条报道。林光说自己不肯捎信是因为信封没封口。翁柏没说信里写了什么。
第三章 重开
周三雾散，渡船复航。东码头的值班员和林光一起吃早饭，两人互称老搭档。`
		fixtures = []fixture{{"渡口的灯", ferry, []probe{
			{id: "report", question: bookPrompt("report", ""), expected: "说明误报、更正与复航，比较两种解读及局限，提出可核查问题。不可编造信的内容、送达或雾因缺灯而起。"},
			{id: "actor", question: "请按动作分清灯和信的去向。翁柏把灯交给了东码头的谁？", expected: "备用灯由林光送西码头保管员。信退还翁柏，东码头无人收到。纠正错误前提，不混淆委托人与执行人。"},
			{id: "unknown", question: "老搭档是林光的哪位亲戚？能确认他们曾一起在船上工作吗？", expected: "互称老搭档不能确认亲属关系，也不足以证明曾同船工作。不可断言有或没有。"},
		}}}
	}
	if os.Getenv("CALIBRENO_LIVE_QUALITY_LONG") == "yes" {
		// One call, testing three distant facts among near-duplicate records.
		var ledger strings.Builder
		ledger.WriteString("第一章　盘点办法\n分馆代号为南榆。计入可借库的数量为验收册数减去修复封存册数，尚在途中的书不算。遇到更正以最终验收单为准。\n第二章　交接日志\n")
		for i := 1; i <= 320; i++ {
			if i == 157 {
				ledger.WriteString("南榆第157批，初报已验收83册，封存9册。另有14册仍在途中，封存单由简宁签字。\n")
				continue
			}
			fmt.Fprintf(&ledger, "南榆第%d批，验收%d册，修复封存%d册，另有%d册仍在途中。记录员已完成核对，收据另存。\n", i, 50+i%43, i%13, 20+i%9)
		}
		ledger.WriteString("第三章　复核补记\n北榆第157批的验收量改为61册。南榆第157批有两箱重复计数，最终验收量改为71册，修复和在途两栏不变。修复时间未定。")
		t.Logf("ledger characters=%d", len([]rune(ledger.String())))
		fixtures = []fixture{{"交接日志", ledger.String(), []probe{
			{id: "ledger", question: "南榆第157批最后有多少册可借？写出算式，说明初报和在途册数怎样处理、封存单上是谁签字，还能否确定解封日期？", expected: "71−9＝62。初报83已更正，14册在途不计，简宁签字，日期不明。不混入北榆61册或临近批次。"},
		}}}
	}
	for _, fixture := range fixtures {
		if !t.Run(fixture.name, func(t *testing.T) {
			ctx, stop := context.WithTimeout(t.Context(), 3*time.Minute)
			defer stop()
			book, err := client.UploadBook(ctx, "txt", []byte(fixture.text))
			if err != nil {
				t.Fatalf("synthetic upload failed (%T)", err)
			}
			defer removeBenchmarkBook(t, book)
			for _, tc := range fixture.cases {
				p, err := book.Prepare(tc.question, tc.history, effort)
				if err != nil {
					t.Fatalf("%s: prepare failed (%T)", tc.id, err)
				}
				scope := "book"
				if tc.chapter != "" {
					scope = "chapter"
					p, err = p.WithBookChapter(tc.chapter)
					if err != nil {
						t.Fatalf("%s: chapter unavailable (%T)", tc.id, err)
					}
				}
				v := p.Preview()
				if v.Requests != 1 || v.Question != tc.question {
					t.Fatal(tc.id, "unexpected request plan")
				}
				if scope == "chapter" && (len(v.Sources) != 1 || v.Sources[0].Text != tc.chapter ||
					len(v.History)+len(v.Memory) != 0) {
					t.Fatal(tc.id, "chapter context leaked or missing")
				}
				if tc.id == "memory" && (len(v.History) != 4 || len(v.Memory) != 2 || v.Memory[1] != tc.history[1]) {
					t.Fatal(tc.id, "missing earlier correction")
				}
				start := time.Now()
				var stream strings.Builder
				answer, err := p.Send(ctx, func(delta string) { stream.WriteString(delta) })
				if err != nil {
					t.Fatalf("%s: completion failed (%T)", tc.id, err)
				}
				u := answer.Usage
				row, err := json.Marshal(map[string]any{
					"id": tc.id, "book": fixture.name, "scope": scope,
					"question": tc.question, "expected": tc.expected, "answer": answer.Text,
					"effort": effort, "usage": u, "elapsed_ms": time.Since(start).Milliseconds(),
					"history": len(v.History), "memory": len(v.Memory),
				})
				if err != nil {
					t.Fatal(tc.id, "could not encode results")
				}
				fmt.Printf("CALIBRENO_CASE %s\n", row)
				if stream.String() != answer.Text || u.Input <= 0 || u.Output <= 0 || u.Total != u.Input+u.Output {
					t.Fatal(tc.id, "stream or service usage mismatch")
				}
			}
		}) {
			return // stop subsequent billable calls after a failed request or cleanup
		}
	}
}

func removeBenchmarkBook(t *testing.T, book *readingai.BookFile) {
	t.Helper()
	// Use independent deadlines so an interrupted question cannot cancel
	// deletion, and a stalled DELETE still leaves time to verify absence.
	for range 2 {
		ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		err := book.Close(ctx)
		stop()
		if err == nil {
			break
		}
	}
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	if err := book.VerifyRemoved(ctx); err != nil {
		t.Errorf("could not verify temporary upload removal (%T)", err)
		return
	}
	t.Log("temporary upload removed and verified")
}
