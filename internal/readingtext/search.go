package readingtext

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const MaxHits = 12

var ErrSearchTerms = errors.New("invalid search terms")

// Blank input explicitly requests a distributed sample of the selected scope.
// Comma-delimited phrases allow aliases and names containing spaces.
func SearchTerms(query string) ([]string, error) {
	terms := []string{}
	seen := map[string]bool{}
	for _, part := range strings.FieldsFunc(query, func(r rune) bool { return strings.ContainsRune(",，、;；\n", r) }) {
		s := strings.Join(strings.Fields(part), " ")
		key := strings.ToLower(s)
		if s == "" || seen[key] {
			continue
		}
		if !utf8.ValidString(s) || utf8.RuneCountInString(s) > 64 || len(terms) >= 8 {
			return nil, ErrSearchTerms
		}
		seen[key] = true
		terms = append(terms, s)
	}
	if len(terms) == 0 && strings.TrimSpace(query) != "" {
		return nil, ErrSearchTerms
	}
	return terms, nil
}

type Evidence struct {
	Sources        []Fragment
	Boundary       string
	Through        int
	Whole, Partial bool
}

// Search uses a private id per task. Stopping an old scan cannot cancel a
// later one. EvalContext cancellation alone only stops the host's wait.
func Search(ctx context.Context, eval Evaluate, query string, whole bool) (Evidence, error) {
	terms, err := SearchTerms(query)
	if err != nil {
		return Evidence{}, err
	}
	if err := ctx.Err(); err != nil {
		return Evidence{}, err
	}
	if eval == nil {
		return Evidence{}, ErrNoText
	}
	id := rand.Text()
	args, _ := json.Marshal(terms)
	v, err := eval(ctx, fmt.Sprintf("globalThis.calibrenoReader?.searchBook(%q,%s,%t)", id, args, whole))
	if ctx.Err() != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, _ = eval(cleanup, fmt.Sprintf("globalThis.calibrenoReader?.cancelSearch(%q)", id))
		return Evidence{}, ctx.Err()
	}
	if err != nil {
		return Evidence{}, err
	}
	raw, _ := v.(string)
	var result Evidence
	if raw == "" || len(raw) > maxResponse || !utf8.ValidString(raw) || json.Unmarshal([]byte(raw), &result) != nil ||
		result.Whole != whole || result.Through < 1 || len(result.Sources) > MaxHits ||
		(!whole && !ValidLocator(result.Boundary)) || (whole && result.Boundary != "") {
		return Evidence{}, ErrNoText
	}
	seen := map[string]bool{}
	for _, src := range result.Sources {
		if !src.Valid() || src.Section < 1 || src.Section > result.Through || src.Range == "" || seen[src.Range] ||
			src.Quote != "" || src.Chapter != "" || utf8.RuneCountInString(src.Text) > 512 {
			return Evidence{}, ErrNoText
		}
		seen[src.Range] = true
	}
	return result, nil
}

func WithinReadBoundary(ctx context.Context, eval Evaluate, locator string) bool {
	if !ValidLocator(locator) || eval == nil || ctx.Err() != nil {
		return false
	}
	arg, _ := json.Marshal(locator)
	check, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	value, err := eval(check, "globalThis.calibrenoReader?.withinReadBoundary("+string(arg)+")")
	return err == nil && check.Err() == nil && value == true
}
