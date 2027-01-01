package app

import (
	"bufio"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/readingstate"
	"dalibre/internal/readingtext"
)

// Sort by the numeric start path, so /10 follows /2. Ignore escaped ID
// assertions for ordering only. A range's end never identifies its chapter.
var noteCFIAssertion = regexp.MustCompile(`\[(?:\^.|[^\[\]^])*\]`)

func notePosition(locator string) []int {
	if !readingtext.ValidLocator(locator) {
		return nil
	}
	path := noteCFIAssertion.ReplaceAllString(locator[len("epubcfi("):len(locator)-1], "")
	if common, endpoints, ok := strings.Cut(path, ","); ok {
		start, _, _ := strings.Cut(endpoints, ",")
		path = common + start
	}
	steps := strings.FieldsFunc(path, func(c rune) bool { return c == '/' || c == '!' || c == ':' })
	out := make([]int, len(steps))
	for i, step := range steps {
		v, err := strconv.Atoi(step)
		if err != nil || v < 0 {
			return nil
		}
		out[i] = v
	}
	return out
}

type noteReportSection struct {
	kind, title string
}

func reportSection(row readingstate.NoteIndex) noteReportSection {
	switch row.Preset {
	case "timeline":
		return noteReportSection{"timeline", locales.ReadingBookTimeline()}
	case "report":
		return noteReportSection{"report", locales.ReadingBookReport()}
	case "book":
		return noteReportSection{"book", locales.ReadingBookTitle()}
	case "people", "roles":
		return noteReportSection{"profiles", locales.ReadingProfiles()}
	}
	if strings.TrimSpace(row.Chapter) != "" {
		return noteReportSection{"chapter", row.Chapter}
	}
	return noteReportSection{"other", locales.ReadingBookNotes()}
}

// Plan using the filtered index, keeping only one decoded body at a time.
// A map by chapter alone would merge a chapter named like a report section.
func orderedReportRows(rows []readingstate.NoteIndex) []*readingstate.NoteIndex {
	type entry struct {
		row      *readingstate.NoteIndex
		position []int
	}
	var chapters []entry
	var overview, summary, timeline, profiles, other []*readingstate.NoteIndex
	for i := range rows {
		row := &rows[i]
		switch reportSection(*row).kind {
		case "report":
			overview = append(overview, row)
		case "book":
			summary = append(summary, row)
		case "timeline":
			timeline = append(timeline, row)
		case "profiles":
			profiles = append(profiles, row)
		case "chapter":
			chapters = append(chapters, entry{row, notePosition(row.Locator)})
		default:
			other = append(other, row)
		}
	}
	slices.SortStableFunc(chapters, func(a, b entry) int {
		if len(a.position) == 0 || len(b.position) == 0 {
			return len(b.position) - len(a.position)
		}
		return slices.Compare(a.position, b.position)
	})
	ordered := make([]*readingstate.NoteIndex, 0, len(rows))
	ordered = append(ordered, overview...)
	ordered = append(ordered, summary...)
	ordered = append(ordered, timeline...)
	ordered = append(ordered, profiles...)
	var names []string
	groups := make(map[string][]*readingstate.NoteIndex)
	for _, e := range chapters {
		name := e.row.Chapter
		if groups[name] == nil {
			names = append(names, name)
		}
		groups[name] = append(groups[name], e.row)
	}
	for _, name := range names {
		ordered = append(ordered, groups[name]...)
	}
	return append(ordered, other...)
}

func reportNoteLabel(n readingstate.NoteData) string {
	var labels []string
	if len(n.Marks) > 0 {
		labels = append(labels, markStyleLabel(n.MarkStyle))
	}
	if n.Answer != "" {
		labels = append(labels, locales.ReadingAiNotes())
	} else if n.Body != "" || n.Thoughts != "" {
		labels = append(labels, locales.ReadingNotePersonal())
	}
	return strings.Join(labels, " · ")
}

func writeNoteReport(w *bufio.Writer, rows []readingstate.NoteIndex, load func(readingstate.Item) (readingstate.NoteData, error)) error {
	if len(rows) == 1 {
		n, err := load(rows[0].Item)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, "\n"+noteMarkdown(rows[0].Title, n))
		return err
	}
	var section noteReportSection
	// Use the full CFI of every source, including non-primary sources. The
	// report uses only local numbering and never writes the underlying CFI.
	related := make(map[string][]int)
	var shared []string
	var titles []string
	for i, row := range orderedReportRows(rows) {
		n, err := load(row.Item)
		if err != nil {
			return err
		}
		if s := reportSection(*row); s != section {
			section = s
			fmt.Fprintln(w, "\n## "+noteHeading(s.title))
		}
		title := fmt.Sprintf("%d. %s", i+1, noteHeading(row.Title))
		// Prevent Markdown parsers from treating a leading "1." in the
		// cross-reference list as a nested ordered list.
		titles = append(titles, "**"+title+"**")
		var out strings.Builder
		fmt.Fprintln(&out, "\n### "+title)
		if label := reportNoteLabel(n); label != "" {
			fmt.Fprintln(&out, "\n**"+label+"**")
		}
		writeNoteContent(&out, n, row.Chapter, true)
		if _, err := w.WriteString(out.String()); err != nil {
			return err
		}
		for _, src := range n.Sources {
			if !readingtext.IsTextRange(src.Range) {
				continue
			}
			ids := related[src.Range]
			if len(ids) > 0 && ids[len(ids)-1] == i {
				continue
			}
			if len(ids) == 1 {
				shared = append(shared, src.Range)
			}
			related[src.Range] = append(ids, i)
		}
	}
	if len(shared) > 0 {
		fmt.Fprintln(w, "\n## "+locales.ReadingRelatedNotes()+"\n")
		for _, span := range shared {
			var group []string
			for _, index := range related[span] {
				group = append(group, titles[index])
			}
			fmt.Fprintln(w, "- "+strings.Join(group, " ↔ "))
		}
	}
	return nil
}
