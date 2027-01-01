//go:build editioncheck

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"dalibre/internal/readingtext"
)

const probeQuotes = "CALIBRENO_PROBE_QUOTES"

// The opening page already contains the English sentence. The Chinese
// quotation occurs only once, across three text nodes in a distant section.
const quoteProbeParagraphs = `<p>calibreno acceptance sample</p><p>天色渐暗，渡船在<em>第二声</em>钟响后离岸。</p>`

func TestEditionQuoteNavigation(t *testing.T) {
	t.Setenv("CALIBRENO_PROBE_CHAPTER", "1")
	t.Setenv(probeQuotes, "1")
	runProcessSamples(t, true)
}

// Exercise the real WebView bridge and the same command queue as a click on
// a citation, using only the local test book, including on Lite.
func checkQuoteNavigation(r *bookReader) error {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	eval := r.evaluate
	type location struct {
		Locator       string
		CanReturn     bool
		CitationError uint64
		Index         int
		Highlighted   bool
	}
	read := func() (location, error) {
		value, err := eval(ctx, `(() => {
			const view = document.querySelector('foliate-view')
			const index = view.lastLocation.index
			const current = view.renderer.getContents().find(x => x.index === index)
			const highlighted = !!current?.overlayer?.element.querySelector('rect')
			return JSON.stringify({...JSON.parse(globalThis.calibrenoReader.snapshot(false)), index, highlighted})
		})()`)
		if err != nil {
			return location{}, err
		}
		raw, ok := value.(string)
		if !ok {
			return location{}, fmt.Errorf("missing quote snapshot: %v", value)
		}
		var state location
		err = json.Unmarshal([]byte(raw), &state)
		return state, err
	}
	start, err := read()
	if err != nil || start.Index != 0 || start.CanReturn || start.Locator == "" {
		return fmt.Errorf("unexpected starting point: %+v, %v", start, err)
	}
	quotes := readingtext.AnswerQuotes("重复“calibreno acceptance sample”，原文“渡船在第二声钟响后离岸”，改写“渡船在第三声钟响后离岸”。")
	if len(quotes) != 3 {
		return fmt.Errorf("expected three quote candidates, got %d", len(quotes))
	}
	hits, err := readingtext.MatchQuotes(ctx, eval, quotes)
	if err != nil {
		return fmt.Errorf("local quote lookup: %w", err)
	}
	src, ok := hits[1]
	if !ok || len(hits) != 1 || src.Text != quotes[1].Text || src.Range == "" {
		return fmt.Errorf("expected only the exact, unique quote: %+v", hits)
	}
	after, err := read()
	if err != nil || after != start {
		return fmt.Errorf("lookup moved the reader: %+v, %v", after, err)
	}

	wait := func(label string, accept func(location) bool) error {
		for {
			at, err := read()
			if err != nil {
				return fmt.Errorf("%s: %w", label, err)
			}
			if accept(at) {
				return nil
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("%s: unexpected location %+v", label, at)
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	// Even a real pair of locators may not be used with altered quote text.
	forged := src
	forged.Text = quotes[2].Text
	mygo.RunOnMain(func() { r.visitQuote(forged) })
	if err := wait("mismatched quotation", func(at location) bool {
		return at.CitationError == start.CitationError+1 && at.Locator == start.Locator && !at.CanReturn && at.Index == 0
	}); err != nil {
		return err
	}
	mygo.RunOnMain(func() { r.visitQuote(src) })
	if err := wait("jump and highlight", func(at location) bool {
		return at.Index == 1 && at.CanReturn && at.Highlighted && at.CitationError == start.CitationError+1
	}); err != nil {
		return err
	}
	mygo.RunOnMain(func() { r.action("returnFromCitation()") })
	if err := wait("return to original reading position", func(at location) bool {
		return at.Index == 0 && !at.CanReturn && !at.Highlighted && at.Locator == start.Locator
	}); err != nil {
		return err
	}
	value, err := eval(ctx, `globalThis.calibrenoReader.findInBook("probe","聲鐘",true,0)`)
	if err != nil {
		return err
	}
	raw, _ := value.(string)
	page, err := decodeFindPage(raw, 0)
	if err != nil || page.Total != 1 || page.Hits[0].Text != "声钟" {
		return fmt.Errorf("folded search: %+v, %v", page, err)
	}
	mygo.RunOnMain(func() { r.find = bookFind{active: true, page: page}; r.visitFind(0) })
	if err := wait("find and highlight", func(at location) bool { return at.Index == 1 && at.CanReturn && at.Highlighted }); err != nil {
		return err
	}
	mygo.RunOnMain(func() { r.closeFind(); r.action("returnFromCitation()") })
	if err := wait("return after find", func(at location) bool { return at.Index == 0 && !at.CanReturn && at.Locator == start.Locator }); err != nil {
		return err
	}
	fmt.Println("offline find, simplified/traditional matching and return verified")
	fmt.Println("unique quotation, duplicate rejection, mismatch guard, highlight and return verified")
	return nil
}
