package readingai

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// FocusFollowUp makes a request-local excerpt only for a follow-up on the
// same original material. The caller must check that the history matches:
// Exchange deliberately contains no local scope, permissions or locators.
func (p *Prepared) FocusFollowUp() (*Prepared, bool) {
	if p == nil || p.chat || p.historyScope != "" || p.view.Mode != Ask || p.view.Requests != 1 || len(p.view.History) == 0 ||
		len(p.view.Sources) != 1 || len(p.locations) != 1 {
		return p, false
	}
	source, original := p.view.Sources[0], p.locations[0]
	const window, margin = 1500, 150
	if original.Quote != "" || original.Section != 0 || original.Text != source.Text ||
		utf8.RuneCountInString(source.Text) < 2700 || wideQuestion.MatchString(p.view.Question) {
		return p, false
	}
	start, end, ok := quotedSpan(p.view.Question, source.Text)
	if !ok || end-start > window-2*margin {
		return p, false
	}

	// Extend out to nearby sentence boundaries without cutting the anchor.
	// Very long sentences may still be partial, as disclosed to the model.
	text := []rune(source.Text)
	left := min(max(0, (start+end-window)/2), len(text)-window)
	right := left + window
	for i := left; i >= max(0, left-margin); i-- {
		if i == 0 || strings.ContainsRune("。！？!?.\n", text[i-1]) {
			left = i
			break
		}
	}
	for i := right; i <= min(len(text), right+margin); i++ {
		if i == len(text) || strings.ContainsRune("。！？!?.\n", text[i-1]) {
			right = i
			break
		}
	}
	focused := *p
	focused.view = p.Preview()
	focused.view.Sources[0].Text = string(text[left:right])
	focused.system += "本轮只提供引文附近的连续节选，两端可能不完整。仅依此处原文回答，不能假定已看到全文，超出节选的内容请说明依据不足。"
	// Keep the original source for local navigation, note identity and
	// matching the next follow-up. Only the preview and payload get trimmed.
	return &focused, true
}

// A quoted phrase in a request for wider evidence is not a local anchor.
var wideQuestion = regexp.MustCompile("(?i)全[部篇文章节節书書]|整[个個篇段章节節本部]|本[章书書文]|完整|所有|其他[处處章节節段]|其他地方|[别別]处|別處|通篇|跨章|章[节節]|前文|[后後]文|" +
	"总结|總結|概括|摘要|归纳|歸納|翻[译譯]|[译譯][成为為]|大[纲綱]|伏[笔筆]|[统統][计計]|[几幾]次|人物关系|人物關係|[对對]照|比[较較]|" +
	"\\b(all|whole|entire|full|complete|chapter|book|elsewhere|throughout|across|overall|every|outline|compare|overview|count|how often|how many|summar\\w*|translat\\w*)\\b")

// quotedSpan accepts only balanced, literal, unambiguous anchors. Index and
// LastIndex also detect overlapping matches such as "aaa" inside "aaaa".
func quotedSpan(question, source string) (int, int, bool) {
	pairs := map[rune]rune{'“': '”', '‘': '’', '「': '」', '『': '』', '"': '"', '\'': '\''}
	q := []rune(question)
	left, right := len(source), 0
	var close rune
	var first int
	for i, ch := range q {
		if (ch == '\'' || ch == '’') && i > 0 && i+1 < len(q) && unicode.Is(unicode.Latin, q[i-1]) && unicode.Is(unicode.Latin, q[i+1]) {
			continue
		}
		if close != 0 && ch == close {
			quote := string(q[first:i])
			if strings.TrimSpace(quote) == "" {
				return 0, 0, false
			}
			at := strings.Index(source, quote)
			if at < 0 || at != strings.LastIndex(source, quote) {
				return 0, 0, false
			}
			left, right = min(left, at), max(right, at+len(quote))
			close = 0
		} else if end, ok := pairs[ch]; ok {
			if close != 0 {
				return 0, 0, false
			}
			first, close = i+1, end
		} else if strings.ContainsRune("”’」』", ch) {
			return 0, 0, false
		}
	}
	if close != 0 || right == 0 {
		return 0, 0, false
	}
	return utf8.RuneCountInString(source[:left]), utf8.RuneCountInString(source[:right]), true
}
