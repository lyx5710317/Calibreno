package readingtext

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestRangesReadBridge(t *testing.T) {
	ranges := []string{
		"epubcfi(/6/2!/4,/1:0,/1:9)",
		"epubcfi(/6/4[sec^,一]!/4/2[文^]本],/2/1:3,/4/1:30)",
	}
	calls := 0
	eval := func(ctx context.Context, script string) (any, error) {
		calls++
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("missing timeout")
		}
		const prefix = "globalThis.calibrenoReader?.rangesRead("
		var got []string
		if !strings.HasPrefix(script, prefix) || !strings.HasSuffix(script, ")") ||
			json.Unmarshal([]byte(script[len(prefix):len(script)-1]), &got) != nil || !slices.Equal(got, ranges) {
			t.Fatal("unexpected bridge payload", script)
		}
		return true, nil
	}
	if !RangesRead(t.Context(), eval, ranges) || calls != 1 {
		t.Fatal("expected one batch")
	}
	for len(ranges) < 64 {
		ranges = append(ranges, ranges[0])
	}
	if !RangesRead(t.Context(), eval, ranges) || calls != 2 {
		t.Fatal("valid maximum batch rejected")
	}
	if RangesRead(t.Context(), eval, append(ranges, ranges[0])) || calls != 2 {
		t.Fatal("oversized batch reached reader")
	}
}

func TestRangesReadRejectsInvalidBatches(t *testing.T) {
	const span = "epubcfi(/6/2!/4,/1:0,/1:9)"
	if !IsTextRange(span) || !IsTextRange("epubcfi(/6/2[volume^,2]!/4,/1:0,/1:9)") {
		t.Fatal("renderer ranges should include escaped ID assertions")
	}
	eval := func(context.Context, string) (any, error) { t.Fatal("invalid input reached reader"); return true, nil }
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if RangesRead(t.Context(), eval, nil) || RangesRead(t.Context(), nil, []string{span}) ||
		RangesRead(cancelled, eval, []string{span}) {
		t.Fatal("accepted missing or cancelled validation")
	}
	for _, bad := range []string{
		"", "epubcfi(/6/2)", "epubcfi(/6/2!/4/1:0)", "epubcfi(/6/2!/4,/1:0,)",
		"epubcfi(/6/2!/4,/1:0,/6/4!/4/1:9)", "epubcfi(/6/2!/4,/1:0,/1:9,/1:10)",
		"epubcfi(/6/2[\xff]!/4,/1:0,/1:9)", "epubcfi(/6/2[" + strings.Repeat("x", 16384) + "]!/4,/1:0,/1:9)",
	} {
		if IsTextRange(bad) || RangesRead(t.Context(), eval, []string{span, bad}) {
			t.Fatal("accepted invalid range")
		}
	}
}

func TestRangesReadRequiresLiveBoolean(t *testing.T) {
	spans := []string{"epubcfi(/6/2!/4,/1:0,/1:9)"}
	for _, result := range []any{nil, false, "true", 1} {
		if RangesRead(t.Context(), func(context.Context, string) (any, error) { return result, nil }, spans) {
			t.Fatal("unverified batch", result)
		}
	}
	if RangesRead(t.Context(), func(context.Context, string) (any, error) { return true, errors.New("offline") }, spans) {
		t.Fatal("renderer error accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if RangesRead(ctx, func(context.Context, string) (any, error) { cancel(); return true, nil }, spans) {
		t.Fatal("late response accepted")
	}
}
