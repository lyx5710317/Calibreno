package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

func TestReaderNotesFilteredExport(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "记录.md")
	n := readerNotes{query: "船", items: []readingstate.NoteIndex{
		{Item: readingstate.Item{Title: "回声"}, SearchText: "渡船"},
		{Item: readingstate.Item{Title: "不应导出"}, SearchText: "铜哨"},
	}}
	load := func(item readingstate.Item) (readingstate.NoteData, error) {
		return readingstate.NoteData{Sources: []readingtext.Fragment{{Chapter: "第三章", Text: "船靠岸了", Locator: "epubcfi(/6/2)"}}, Body: "想法", Thoughts: "结尾"}, nil
	}
	if err := writeNotesFile(p, "渡船日志", n.matches(), load); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"回声", "船靠岸了", "第三章", "想法", "结尾"} {
		if !strings.Contains(string(raw), s) {
			t.Fatal(string(raw))
		}
	}
	if strings.Contains(string(raw), "epubcfi") || strings.Contains(string(raw), "不应导出") {
		t.Fatal(string(raw))
	}
	if err := writeNotesFile(p, "覆盖", n.matches(), load); err == nil {
		t.Fatal("overwrote existing export")
	}
	b := readerBookmarks{query: "灯", items: []readingstate.Bookmark{{Chapter: "渡口"}, {Excerpt: "灯火"}}}
	if len(b.results()) != 1 || b.results()[0].Excerpt != "灯火" || len(b.items) != 2 {
		t.Fatal("bad bookmark filter")
	}
}

func TestReaderNoteSearchBeyondPreview(t *testing.T) {
	store := readingstate.NewStore(t.TempDir())
	defer store.Close()
	key := readingstate.Key{Library: "library", BookID: 4, Format: "epub", Fingerprint: "v1"}
	data := readingstate.NoteData{NoteVersion: 1, Scope: "selection", Sources: []readingtext.Fragment{{Text: "原文", Locator: "epubcfi(/6/2)"}}, Body: "单独的正文", Thoughts: strings.Repeat("长", 180) + "MyKeyword"}
	if _, err := store.SaveNote(t.Context(), key, readingstate.Item{Title: "书摘"}, data); err != nil {
		t.Fatal(err)
	}
	items, err := store.NoteIndex(t.Context(), key)
	if err != nil || len(items) != 1 || len([]rune(items[0].Preview)) != 160 || items[0].Excerpt != "原文" {
		t.Fatal("unexpected excerpt", err)
	}
	notes := readerNotes{items: items}
	for _, q := range []string{"单独的正文", "mykeyword", "原文", "书摘"} {
		notes.query = q
		if len(notes.matches()) != 1 {
			t.Errorf("missing match for %q", q)
		}
	}
	notes.query = "没有的内容"
	if len(notes.matches()) != 0 {
		t.Fatal("unexpected match")
	}
}

