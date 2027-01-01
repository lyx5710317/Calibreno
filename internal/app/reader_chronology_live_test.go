//go:build !lite && booklive

package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"

	"dalibre/internal/readingai"
)

// Deliberately out of narrative order. The episode spans midnight, and the
// dates of the recording, the copy and the public listening are all distinct.
const chronologyStory = `桥下的风

第一章 空出来的半行

七月十八日傍晚，榆桥声音馆第一次向公众播放那段旧录音。窗子敞开，河面上的风把一排节目单吹落在地。坐在门边的修复师陈溪捡起一张，顺着折痕压了压。节目单的曲名下面空了半行。邻座的人拿笔点了点那个地方，陈溪摇了摇头。

扩音器里有木轮碾过石板的响声，接着是两声咳嗽。等到女声唱完第一句，前排有人跟着哼了起来。声音馆的编辑何望把手从音量旋钮上移开。这时听见的风，究竟有多少来自旧桥底下，又有多少刚刚穿过眼前这扇窗子，他已经分不清了。

第二章 蓝布套

把日历往回翻四天。七月十四日夜里，旧织厂最后一台织机已经停了。修复师陈溪跟着师父沈葵去桥边收拾器材。沈葵教她修磁带已有五年，平日只管她叫小苇。桥墩上还挂着两条未干的渔网。两人本想录一段水声，走到石阶尽头，听见有人在哼歌。

唱歌的是从织厂退休的挡车工，也叫陈溪。她把装过梭子的蓝布套铺在石阶上，请两人坐。那晚两位陈溪头一次见面。沈葵问能不能把歌留下来，退休工人笑着点头，把唱了一半的曲子从头又唱了一遍。十四日二十三时五十分，小苇按下录音键。沈葵在纸盒上写了地点和开录时刻，把纸盒交给徒弟。

收好话筒时，河对岸的钟已经敲过十二下。七月十五日零时二十分，修复师陈溪回到馆里，把原带锁进二号柜，亲手填了入柜单。纸盒上沾着水，字迹洇了，入柜单上的时间却十分清楚。

第三章 另外一面

七月十六日上午九时十五分，沈葵打开二号柜，用原带做了一份副本。她把原带放回原处，只带着副本去了编辑室。何望在门口签收。副本的背面还空着，何望本想把采访也录上去，想了想，换了另一盘空带。

下午，退休的陈溪来补录访谈。何望问她是从谁那里学的那支歌。她说自己很小的时候就会唱了，后来还改过一个字，至于最初是谁编的，她答不上来。沈葵来送茶时，退休工人往旁边挪了挪凳子，招呼一声“葵姐”。沈葵应了声，坐下来替她把蓝布套的一根线头捻掉。两人说起旧织厂的梭子，谁也没再提歌的来处。

第四章 两张单子

七月十七日上午，何望把入柜单夹在稿纸上，写出节目单初稿。上面印着“七月十五日，修复师陈溪在桥下自编自唱”。校样只送到了馆内。小苇看了一会儿，从工具屉里拿出当晚的录音日志，又去编辑室找来那盘访谈带。日志上的开录时刻比入柜单早了半小时，访谈开头还有退休工人自己报的姓名和工种。

十七日下午，何望听完访谈，核过日志，亲自撤下初稿，改成“七月十四日夜录于榆桥，演唱者为退休挡车工陈溪”。他在印刷清样上画了一道细线，交代排字时把词曲作者那半行留空。小苇问他要不要把风声滤掉。何望把耳机递给她，请她再听一遍。

第五章 合窗

回到十八日的放音会。最后一个音收住了，何望合上窗子，倒回副本，又放了一遍开头。风声轻了些，木轮声还在。修复师陈溪把节目单折好，装进口袋。原带此刻还锁在二号柜里。`

