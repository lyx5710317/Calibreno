package app

import (
	"testing"

	"dalibre/internal/readingstate"
)

func TestNoteGroupsRangesAndSharedPoints(t *testing.T) {
	const (
		span  = "epubcfi(/6/4!/4,/2:1,/2:10)"
		point = "epubcfi(/6/4!/4/2:1)"
	)
	toc := []readerChapter{
		{Label: "上卷"}, {Depth: 1, Href: "a", Label: "归来"},
		{Label: "下卷"}, {Depth: 1, Href: "b", Label: "归来"},
	}
	var shelf readerNotes
	shelf.indexRows([]readingstate.NoteIndex{
		{ChapterHref: "a", Chapter: "归来", Locator: span, Marks: []string{span}},
		{ChapterHref: "a", Chapter: "归来", Locator: span, FromAI: true},
		{ChapterHref: "b", Chapter: "归来", Locator: point},
		{ChapterHref: "b", Chapter: "归来", Locator: point, FromAI: true},
		{FromAI: true, Preset: "people", Preview: "茜"},
		{FromAI: true, Preset: "roles", Preview: "方宁"},
		{FromAI: true, Preset: "report"},
		{FromAI: true, Preset: "timeline"},
	}, toc)
	if !shelf.hasProfiles || !shelf.hasReports || len(shelf.rangeCounts) != 1 || shelf.rangeCounts[span] != 2 {
		t.Fatal("did not distinguish point, duplicate mark and range", shelf.rangeCounts)
	}
	if shelf.items[0].Chapter != "上卷 › 归来" || shelf.items[2].Chapter != "下卷 › 归来" {
		t.Fatal("ambiguous chapter grouped incorrectly")
	}
	shelf.category = noteProfiles
	if len(shelf.matches()) != 2 {
		t.Fatal("both kinds of profile must be visible")
	}
	shelf.query = "方宁"
	if got := shelf.matches(); len(got) != 1 || got[0].Preset != "roles" {
		t.Fatal("profile search", got)
	}
	shelf.query, shelf.category = "", noteReports
	if got := shelf.matches(); len(got) != 1 || got[0].Preset != "report" {
		t.Fatal("report filter", got)
	}
	shelf.category = noteTimeline
	if got := shelf.matches(); !shelf.hasNoteCategory(noteTimeline) || len(got) != 1 || got[0].Preset != "timeline" || reportSection(got[0]).kind != "timeline" {
		t.Fatal("timeline filter", got)
	}
	shelf.showRelated(span)
	if got := shelf.matches(); len(got) != 2 || !got[1].FromAI || shelf.category != 0 {
		t.Fatal("related notes", got)
	}
	shelf.showRelated(point)
	if len(shelf.matches()) != 0 {
		t.Fatal("point is not a quote")
	}
	shelf.indexRows([]readingstate.NoteIndex{{Locator: point, ExtraRanges: []string{span}}, {Locator: span}}, nil)
	if got := shelf.relatedPassage(shelf.items[0]); got != span {
		t.Fatal("secondary passage lost", got)
	}
	shelf.showRelated(span)
	if len(shelf.matches()) != 2 {
		t.Fatal("secondary range missing")
	}
	shelf.category = noteReports
	shelf.indexRows(nil, nil)
	if shelf.hasNoteCategory(noteTimeline) || shelf.hasProfiles || shelf.hasReports || shelf.category != 0 || len(shelf.rangeCounts) != 0 {
		t.Fatal("removed results still indexed")
	}
}
