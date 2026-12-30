//go:build !lite

package app

import (
	"slices"
	"strings"
	"testing"

	"dalibre/internal/mcp"
	"dalibre/internal/plugin"
)

// TestActionsForAgents runs actions as an agent does: forms answered
// ahead, and nothing written until it says to apply.
func TestActionsForAgents(t *testing.T) {
	a := actionsApp(t)
	h := mcpHost{a}
	ctx := t.Context()
	infos := h.Actions(ctx)
	if len(infos) != 5 || infos[0].ID != "find" || infos[0].Title != "Find duplicates" || infos[1].MinBooks != 2 || !infos[3].ChangesBooks || infos[0].ChangesBooks {
		t.Fatalf("actions %+v", infos)
	}
	// A form nobody answered says what it asks.
	_, err := h.RunAction(ctx, mcp.ActionRun{Plugin: "com.example.dups", Action: "find"})
	if errKind(err) != plugin.KindInvalid || !strings.Contains(err.Error(), "by (select: author | title), strict (toggle)") {
		t.Fatalf("no answers: %v", err)
	}
	out, err := h.RunAction(ctx, mcp.ActionRun{Plugin: "com.example.dups", Action: "find", Answers: map[string]any{"by": "author", "strict": true}})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Groups) != 1 || out.Groups[0].Title != "Liu Cixin" || len(out.Groups[0].Books) != 2 || out.Groups[0].Books[0].Title == "" || out.Message != "Compared by author" {
		t.Fatalf("found %+v", out)
	}
	if a.act.results != nil {
		t.Error("an agent's run changed what the window shows")
	}

	// Changes are returned, and written only with apply.
	dune := bookID(t, a, "Dune")
	run := mcp.ActionRun{Plugin: "com.example.dups", Action: "tag", Books: []int64{dune}}
	if out, err = h.RunAction(ctx, run); err != nil {
		t.Fatal(err)
	}
	if out.Applied || len(out.Changes) != 1 || out.Changes[0].Book.Title != "Dune" || len(out.Changes[0].Changes) != 2 ||
		out.Changes[0].Changes[0] != (mcp.FieldChange{Field: "tags", From: "Classics, Science Fiction", To: "Classics, Science Fiction, Checked"}) {
		t.Fatalf("dry run %+v", out)
	}
	a.reload(nil)
	if slices.Contains(a.byID[dune].Tags, "Checked") {
		t.Fatal("a dry run wrote")
	}
	run.Apply = true
	if out, err = h.RunAction(ctx, run); err != nil {
		t.Fatal(err)
	}
	if !out.Applied || len(out.Changed) != 1 || out.Changed[0].ID != dune || !slices.Contains(a.byID[dune].Tags, "Checked") {
		t.Fatalf("applied %+v; tags %v", out, a.byID[dune].Tags)
	}

	// Files: named before, added with apply.
	merge := mcp.ActionRun{Plugin: "com.example.tidy", Action: "merge", Books: []int64{dune, bookID(t, a, "Piranesi")}}
	before := len(a.books)
	if out, err = h.RunAction(ctx, merge); err != nil || len(out.Files) != 1 || out.Files[0].Format != "EPUB" || len(a.books) != before {
		t.Fatalf("dry merge %+v %v", out, err)
	}
	merge.Apply = true
	if out, err = h.RunAction(ctx, merge); err != nil || len(out.Added) != 1 || out.Added[0].Title != "Merged" || len(a.books) != before+1 {
		t.Fatalf("merge %+v %v", out, err)
	}

	// What is wrong with the call isn't the plugin's error.
	for _, bad := range []mcp.ActionRun{
		{Plugin: "nope", Action: "find"}, {Plugin: "com.example.dups", Action: "nope"},
		{Plugin: "com.example.tidy", Action: "merge", Books: []int64{dune}}, {Plugin: "com.example.tidy", Action: "shout", Books: []int64{99999}},
	} {
		if _, err := h.RunAction(ctx, bad); err == nil || errKind(err) != "" {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}