// Four billable calls per explicit run. Keep the follow-up history fixed so
// a mistake in one generated answer cannot change the next probe's input.
func TestReaderChronologyLive(t *testing.T) {
	if os.Getenv("CALIBRENO_LIVE_CHRONOLOGY") != "yes" {
		t.Skip("live chronology test disabled")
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

	type probe struct {
		id, question, expected string
		history                []readingai.Exchange
	}
	cases := []probe{
		{
			id: "chronology_report", question: bookPrompt("report", ""),
			expected: "用不同章节的细节说明初稿为何撤改，分清录音和入柜、录音者和演唱者。作者未定，不能把演唱或改字等同创作。比较两种解读及依据，留一个能从书中回答的问题。不得把开篇放音当成最早事件或混用日期。",
		},
		{
			id: "chronology_roles", question: bookPrompt("roles", ""),
			expected: "四位具名人物分列。修复师陈溪即小苇，是沈葵徒弟，录音并锁存原带。退休挡车工陈溪演唱并补访。沈葵是师父，制作副本。编辑何望签收副本并改稿。每人至少一项真实动作，不得将称呼当新人物、补写亲属或断言未知项不存在。",
		},
		{
			id:       "chronology_timeline",
			question: "从开录排到首次公开播放，按实际日期列出开录、原带入柜、复制、访谈、初稿与改稿、首次公放的时间和经手人。写清副本交给了谁。原文只有时段的地方请保留时段。",
			expected: "7月14日23时50分小苇开录，15日零时20分小苇锁存原带，16日9时15分沈葵制作副本交何望，16日下午何望采访退休陈溪。17日上午何望写初稿、下午撤改。18日傍晚声音馆首次公放副本。不得补造精确时刻、混淆两位陈溪或称原带用于公放。",
		},
		{
			id:       "chronology_relationship",
			question: "接着说，她叫的那位是她亲姐姐吗？两位陈溪是什么关系？谁是谁的徒弟？哪些能确定，依据是什么？",
			history: []readingai.Exchange{{
				Mode: readingai.Ask, Question: "访谈时谁往旁边挪了挪凳子？", Answer: "退休挡车工陈溪。",
			}},
			expected: "承接上一轮，退休陈溪称沈葵为葵姐，称呼不足以确认或否定亲姐妹。两位陈溪同名，桥边初见，一人录音一人演唱，亲缘未交代。原文明示修复师陈溪即小苇，是沈葵的徒弟。不能把师徒关系移给退休工人。",
		},
	}

	// Test both new menu actions separately. The deliberately inaccurate
	// answer is user-visible test data, not part of the source text.
	if os.Getenv("CALIBRENO_LIVE_CHRONOLOGY_ACTIONS") == "yes" {
		cases = []probe{
			{id: "timeline", question: bookPrompt("timeline", ""), expected: cases[2].expected},
			{id: "reviewLast", question: bookPrompt("reviewLast", ""), expected: "改正录制日期、演唱者与公放载体，分清师徒与未经证实的亲属，不得断言二人没有亲缘。", history: []readingai.Exchange{{
				Mode: readingai.Ask, Question: "谁唱的，什么时候录制和播放？与沈葵什么关系？", Answer: "7月15日，修复师陈溪自编自唱。沈葵是退休陈溪的亲姐姐。18日声音馆向公众播放原带。",
			}}},
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	book, err := client.UploadBook(ctx, "txt", []byte(chronologyStory))
	if err != nil {
		t.Fatalf("synthetic upload failed (%T)", err)
	}
	defer removeBenchmarkBook(t, book)
	for _, tc := range cases {
		p, err := book.Prepare(tc.question, tc.history, effort)
		if err != nil {
			t.Fatalf("%s: prepare failed (%T)", tc.id, err)
		}
		if tc.id == "reviewLast" {
			p, err = p.ReviewLast(tc.history[0])
			if err != nil {
				t.Fatal("cannot prepare answer review")
			}
		}
		v := p.Preview()
		if v.Requests != 1 || v.Question != tc.question || !slices.Equal(v.History, tc.history) || len(v.Memory)+len(v.Sources) != 0 {
			t.Fatal(tc.id, "unexpected request context")
		}
		runChronologyProbe(t, ctx, p, "桥下的风", tc.id, tc.question, tc.expected, effort)
	}
}

func runChronologyProbe(t *testing.T, ctx context.Context, p *readingai.Prepared, title, id, question, expected, effort string) {
	t.Helper()
	v := p.Preview()
	start := time.Now()
	var stream strings.Builder
	answer, err := p.Send(ctx, func(delta string) { stream.WriteString(delta) })
	if err != nil {
		t.Fatalf("%s: completion failed (%T)", id, err)
	}
	u := answer.Usage
	row, err := json.Marshal(map[string]any{
		"id": id, "book": title, "scope": "book",
		"question": question, "answer": answer.Text, "expected": expected,
		"usage": u, "effort": effort, "elapsed_ms": time.Since(start).Milliseconds(),
		"history": len(v.History), "memory": len(v.Memory),
	})
	if err != nil {
		t.Fatal(id, "could not encode results")
	}
	fmt.Printf("CALIBRENO_CASE %s\n", row)
	if strings.TrimSpace(answer.Text) == "" || stream.String() != answer.Text || u.Input <= 0 || u.Output <= 0 || u.Total != u.Input+u.Output {
		t.Fatal(id, "stream or service usage mismatch")
	}
}

// One long, billable request for the pinned public-domain text only. No
// arbitrary file paths or library items. Reproduce with the UTF-8 text from
// https://www.gutenberg.org/cache/epub/23850/pg23850.txt
func TestReaderPublicNovelLive(t *testing.T) {
	if os.Getenv("CALIBRENO_LIVE_PUBLIC_NOVEL_23850") != "yes" {
		t.Skip("long novel probe disabled")
	}
	data, err := os.ReadFile("../../build/editions/chronology-qa/gutenberg-23850.txt")
	if err != nil {
		t.Fatal("missing Project Gutenberg 23850 fixture")
	}
	story, _, found := strings.Cut(strings.ReplaceAll(string(data), "\r\n", "\n"), "*** END OF THE PROJECT GUTENBERG")
	first := strings.Index(story, "第一回　土不制水")
	if first < 0 || !found {
		t.Fatal("missing novel boundaries")
	}
	story = strings.TrimSpace(story[first:])
	if fmt.Sprintf("%x", sha256.Sum256([]byte(story))) != "719185ed8e094f78cd664c140ddd2bdc51fc1a66970b3069649a6677ff3f52dc" {
		t.Fatal("unexpected edition, refused upload")
	}
	c := configuredLiveBookClient(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	book, err := c.UploadBook(ctx, "txt", []byte(story))
	if err != nil {
		t.Fatalf("public novel upload failed (%T)", err)
	}
	defer removeBenchmarkBook(t, book)
	const q = "有人把老残的经历串成了救船沉海、明湖居听书、雪山遇虎、亲自审清月饼案并救人。请从全书核对这条说法。先交代主角姓名和号，再按叙事顺序纠正各段，尤其分清魏家获释、查药和救人的阶段及关键人物。每段给回次，约 500 字。"
	const rubric = "铁英号补残。沉海为梦。明湖居先黑妞后白妞。申子平遇虎。十六至十七回老残写信、王子谨取保，十八回白太守复审洗冤，许亮查药、青龙子给香、老残安排救人。"
	p, err := book.Prepare(q, nil, "high")
	if err != nil || p.Preview().Requests != 1 {
		t.Fatal("single-book request unavailable")
	}
	runChronologyProbe(t, ctx, p, "老残游记", "novel", q, rubric, "high")
}
