package readingtext

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MaxQuotes is the largest batch the reader can verify in one local scan.
const MaxQuotes = 8

// Quote is a literal candidate, not evidence until the reader has matched it.
// End is the byte offset just after the closing delimiter in the unmodified answer.
type Quote struct {
	Text string
	End  int
}

// Consume Markdown code, links and escaped delimiters before looking for
// quotations. A number, chapter title or a model-supplied link is not a source.
var quoteToken = regexp.MustCompile(
	"(?s:```.*?(?:```|$)|~~~.*?(?:~~~|$))|``[^`]*``|`[^`]*(?:`|$)|" +
		`\\.|https?://\S+|<[^<>\n]*>|\[[^\[\]\n]*\](?:\([^\n()]*\)|:[^\n]*)?|` +
		`(“[^“”\n]*”|‘[^‘’\n]*’|「[^「」\n]*」|『[^『』\n]*』|"[^"\n]*")`)

// Key ignores layout whitespace for deduplication, retaining the exact
// case, punctuation and spelling that the reader will compare locally.
// An empty key means the candidate cannot be used for matching.
func (q Quote) Key() string { return quoteKey(q.Text) }

func quoteKey(s string) string {
	if len(s) > 120*utf8.UTFMax || !utf8.ValidString(s) || utf8.RuneCountInString(s) > 120 ||
		strings.ContainsAny(s, "\r\n\\`[]<>*_~") || strings.Contains(s, "://") ||
		strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return ""
	}
	// JS \s also includes the byte order mark.
	key := strings.Join(strings.Fields(strings.ReplaceAll(s, "\ufeff", "")), "")
	if utf8.RuneCountInString(key) < 6 || strings.IndexFunc(key, func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsNumber(r)
	}) < 0 {
		return ""
	}
	return key
}

// AnswerQuotes returns the first occurrence of each eligible literal in order.
func AnswerQuotes(answer string) []Quote {
	var quotes []Quote
	seen := make(map[string]bool)
	for offset := 0; offset < len(answer) && len(quotes) < MaxQuotes; {
		match := quoteToken.FindStringSubmatchIndex(answer[offset:])
		if match == nil {
			break
		}
		start := offset + match[0]
		offset += match[1]
		if match[2] < 0 {
			continue
		}
		_, size := utf8.DecodeRuneInString(answer[start:])
		text := strings.TrimSpace(answer[start+size : offset-size])
		key := quoteKey(text)
		if key != "" && !seen[key] {
			seen[key] = true
			quotes = append(quotes, Quote{Text: text, End: offset})
		}
	}
	return quotes
}

// MatchQuotes runs off the UI thread. Only the candidates enter the reader.
// The map is indexed by the original candidate index, not by result order.
func MatchQuotes(ctx context.Context, eval Evaluate, quotes []Quote) (map[int]Fragment, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if eval == nil || len(quotes) == 0 || len(quotes) > MaxQuotes {
		return nil, ErrNoText
	}
	terms := make([]string, len(quotes))
	seen := make(map[string]bool)
	for i, q := range quotes {
		key := q.Key()
		if key == "" || seen[key] {
			return nil, ErrNoText
		}
		seen[key], terms[i] = true, q.Text
	}
	id := rand.Text()
	// Cancelling EvalContext stops only the host wait. The renderer should
	// stop scanning too, without delaying the next question or book close.
	stop := context.AfterFunc(ctx, func() {
		cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, _ = eval(cleanup, fmt.Sprintf("globalThis.calibrenoReader?.cancelQuotes(%q)", id))
	})
	defer stop()
	args, _ := json.Marshal(terms)
	v, err := eval(ctx, fmt.Sprintf("globalThis.calibrenoReader?.matchQuotes(%q,%s)", id, args))
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	raw, _ := v.(string)
	if raw == "" || len(raw) > maxResponse || !utf8.ValidString(raw) {
		return nil, ErrNoText
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return nil, ErrNoText
	}
	found := make(map[int]Fragment)
	ranges := make(map[string]bool)
	for dec.More() {
		var hit struct {
			Index                *int
			Text, Locator, Range string
		}
		if len(found) >= len(terms) || dec.Decode(&hit) != nil || hit.Index == nil {
			return nil, ErrNoText
		}
		i := *hit.Index
		if i < 0 || i >= len(terms) || hit.Text != terms[i] || found[i].Text != "" ||
			ranges[hit.Range] || !quoteLocation(hit.Locator, hit.Range) {
			return nil, ErrNoText
		}
		ranges[hit.Range] = true
		found[i] = Fragment{Text: hit.Text, Locator: hit.Locator, Range: hit.Range}
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim(']') || strings.TrimSpace(raw[dec.InputOffset():]) != "" {
		return nil, ErrNoText
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return found, nil
}

// Compare the point to the start of the range. A simple split on commas
// would mistake commas escaped inside element IDs for endpoint separators.
var quoteRange = regexp.MustCompile(`^epubcfi\((` + cfiSteps + `!` + cfiSteps + `),(` + cfiSteps + `):([0-9]+),(` + cfiSteps + `):([0-9]+)\)$`)

func quoteLocation(point, span string) bool {
	if !ValidLocator(point) || !ValidLocator(span) {
		return false
	}
	m := quoteRange.FindStringSubmatch(span)
	if m == nil || point != "epubcfi("+m[1]+m[2]+":"+m[3]+")" {
		return false
	}
	start, a := strconv.ParseUint(m[3], 10, 32)
	end, b := strconv.ParseUint(m[5], 10, 32)
	return a == nil && b == nil && (m[2] != m[4] || start < end)
}
