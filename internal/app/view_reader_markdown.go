package app

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"dalibre/internal/app/theme"
	"dalibre/internal/readingtext"
)

var assistantCitation = regexp.MustCompile(`\[([0-9]{1,9})\]`)

// Older reports often start with a single bold title and a soft break.
// Separate the title for display, preserving the source for copying and notes.
func readingMarkdown(text string, count int) string {
	if first, rest, ok := strings.Cut(text, "\n"); ok && !strings.HasPrefix(rest, "\n") {
		title := strings.TrimSpace(first)
		if len(title) > 4 && strings.HasPrefix(title, "**") && strings.HasSuffix(title, "**") && strings.Count(title, "**") == 2 {
			text = first + "\n\n" + rest
		}
	}
	return assistantCitation.ReplaceAllStringFunc(text, func(s string) string {
		id, _ := strconv.Atoi(s[1 : len(s)-1])
		if id < 1 || id > count {
			return s
		}
		return fmt.Sprintf(`[【%d】](#source-%d)`, id, id)
	})
}

// Only local fragments from the reviewed request are navigable. A note
// uses its own sources even after the conversation has been deleted.
func renderReadingAnswer(c *ui.Context, text string, sources []readingtext.Fragment, visit func(readingtext.Fragment)) {
	renderLinkedAnswer(c, text, readingMarkdown(text, len(sources)), "#source-", sources, visit)
}

// Book-file replies supply their own verified links. Keep model-authored
// numbers and Markdown links separate from application-generated anchors.
func renderLinkedAnswer(c *ui.Context, text, markup, prefix string, sources []readingtext.Fragment, visit func(readingtext.Fragment)) {
	const body = 14
	style := markdown.Theme{FontSize: body, LineHeight: 1.6, Link: pal().TextAccent, LinkWeight: 600,
		BlockSpacing: float32(theme.Space12) / body, ItemSpacing: float32(theme.Space6) / body}
	for level, size := range []float32{18, 17, 16, 15, 14, 14} {
		style.Headings[level] = markdown.HeadingStyle{Size: size / body, Weight: 600,
			Top: float32(theme.Space16) / body, Bottom: float32(theme.Space6) / body}
	}
	md := markdown.View(c.Key("markdown"), markup, &markdown.Options{
		Theme: &style,
		OnLink: func(url string) {
			idText, ok := strings.CutPrefix(url, prefix)
			if !ok {
				return
			}
			id, err := strconv.Atoi(idText)
			if err == nil && id >= 1 && id <= len(sources) {
				visit(sources[id-1])
			}
		},
	})
	if !strings.Contains(text, "\n") && len(text) < 1024 {
		md.Label(text)
	}
}
