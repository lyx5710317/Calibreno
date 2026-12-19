package readingtext

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestSearchTerms(t *testing.T) {
	terms, err := SearchTerms("  Jean    Valjean、冉阿让，jean valjean; 24601")
	if err != nil || !slices.Equal(terms, []string{"Jean Valjean", "冉阿让", "24601"}) {
		t.Fatal(terms, err)
	}
	for _, query := range []string{"，，", strings.Repeat("𠀀", 65), "a,b,c,d,e,f,g,h,i"} {
		if _, err := SearchTerms(query); !errors.Is(err, ErrSearchTerms) {
			t.Fatal(query, err)
		}
	}
	if terms, err := SearchTerms(" "); err != nil || len(terms) != 0 || terms == nil {
		t.Fatal(terms, err)
	}
}

func TestSearchRejectsInvalidMaterial(t *testing.T) {
	const source = `{"section":1,"text":"船夫","locator":"epubcfi(/6/2)","range":"epubcfi(/6/2!/4,/2:0,/2:2)"}`
	const good = `{"boundary":"epubcfi(/6/2)","through":1,"sources":[` + source + `]}`
	result := good
	eval := func(_ context.Context, script string) (any, error) {
		if !strings.Contains(script, `["船夫"],false)`) {
			t.Fatal(script)
		}
		return result, nil
	}
	hits, err := Search(t.Context(), eval, "船夫", false)
	if err != nil || len(hits.Sources) != 1 {
		t.Fatal(hits, err)
	}
	for _, result = range []string{
		"null", "{}", strings.Replace(good, "boundary", "unknown", 1),
		strings.Replace(good, `"section":1`, `"section":2`, 1),
		strings.Replace(good, `"section":1`, `"section":0`, 1),
		strings.Replace(good, `"range"`, `"other"`, 1),
		strings.Replace(good, "船夫", strings.Repeat("字", 513), 1),
		strings.Replace(good, source, source+","+source, 1),
		strings.Replace(good, `"through"`, `"whole":true,"through"`, 1),
	} {
		if _, err := Search(t.Context(), eval, "船夫", false); !errors.Is(err, ErrNoText) {
			t.Fatal(result, err)
		}
	}
	if WithinReadBoundary(t.Context(), nil, hits.Boundary) {
		t.Fatal("accepted missing verification")
	}
}

func TestSearchCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var stopped bool
	eval := func(c context.Context, script string) (any, error) {
		if strings.Contains(script, ".cancelSearch(") {
			stopped = c.Err() == nil
			return nil, nil
		}
		cancel()
		return `{"whole":true,"through":1}`, nil
	}
	if _, err := Search(ctx, eval, "", true); !errors.Is(err, context.Canceled) || !stopped {
		t.Fatal(err, stopped)
	}
}
