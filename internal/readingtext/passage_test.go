package readingtext

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const one = `{"chapter":"Chapter","text":"word","locator":"epubcfi(/6/2)","part":0,"parts":1}`

func TestReadSelectionAndPreserveCitations(t *testing.T) {
	parts, err := Read(t.Context(), func(_ context.Context, script string) (any, error) {
		if script != "globalThis.calibrenoReader?.passage(false,0)" {
			t.Fatal(script)
		}
		return one, nil
	}, false, 0)
	if err != nil || len(parts) != 1 {
		t.Fatalf("selection %v %v", parts, err)
	}
	data, err := json.Marshal(parts[0].Fragment)
	if err != nil || string(data) != `{"Chapter":"Chapter","Locator":"epubcfi(/6/2)","Text":"word"}` {
		t.Fatalf("changed saved reference %s %v", data, err)
	}
}

func TestSectionSnapshot(t *testing.T) {
	calls := 0
	first := strings.Replace(one, `"parts":1`, `"parts":2`, 1)
	last := strings.Replace(first, `"part":0`, `"part":1`, 1)
	parts, err := Read(t.Context(), func(_ context.Context, script string) (any, error) {
		calls++
		if script != "globalThis.calibrenoReader?.passage(true,-1)" {
			t.Fatal(script)
		}
		return "[" + first + "," + last + "]", nil
	}, true, -1)
	if calls != 1 || err != nil || len(parts) != 2 || parts[1].Part != 1 {
		t.Fatalf("section %d %v %v", calls, parts, err)
	}
	for _, s := range []string{"", "null", "[]", "[{}]", "[" + one, "[" + one + "]{}", "[" + strings.Replace(one, `"part":0,`, "", 1) + "]",
		"[" + strings.Replace(one, "epubcfi(/6/2)", "epubcfi()", 1) + "]", "[" + first + "]", "[" + last + "," + first + "]", "[" + first + "," + first + "]",
		"[" + first + "," + strings.ReplaceAll(last, "Chapter", "other") + "]", "[" + strings.Replace(one, "epubcfi(/6/2)", "https://example.org", 1) + "]",
		"[" + strings.Replace(one, "word", "  ", 1) + "]", "[" + strings.Replace(one, "word", strings.Repeat("x", MaxText+1), 1) + "]", strings.Repeat("x", maxResponse+1)} {
		if got, err := decode(s, -1); got != nil || !errors.Is(err, ErrNoText) {
			t.Fatalf("invalid section accepted, length %d", len(s))
		}
	}
	for _, s := range []string{`{"tooLong":true}`, "[" + strings.Repeat(one+",", MaxParts) + one + "]"} {
		if _, err := decode(s, -1); !errors.Is(err, ErrTooLong) {
			t.Fatal("missing chapter limit")
		}
	}
	if _, err := decode(strings.Replace(one, `"part":0,`, "", 1), 0); err == nil {
		t.Fatal("missing part accepted")
	}
	if _, err := decode(one, 1); err == nil {
		t.Fatal("wrong page accepted")
	}
	if _, err := decode(strings.Replace(one, "word", strings.Repeat("\U00020000", MaxText), 1), 0); err != nil {
		t.Fatal(err)
	}
}

func TestReadCancelledOrInvalid(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	never := func(context.Context, string) (any, error) { t.Fatal("unexpected bridge call"); return nil, nil }
	if _, err := Read(ctx, never, false, -1); err == nil {
		t.Fatal("batch selection allowed")
	}
	if _, err := Read(ctx, never, true, -2); err == nil {
		t.Fatal("invalid part allowed")
	}
	_, err := Read(ctx, func(context.Context, string) (any, error) { cancel(); return one, nil }, false, 0)
	if !errors.Is(err, context.Canceled) {
		t.Fatal("late result accepted")
	}
	if _, err := Read(ctx, never, false, 0); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled request evaluated")
	}
}

func TestReadPageBoundedAndExplicit(t *testing.T) {
	var calls int
	response := strings.Replace(one, `"part":0`, `"part":0,"fraction":0,"href":"ch.xhtml"`, 1)
	read := func(ctx context.Context, script string) (any, error) {
		calls++
		if script != "globalThis.calibrenoReader?.visiblePage()" {
			t.Fatal(script)
		}
		return response, nil
	}
	page, err := ReadPage(t.Context(), read)
	if err != nil || len(page) != 1 || page[0].Href != "ch.xhtml" || page[0].Fraction == nil || *page[0].Fraction != 0 {
		t.Fatal(page, err)
	}
	for _, bad := range []string{"null", `{"tooLong":true}`, strings.Replace(response, `"fraction":0`, `"fraction":1.5`, 1), strings.Replace(response, `"parts":1`, `"parts":2`, 1)} {
		response = bad
		if _, err := ReadPage(t.Context(), read); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ReadPage(ctx, read); err != context.Canceled || calls != 5 {
		t.Fatal("fallback read or late call", calls, err)
	}
}