func TestReaderNotesReportOrderAndRelatedRanges(t *testing.T) {
	const point = "epubcfi(/6/2[id^,volume]!/4/2:2)"
	const span = "epubcfi(/6/2[id^,volume]!/4,/2:2,/2:10)"
	const other = "epubcfi(/6/2[id^,volume]!/4,/2:2,/2:11)"
	const excerpt = "船向北开。"
	const secret = "ID-never-export"
	row := func(name, chapter, locator, kind string) readingstate.NoteIndex {
		return readingstate.NoteIndex{
			Item:    readingstate.Item{ID: secret + name, Title: name},
			Chapter: chapter, Locator: locator, Preset: kind, ChapterHref: "part-1.xhtml",
		}
	}
	rows := []readingstate.NoteIndex{
		row("杂记", "", "", ""),
		row("问答", "第二章", "epubcfi(/6/10!/4/1:1)", ""),
		row("划出", "第一章", span, ""),
		row("角色", "", "", "roles"),
		row("本书概括", "", "", "book"),
		row("稍后", "第一章", "epubcfi(/6/2!/4/2:11)", ""),
		row("人物", "", "", "people"),
		row("报告正文", "", "", "report"),
		row("同文异处", "第一章", other, ""),
		row("章节摘记", "第一章", "epubcfi(/6/2!/4/2:0)", "chapter"),
		row("私人笔记", "第一章", span, ""),
	}
	src := readingtext.Fragment{Text: excerpt, Chapter: "第一章", Locator: point, Range: span}
	different := src
	different.Range = other
	loads := make(map[string]int)
	load := func(item readingstate.Item) (readingstate.NoteData, error) {
		loads[item.ID]++
		switch item.Title {
		case "划出":
			return readingstate.NoteData{Sources: []readingtext.Fragment{src}, Marks: []string{span}, MarkStyle: "underline"}, nil
		case "私人笔记":
			return readingstate.NoteData{Sources: []readingtext.Fragment{src}, Body: "这是我的理解。"}, nil
		case "同文异处":
			return readingstate.NoteData{Sources: []readingtext.Fragment{different}, Body: "另一处。"}, nil
		case "问答":
			later := readingtext.Fragment{Chapter: "第二章", Text: "待替换", Quote: "已复核的选文", Locator: "epubcfi(/6/10!/4/1:1)"}
			return readingstate.NoteData{Sources: []readingtext.Fragment{later, src, src}, Body: "编辑后的正文", Answer: "旧回答不应出现", Thoughts: "自己的想法", Question: "原问题不自动附带"}, nil
		case "杂记":
			return readingstate.NoteData{Answer: "清空的原回答", Thoughts: "只保留想法"}, nil
		}
		return readingstate.NoteData{Body: "内容"}, nil
	}
	path := filepath.Join(t.TempDir(), "notes")
	if err := writeNotesFile(path, "日志", rows, load); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path + ".md")
	if err != nil {
		t.Fatal(err)
	}
	result := string(b)
	if rows[0].Title != "杂记" {
		t.Fatal("export reordered reader")
	}
	for _, r := range rows {
		if loads[r.ID] != 1 {
			t.Fatal("missing, repeated or unfiltered read", loads)
		}
	}
	order := []string{
		"## " + locales.ReadingBookReport(), "### 1. 报告正文",
		"## " + locales.ReadingBookTitle(), "### 2. 本书概括",
		"## " + locales.ReadingProfiles(), "### 3. 角色", "### 4. 人物",
		"## 第一章", "### 5. 章节摘记", "### 6. 划出", "### 7. 同文异处", "### 8. 私人笔记", "### 9. 稍后",
		"## 第二章", "### 10. 问答", "## " + locales.ReadingBookNotes(), "### 11. 杂记", "## " + locales.ReadingRelatedNotes(),
	}
	prev := -1
	for _, heading := range order {
		token := "\n" + heading + "\n"
		idx := strings.Index(result, token)
		if idx <= prev || strings.Count(result, token) != 1 {
			t.Fatalf("%q wrong place or missing:\n%s", heading, result)
		}
		prev = idx
	}
	for _, s := range []string{"已复核的选文", "编辑后的正文", "自己的想法", "只保留想法", "这是我的理解。", "另一处。", locales.ReadingLineMark(), locales.ReadingAiNotes(), locales.ReadingThoughts()} {
		if !strings.Contains(result, s) {
			t.Fatalf("missing %s:\n%s", s, result)
		}
	}
	for _, s := range []string{secret, "epubcfi", "part-1.xhtml", "待替换", "旧回答不应出现", "清空的原回答", "原问题不自动附带"} {
		if strings.Contains(result, s) {
			t.Fatalf("exposed %s:\n%s", s, result)
		}
	}
	_, index, _ := strings.Cut(result, "## "+locales.ReadingRelatedNotes()+"\n")
	if strings.TrimSpace(index) != "- **6. 划出** ↔ **8. 私人笔记** ↔ **10. 问答**" {
		t.Fatalf("bad location matches: %s", index)
	}
}

func TestReaderNoteSingleChapterExport(t *testing.T) {
	n := readingstate.NoteData{
		NoteVersion: 1, Scope: "document", Preset: "chapter", Chapter: "下卷 › 第一章",
		Question: "问题", Answer: "旧回答", Body: "我的改写", Thoughts: "感想",
		DocumentHref: "private.xhtml", Locator: "epubcfi(/6/4)",
	}
	if !n.Valid() {
		t.Fatal("invalid document fixture")
	}
	if md := noteMarkdown("总结", n); md != "## 总结\n\n下卷 › 第一章\n\n我的改写\n\n感想\n" {
		t.Fatal(md)
	}
}

func TestReaderNotesReportRejectsPointLinksAndPartialFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "draft.md")
	rows := []readingstate.NoteIndex{{Item: readingstate.Item{Title: "x"}}, {Item: readingstate.Item{Title: "y"}}}
	boom := errors.New("unavailable")
	fail := true
	load := func(item readingstate.Item) (readingstate.NoteData, error) {
		if item.Title == "y" && fail {
			return readingstate.NoteData{}, boom
		}
		const point = "epubcfi(/6/4!/4/2:0)"
		return readingstate.NoteData{Sources: []readingtext.Fragment{{Text: "选文\r<script>\r\n![图片](remote)", Range: point, Locator: point}}, Body: "\\[hidden](remote)"}, nil
	}
	if err := writeNotesFile(path, "Book", rows, load); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("partial file retained")
	}
	fail = false
	if err := writeNotesFile(path, "Book", rows, load); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Contains(text, locales.ReadingRelatedNotes()) || strings.Contains(text, "<script>") || strings.Contains(text, "![图片]") || !strings.Contains(text, "\n> &lt;script&gt;\n> ") || !strings.Contains(text, `\\\[hidden\](remote)`) {
		t.Fatal(text)
	}
}

func TestReaderNotePositionUsesStartAndIgnoresAssertions(t *testing.T) {
	for _, locator := range []string{"epubcfi(/6/10[book^,1]!/4,/2:11,/2:13)", "epubcfi(/6/10!/4/2:11)"} {
		if !slices.Equal(notePosition(locator), []int{6, 10, 4, 2, 11}) {
			t.Fatal("bad position", locator)
		}
	}
	if notePosition("epubcfi(/6/nope)") != nil || notePosition("") != nil {
		t.Fatal("invalid position")
	}
}
