//go:build !lite

package app

import (
	"strings"
	"testing"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingai"
)

func TestDocumentChapterPresetsUseVisibleHierarchy(t *testing.T) {
	var r bookReader
	r.state.TOC = []readerChapter{
		{Label: "上卷"},
		{Label: "第一部", Depth: 1},
		{Label: "第一章", Depth: 2, Href: "private/a.xhtml#first"},
		{Label: "下卷"},
		{Label: "第一部", Depth: 1},
		{Label: "  第一章\n", Depth: 2, Href: "private/b.xhtml#first"},
		{Label: "第二章\n 归来", Depth: 2, Href: "private/b.xhtml#next"},
	}
	r.tools.panel, r.tools.inBook = sectionAI, true
	for _, id := range []string{"chapter", "foreshadow", "annotate"} {
		r.state.ActiveHref = "private/b.xhtml#first"
		r.applyQuickPrompt(id)
		draft := r.tools.question
		const name = "下卷 › 第一部 › 第一章"
		if draft != bookPrompt(id, name) || strings.Contains(draft, "private") || r.tools.pending != nil || r.tools.cancel != nil {
			t.Fatalf("%s should insert only the visible hierarchy, got %q", id, draft)
		}
		if title := conversationTitle(draft); title != shortReadingTitle(name+" · "+promptLabel(id)) {
			t.Fatalf("unexpected history title %q", title)
		}
		r.state.ActiveHref = "private/b.xhtml#next"
		if r.tools.question != draft || r.documentPrompt(id) != bookPrompt(id, "第二章 归来") {
			t.Fatal("page turn changed a draft or added unnecessary context to a unique title")
		}
	}
	for _, id := range []string{"book", "people", "roles"} {
		if got := r.documentPrompt(id); got != bookPrompt(id, "") || strings.Contains(got, "第二章") {
			t.Fatalf("chapter leaked into %s", id)
		}
	}
}

func TestDocumentChapterAmbiguityLeavesEditablePlaceholder(t *testing.T) {
	active := readerChapter{Label: "第一章", Href: "private/a", Depth: 1}
	other := readerChapter{Label: "第一章", Href: "private/b", Depth: 1}
	group := readerChapter{Label: "上卷"}
	for _, tc := range []struct {
		name string
		href string
		toc  []readerChapter
	}{
		{"no match", "unknown", []readerChapter{active}},
		{"missing position", "", []readerChapter{group}},
		{"empty label", active.Href, []readerChapter{{Href: active.Href, Label: "\n\t "}}},
		{"same target", active.Href, []readerChapter{active, {Label: "第二章", Href: active.Href}}},
		{"same breadcrumb", active.Href, []readerChapter{group, active, group, other}},
		{"blank sibling parent", active.Href, []readerChapter{group, other, {Label: " "}, active}},
		{"no parent", active.Href, []readerChapter{active, other}},
		{"over budget", active.Href, []readerChapter{{Href: active.Href, Label: strings.Repeat("卷", readingai.MaxQuestion)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r bookReader
			r.state.TOC, r.state.ActiveHref = tc.toc, tc.href
			r.tools.panel, r.tools.inBook = sectionAI, true
			r.applyQuickPrompt("chapter")
			draft := r.tools.question
			if draft != bookPrompt("chapter", "") {
				t.Fatalf("ambiguous title guessed as %q", draft)
			}
			edited := strings.Replace(draft, "【"+locales.ReadingBookChapter()+"】", "下卷 第一章", 1)
			r.tools.onQuestionEdit(draft, edited)
			if r.tools.question != bookPrompt("chapter", "下卷 第一章") || r.tools.pending != nil {
				t.Fatal("manual choice was replaced or sent")
			}
		})
	}
}
