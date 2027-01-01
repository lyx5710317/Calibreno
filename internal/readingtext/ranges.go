package readingtext

import (
	"context"
	"encoding/json"
	"regexp"
	"time"
	"unicode/utf8"
)

// Only accept the shape of a renderer-generated text range. In particular
// there is one package path, and both offsets are local to the same document.
// Element ID assertions can contain escaped commas and brackets.
const cfiSteps = `(?:/[1-9][0-9]*(?:\[(?:\^.|[^\[\]^])+\])?)+`

var textRangeCFI = regexp.MustCompile(`^epubcfi\(` + cfiSteps + `!` + cfiSteps + `(?:,` + cfiSteps + `:[0-9]+){2}\)$`)

// IsTextRange distinguishes the renderer's full text ranges from point
// locators. It checks syntax only, not whether the range is still readable.
func IsTextRange(span string) bool {
	return ValidLocator(span) && utf8.ValidString(span) && textRangeCFI.MatchString(span)
}

// RangesRead checks a batch of local source CFIs against the current page
// end in one renderer call. Never substitute a start locator or percentage.
func RangesRead(ctx context.Context, eval Evaluate, ranges []string) bool {
	if eval == nil || ctx.Err() != nil || len(ranges) == 0 || len(ranges) > 64 {
		return false
	}
	for _, span := range ranges {
		if !IsTextRange(span) {
			return false
		}
	}
	data, err := json.Marshal(ranges)
	if err != nil {
		return false
	}
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	value, err := eval(check, "globalThis.calibrenoReader?.rangesRead("+string(data)+")")
	return err == nil && check.Err() == nil && value == true
}
