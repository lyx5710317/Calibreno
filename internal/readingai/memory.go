package readingai

import (
	"iter"
	"regexp"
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

// Treat short follow-ups as references to the last concrete question, never
// as permission to inspect another thread or the book. Drop question filler
// so an unrelated "为什么" cannot outscore a two-character name.
var continuation = regexp.MustCompile(`(?i)^(?:那?[他她它]呢|那?为什么呢?|然后呢|后来呢|继续|再说说|展开说说|详细说说|why|go on|tell me more)[?？!！。.…]*$`)
var questionFiller = regexp.MustCompile(`(?i)为什么|是什么|怎么理解|怎么说|请问|解释一下|请解释|请分析|\b(?:why|what|how|who|is|are|the|does|did|please|explain)\b`)
var correction = regexp.MustCompile(`(?i)^(?:更正|纠正|修正|勘误|我说错了|之前说错了|前面说错了|改口|correction\b|i meant\b)`)

func memoryTerms(question string, recent []Exchange) map[[2]rune]bool {
	question = strings.TrimSpace(question)
	if continuation.MatchString(question) {
		question = ""
		for i := len(recent) - 1; i >= 0; i-- {
			q := strings.TrimSpace(recent[i].Question)
			if q != "" && !continuation.MatchString(q) {
				question = q
				break
			}
		}
	}
	terms := make(map[[2]rune]bool)
	for _, pair := range wordPairs(questionFiller.ReplaceAllString(question, " ")) {
		terms[pair] = true
	}
	return terms
}

// Earlier turns use only the space left after the contiguous recent window.
// Keep the opening exchange for continuity and one relevant exchange for
// names or subjects that were last mentioned outside that window.
func earlierMemory(question string, older, recent []Exchange, remaining int, chat bool) []Exchange {
	if len(older) == 0 || remaining < 4 {
		return nil
	}
	terms := memoryTerms(question, recent)
	// A repeated question and answer costs the same even if a different
	// shortcut produced it or the source numbers have changed.
	key := func(h Exchange) [2]string {
		return [2]string{strings.Join(strings.Fields(h.Question), " "), strings.Join(strings.Fields(h.Answer), " ")}
	}
	inRecent := make(map[[2]string]bool)
	for _, h := range recent {
		inRecent[key(withoutReferences(h))] = true
	}
	var first, related Exchange
	var opening [2]string
	best := 0
	corrected := false
	for _, h := range older {
		h = withoutReferences(h)
		k := key(h)
		if h.Answer == "" || chat && h.Question == "" || inRecent[k] {
			continue
		}
		if first.Answer == "" {
			first, opening = h, k
			continue
		}
		if k == opening && !correction.MatchString(h.Question) {
			continue
		}
		// A reader's explicit correction takes precedence only if their
		// own question names the subject. An assistant mentioning it in an
		// unrelated answer cannot give a correction this priority.
		matches := make(map[[2]rune]bool)
		match := func(text string) {
			for _, pair := range wordPairs(text) {
				if terms[pair] {
					matches[pair] = true
				}
			}
		}
		match(h.Question)
		update := len(matches) > 0 && correction.MatchString(h.Question)
		match(h.Answer)
		// Among explicit updates the last one wins, even if an earlier
		// version repeated more of the wording of the current question.
		if n := len(matches); update || !corrected && n > 0 && n >= best {
			related, best, corrected = h, n, update
		}
	}
	// Resolve chronology before deduplication. In A → B → A the second A
	// supersedes B even when it repeats the opening exchange verbatim.
	if related.Answer != "" {
		size := utf8.RuneCountInString(related.Question) + utf8.RuneCountInString(related.Answer)
		if opening == key(related) || corrected && remaining/2 < min(MaxMemory/2, size) {
			first, related = related, Exchange{}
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
		// Do not cut a short correction down to its preamble just because
		// the answer (often an acknowledgement) has a two-thirds allowance.
		isCorrection := correction.MatchString(h.Question)
		if isCorrection {
			if utf8.RuneCountInString(h.Question) >= limit {
				if i == 1 && corrected {
					// Do not send a stale opening on its own.
					return nil
				}
				continue
			}
		} else {
			qLimit := max(2, limit/3, limit-utf8.RuneCountInString(h.Answer))
			h.Question = excerpt(h.Question, qLimit, terms)
		}
		h.Answer = excerpt(h.Answer, limit-utf8.RuneCountInString(h.Question), terms)
		if h.Question == "…" || h.Answer == "…" && !isCorrection {
			continue
		}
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

// Find the contiguous excerpt covering the most distinct query pairs. A
// repeated name alone cannot outweigh a cluster of relevant details later
// in a long reply. Both ellipses count toward the shared character limit.
func excerpt(text string, limit int, terms map[[2]rune]bool) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	if limit >= 4 && len(terms) > 0 {
		type hit struct {
			pos  int
			pair [2]rune
		}
		var hits []hit
		counts := make(map[[2]rune]int)
		width := limit - 2
		best, start := 0, 0
		for pos, pair := range wordPairs(text) {
			if !terms[pair] {
				continue
			}
			for len(hits) > 0 && pos+2-hits[0].pos > width {
				old := hits[0].pair
				hits = hits[1:]
				counts[old]--
				if counts[old] == 0 {
					delete(counts, old)
				}
			}
			hits = append(hits, hit{pos, pair})
			counts[pair]++
			if len(counts) >= best {
				best = len(counts)
				start = min((hits[0].pos+pos+2-width)/2, len(runes)-limit+1)
			}
		}
		if start > 0 {
			end := start + width
			if end == len(runes)-1 {
				end++
			}
			return boundedExcerpt(runes, start, end)
		}
	}
	return boundedExcerpt(runes, 0, limit-1)
}

// At a cut through a dated or qualified sentence the surviving fragment
// can assert the opposite of the original ("未获准" → "获准"). Retain
// only whole such sentences. An ellipsis alone denotes no safe excerpt.
var qualifiedSentence = regexp.MustCompile(`(?i)[未不没沒無无非否勿]|更正|撤回|[周週][一二三四五六日天]|星期|昨天|今天|明天|次日|翌日|当天|當天|` +
	`[0-9〇零一二三四五六七八九十]+[年月日号號点點时時分秒:]|\b(?:no|not|never|before|after|yesterday|today|tomorrow)\b|n't\b`)

func boundedExcerpt(text []rune, start, end int) string {
	atBoundary := func(i int) bool {
		return i == 0 || i == len(text) || strings.ContainsRune("。！？；.!?;\n", text[i-1])
	}
	cut := func(i int) (int, int) {
		lo, hi := i, i
		for !atBoundary(lo) {
			lo--
		}
		for !atBoundary(hi) {
			hi++
		}
		if lo != hi && qualifiedSentence.MatchString(string(text[lo:hi])) {
			return lo, hi
		}
		return i, i
	}
	_, start = cut(start)
	end, _ = cut(end)
	if start >= end {
		return "…"
	}
	s := string(text[start:end])
	if start != 0 {
		s = "…" + s
	}
	if end != len(text) {
		s += "…"
	}
	return s
}
