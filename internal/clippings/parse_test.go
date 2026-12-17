package clippings

import (
	"errors"
	"strings"
	"testing"
)

func TestChineseAndEnglish(t *testing.T) {
	raw := "\ufeff山海（张三）\r\n- 您在第 3 页（位置 #12-14）的标注 | 添加于 2026年4月5日\r\n\r\n第一行\r\n第二行\r\n==========\r\n"
	raw += strings.Replace(raw, "4月5日", "4月6日", 1)
	raw += "Dune (Frank Herbert)\n- Your Note on page 21 | Location 310 | Added on Sunday\n\nRemember this.\n==========\n"
	raw += "Dune (Frank Herbert)\n- Your Bookmark on page 3 | Location 42 | Added on Monday\n\n==========\n"
	raw += "山海（张三）\n- 您在位置 #17 的笔记 | 添加于 5月1日\n\n第一行\n第二行\n==========\nunknown record"
	p, err := Read(strings.NewReader(raw))
	if err != nil || len(p.Groups) != 3 || p.Count != 5 || p.Duplicates != 1 || p.Unknown != 1 {
		t.Fatal(p, err)
	}
	a := p.Groups[0]
	if a.Author != "张三" || a.Title != "山海" || a.Clips[0].Text != "第一行\n第二行" || a.Clips[0].Kind != Highlight || a.Clips[0].Time != "添加于 2026年4月5日" || a.Clips[1].Kind != Note {
		t.Fatal(a)
	}
	b := p.Groups[1]
	if b.Clips[0].Kind != Note || b.Clips[1].Kind != Bookmark || b.Clips[1].Time != "Added on Monday" || !strings.Contains(b.Clips[0].Position, "310") {
		t.Fatal(b)
	}
	if p.Groups[2].Clips[0].Text != "unknown record" {
		t.Fatal(p.Groups[2])
	}
}

func TestInvalidAndUnknown(t *testing.T) {
	for _, s := range []string{"", "\x00bad", "\xff", "==========\n", strings.Repeat("x", MaxBytes+1)} {
		if _, err := Read(strings.NewReader(s)); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	p, err := Read(strings.NewReader("A\n- unfamiliar format\n\npreserve ========== inside text\n==========\nB\n- 您在位置 #9 的書籤 ｜ 新增於 週五"))
	if err != nil || p.Count != 2 || p.Unknown != 1 || !strings.Contains(p.Groups[0].Clips[0].Raw, "inside text") || p.Groups[1].Clips[0].Kind != Bookmark {
		t.Fatal(p, err)
	}
}
