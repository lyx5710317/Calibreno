package readingai

import (
	"iter"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxMemory counts question and answer runes within the MaxHistory limit.
const MaxMemory = 1200

// WithPriorContext attaches one earlier exchange to the final answer for an
// explicitly selected chapter. The app verifies the previous turn's scope
// and permissions. No locations, old sources or old reference numbers travel.
func (p *Prepared) WithPriorContext(h Exchange) (*Prepared, error) {
	if p == nil || p.historyScope != Chapter || len(p.view.History) != 0 || len(p.view.Memory) != 0 ||
		!validReadingExchange(h) {
		return nil, ErrInput
	}
	next := *p
	next.view.Memory = earlierMemory(p.view.Question, []Exchange{h}, nil, MaxMemory, false)
	if len(next.view.Memory) == 0 {
		return nil, ErrInput
	}
	return &next, nil
}

func validReadingExchange(h Exchange) bool {
	switch h.Mode {
	case "", Ask, Explain, Summarize, Translate, CloseRead, KeyPoints, Characters, Outline, Report:
		return utf8.ValidString(h.Question) && utf8.RuneCountInString(h.Question) <= MaxQuestion &&
			strings.TrimSpace(h.Answer) != "" && utf8.ValidString(h.Answer)
	}
	return false
}

// Earlier turns use only the space left after the contiguous recent window.
// Keep the opening exchange for continuity and one relevant exchange for
// names or subjects that were last mentioned outside that window.
func earlierMemory(question string, older, recent []Exchange, remaining int, chat bool) []Exchange {
	if len(older) == 0 || remaining < 4 {
		return nil
	}
	terms := make(map[[2]rune]bool)
	for _, pair := range wordPairs(question) {
		terms[pair] = true
	}
	// A repeated question and answer costs the same even if a different
	// shortcut produced it or the source numbers have changed.
	key := func(h Exchange) [2]string { return [2]string{h.Question, h.Answer} }
	seen := make(map[[2]string]bool)
	for _, h := range recent {
		seen[key(withoutReferences(h))] = true
	}
	var first, related Exchange
	best := 0
	for _, h := range older {
		h = withoutReferences(h)
		if h.Answer == "" || chat && h.Question == "" || seen[key(h)] {
			continue
		}
		if first.Answer == "" {
			first = h
			seen[key(h)] = true
			continue
		}
		// Count each matching pair only once. On ties prefer a later turn,
		// which may have corrected an earlier assumption.
		matches := make(map[[2]rune]bool)
		for _, text := range []string{h.Question, h.Answer} {
			for _, pair := range wordPairs(text) {
				if terms[pair] {
					matches[pair] = true
				}
			}
		}
		if n := len(matches); n > 0 && n >= best {
			related, best = h, n
		}
	}
	var memory []Exchange
	for i, h := range []Exchange{first, related} {
		if h.Answer == "" || remaining < 4 {
			break
		}
		limit := min(remaining, MaxMemory/2)
		if i == 0 && related.Answer != "" && remaining >= 8 {
			// A long opening must not crowd out the matching excerpt.
			size := utf8.RuneCountInString(related.Question) + utf8.RuneCountInString(related.Answer)
			limit = min(limit, remaining-min(remaining/2, size))
		}
		h.Question = excerpt(h.Question, max(2, limit/3), terms)
		h.Answer = excerpt(h.Answer, limit-utf8.RuneCountInString(h.Question), terms)
		if len(memory) != 0 && key(h) == key(memory[0]) {
			continue
		}
		memory = append(memory, h)
		remaining -= utf8.RuneCountInString(h.Question) + utf8.RuneCountInString(h.Answer)
	}
	return memory
}

func withoutReferences(h Exchange) Exchange {
	clean := func(text string) string {
		if strings.Contains(text, "[") {
			text = citation.ReplaceAllString(text, "")
		}
		return strings.TrimSpace(text)
	}
	h.Question = clean(h.Question)
	h.Answer = clean(h.Answer)
	return h
}

// Adjacent letters or digits work for names even without word separators.
// Positions count Unicode code points, like the preview budgets.
func wordPairs(text string) iter.Seq2[int, [2]rune] {
	return func(yield func(int, [2]rune) bool) {
		var prev rune
		pos := 0
		for _, ch := range text {
			if unicode.IsLetter(ch) || unicode.IsDigit(ch) {
				ch = unicode.ToLower(ch)
				if prev != 0 && !yield(pos-1, [2]rune{prev, ch}) {
					return
				}
				prev = ch
			} else {
				prev = 0
			}
			pos++
		}
	}
}

// Preserve the relevant phrase even near the end of an older answer.
func excerpt(text string, limit int, terms map[[2]rune]bool) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	if limit >= 4 {
		for pos, pair := range wordPairs(text) {
			if terms[pair] {
				start := min(pos-(limit-4)/2, len(runes)-limit+1)
				if start <= 0 {
					break
				}
				if start+limit-1 == len(runes) {
					return "…" + string(runes[start:])
				}
				return "…" + string(runes[start:start+limit-2]) + "…"
			}
		}
	}
	return string(runes[:limit-1]) + "…"
}
