package readingai

import (
	"slices"
	"strings"
	"testing"
)

func TestPromptExpansionAndScope(t *testing.T) {
	c := PromptContext{Title: "渡口{{author}}", Author: "林舟", Chapter: "归途", Number: 2, Count: 5, Progress: "32%", Scope: Selection}
	for _, tc := range []struct {
		draft, want string
		err         error
	}{
		{"用三点解释", "用三点解释", nil},
		{"{{title}} / {{ author }} / {{selection}}", "渡口{{author}} / 林舟 / [1]", nil},
		{"{{page}}", "", ErrMissingValue}, {"{{chapterText}}", "", ErrMissingValue},
		{"{{chapterNumber}}", "", ErrPermission}, {"{{progress}}", "", ErrPermission},
		{"{{unknown}}", "", ErrVariable}, {"{{title", "", ErrVariable},
		{strings.Repeat("𠀀", MaxQuestion+1), "", ErrInput},
	} {
		got, _, err := c.Expand(tc.draft)
		if got != tc.want || err != tc.err {
			t.Fatalf("%.40s: got %q %v", tc.draft, got, err)
		}
	}
	c.Access = TemplateAccess{Contents: true, Position: true}
	c.Scope = Page
	got, _, err := c.Expand("{{chapter}} {{chapterNumber}}/{{chapterCount}} {{progress}} {{page}}")
	if err != nil || got != "归途 2/5 32% [1]" {
		t.Fatal(got, err)
	}
	c.Number = 0
	c.Author = ""
	for _, name := range []string{"author", "chapterNumber", "selection"} {
		if _, bad, err := c.Expand("{{" + name + "}}"); err != ErrMissingValue || bad != name {
			t.Fatal(name, bad, err)
		}
	}
	c.Title = strings.Repeat("山", 1001)
	if _, _, err := c.Expand("{{title}}{{title}}"); err != ErrInput {
		t.Fatal("unbounded expanded text")
	}
	c.Scope = Chapter
	c.AllSources = "全部材料"
	if q, _, err := c.Expand("归纳{{chapterText}}"); err != nil || q != "归纳全部材料" {
		t.Fatal(q, err)
	}
	for _, scope := range []Scope{Digest, ChapterPart, Section, "", Page, Selection} {
		c.Scope = scope
		if _, _, err := c.Expand("{{chapterText}}"); err != ErrMissingValue {
			t.Fatalf("chapter escalation via %s", scope)
		}
	}
}

func TestRecommendedModes(t *testing.T) {
	for _, tc := range []struct {
		scope Scope
		n     int
		want  []Mode
	}{
		{Selection, 120, []Mode{Explain, Translate, CloseRead}},
		{Selection, 121, []Mode{Explain, Summarize, CloseRead}},
		{Page, 2, []Mode{Explain, Summarize, CloseRead}},
		{Chapter, 50, []Mode{Summarize, KeyPoints, Ask}},
	} {
		first, more := RecommendedModes(tc.scope, strings.Repeat("𠀀", tc.n))
		if !slices.Equal(first, tc.want) {
			t.Fatal(first)
		}
		all := append(first, more...)
		slices.Sort(all)
		if len(slices.Compact(all)) != 6 {
			t.Fatal(all)
		}
	}
}
