package app

import (
	"context"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/app/theme"
	"dalibre/internal/settings"
)

// clickSwitch clicks the switch right of the gear named gear, in a
// popover block whose title and switch share a name.
func clickSwitch(t *testing.T, tt *ui.Tester, gear string) {
	t.Helper()
	g, ok := tt.Find(gear)
	if !ok {
		t.Fatalf("no %q: %q", gear, tt.Texts())
	}
	tt.ClickAt(g.X+g.W+theme.Space10+14, g.Y+g.H/2)
	tt.Frame()
}

func TestAgentsPopoverAndMCPSettings(t *testing.T) {
	a := newTestApp(t)
	a.settings.MCP = settings.MCP{Port: freePort(t)}
	defer func() {
		a.settings.MCP.On = false
		a.applyMCP()
	}()
	tt := ui.NewTester(a.View, 1440, 900)
	tt.Frame()
	if err := tt.Click("MCP"); err != nil {
		t.Fatalf("toolbar: %v; %q", err, tt.Texts())
	}
	tt.Frame()
	if !a.agentsOpen || !tt.HasText("Off") {
		t.Fatalf("popover: %q", tt.Texts())
	}
	// Turning MCP on from the popover starts the server.
	clickSwitch(t, tt, "MCP settings")
	tt.Frame()
	if st := a.mcpStatus(); !st.Running || !a.settings.MCP.On {
		t.Fatalf("on %v, status %+v", a.settings.MCP.On, st)
	}
	// Agents have every tool by default.
	for _, s := range []string{"Running · can change books", a.mcpEndpoint(), "No agent has used it yet"} {
		if !tt.HasText(s) {
			t.Fatalf("popover misses %q: %q", s, tt.Texts())
		}
	}
	if tt.HasText("Read only: agents can’t change books.") {
		t.Fatal("read only by default")
	}

	// An agent at work shows in the toolbar and its calls in the popover.
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "claude-code", Title: "Claude Code"}, nil).Connect(context.Background(), &sdk.StreamableClientTransport{
		Endpoint: a.mcpEndpoint(), HTTPClient: &http.Client{Transport: bearerTransport(a.mcpToken())}, MaxRetries: -1,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if _, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "search_books", Arguments: map[string]any{"query": "Dune"}}); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, s := range []string{"Claude Code", "Searched “Dune” · 1 book"} {
		if !tt.HasText(s) {
			t.Fatalf("popover misses %q: %q", s, tt.Texts())
		}
	}
	if _, ok := tt.Find("Claude Code at work"); !ok {
		t.Fatalf("toolbar doesn't show the agent: %q", tt.Texts())
	}
	tt.Advance(time.Second)
	tt.Frame()
	shot(t, tt, "agents-popover")
	// A call shows its arguments on click.
	if err := tt.Click("Searched “Dune” · 1 book"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("{\n  \"query\": \"Dune\"\n}") {
		t.Fatalf("arguments: %q", tt.Texts())
	}
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "list_book_types", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("list book types: %v %+v", err, res)
	}
	tt.Frame()
	if !tt.HasText(locales.McpListed(locales.BookTypesTitle())) {
		t.Fatalf("book types activity: %q", tt.Texts())
	}
	var duneID int64
	for _, b := range a.books {
		if b.Title == "Dune" {
			duneID = b.ID
			break
		}
	}
	if duneID == 0 || len(a.byID[duneID].BookTypeIDs) != 0 {
		t.Fatal("expected Dune to start unclassified")
	}
	res, err = cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "update_books", Arguments: map[string]any{
		"ids": []int64{duneID}, "patch": map[string]any{"add_book_type_ids": []string{"fiction", "scienceFiction"}},
	}})
	if err != nil || res.IsError {
		t.Fatalf("assign book types: %v %+v", err, res)
	}
	tt.Frame()
	if !slices.Equal(a.byID[duneID].BookTypeIDs, []string{"fiction", "scienceFiction"}) || a.counts.Uncategorized != len(a.books)-1 {
		t.Fatalf("window did not refresh: %v types, %d unclassified", a.byID[duneID].BookTypeIDs, a.counts.Uncategorized)
	}
	// Read only says so, and Allow changes ends it.
	a.settings.MCP.ReadOnly = true
	a.applyMCP()
	tt.Frame()
	if !tt.HasText("Running · read only") || !tt.HasText("Read only: agents can’t change books.") {
		t.Fatalf("read only: %q", tt.Texts())
	}
	if err := tt.Click("Allow changes"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.settings.MCP.ReadOnly || !tt.HasText("Running · can change books") {
		t.Fatalf("changes: %v %q", a.settings.MCP.ReadOnly, tt.Texts())
	}
	if err := tt.Click("Clear"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(a.mcpCalls(0)) != 0 || !tt.HasText("No calls yet") {
		t.Fatalf("clear: %q", tt.Texts())
	}

	// Its gear opens Settings › MCP.
	if err := tt.Click("MCP settings"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.agentsOpen || !a.settingsOpen || a.section != sectionMCP {
		t.Fatalf("open %v, settings %v %v", a.agentsOpen, a.settingsOpen, a.section)
	}
	for _, s := range []string{"Let agents edit, add and remove books", "Connect an agent", "Run it in a terminal.", "Tools", "Agents can use 33 of 33", "get_library_context", "search_books", "list_book_types", locales.McpToolListBookTypes(), "find_metadata", "Move books to the Trash.", "preview_book_updates", "scan_duplicate_formats", "list_import_batches", "get_import_batch", "convert_book", "get_conversion_job", "cancel_conversion_job", "list_transfer_targets", "send_books", "get_transfer_status"} {
		if !tt.HasText(s) {
			t.Fatalf("Settings › MCP misses %q: %q", s, tt.Texts())
		}
	}
	for _, s := range tt.Texts() {
		if strings.Contains(s, a.mcpToken()) {
			t.Fatalf("the token shows: %q", s)
		}
	}
	shot(t, tt, "settings-mcp")
	if r, ok := tt.Find("Connect an agent"); ok {
		tt.Scroll(r.X, r.Y, 0, 400)
		tt.Frame()
		shot(t, tt, "settings-mcp-tools")
		tt.Scroll(r.X, r.Y, 0, -400)
		tt.Frame()
	}
	if err := tt.Click(locales.McpAgentsHeading()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Claude Desktop"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(locales.McpHintClaudeDesktop()) {
		t.Fatalf("Claude Desktop: %q", tt.Texts())
	}
	if err := tt.Click(locales.McpAgentsHeading()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Qwen Code"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	contents := strings.Join(tt.Texts(), "\n")
	if !tt.HasText(locales.McpHintQwenCode()) || !strings.Contains(contents, `"httpUrl"`) ||
		!strings.Contains(contents, "Bearer "+strings.Repeat("•", 16)) || strings.Contains(contents, a.mcpToken()) {
		t.Fatal("Qwen Code did not show its hint and HTTP configuration with the token masked")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, client := range []struct {
		name, hint, configField string
	}{
		{"Codex", locales.McpHintCodex(), "http_headers = { Authorization"},
		{"ZCode", locales.McpHintZCode(), `"type": "http"`},
		{locales.McpClientDoubaoWork(), locales.McpHintDoubaoWork(), exe},
		{locales.McpClientQwenWork(), locales.McpHintQwenWork(), `"type": "streamable-http"`},
		{locales.McpClientQwen(), locales.McpHintQwen(), `"type": "streamable-http"`},
		{"WorkBuddy", locales.McpHintWorkBuddy(), `"command":`},
	} {
		if err := tt.Click(locales.McpAgentsHeading()); err != nil {
			t.Fatal(err)
		}
		snippets := a.mcpSnippets()
		target := slices.IndexFunc(snippets, func(s mcpSnippet) bool { return s.Client == client.name })
		if target < 0 {
			t.Fatalf("missing %s preset", client.name)
		}
		// The popup scrolls to the keyboard highlight for choices below the fold.
		if offset := target - a.mcpTab; offset < 0 {
			for range -offset {
				tt.Key(0, ui.KeyUp)
			}
		} else {
			for range offset {
				tt.Key(0, ui.KeyDown)
			}
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if a.mcpTab != target {
			t.Fatalf("selected %s, want %s", snippets[a.mcpTab].Client, client.name)
		}
		preview := strings.Join(tt.Texts(), "\n")
		if !tt.HasText(client.hint) || !strings.Contains(preview, client.configField) || strings.Contains(preview, a.mcpToken()) {
			t.Errorf("%s did not show its hint and the expected configuration preview", client.name)
		}
	}
	old := a.mcpToken()
	if err := tt.Click("New token"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.mcpToken() == old || a.mcpToken() == "" {
		t.Error("token not renewed")
	}
}

func TestSharingPopover(t *testing.T) {
	a := newTestApp(t)
	tt := ui.NewTester(a.View, 1440, 900)
	tt.Frame()
	if err := tt.Click("OPDS"); err != nil {
		t.Fatalf("toolbar: %v; %q", err, tt.Texts())
	}
	tt.Frame()
	if !a.sharingOpen || !tt.HasText("Off") || tt.HasText("Running · read only") {
		t.Fatalf("popover: %q", tt.Texts())
	}
}

func TestAgentNameAndPortInUse(t *testing.T) {
	for name, want := range map[string]string{
		"claude-code":                   "Claude Code",
		"qwen-cli-mcp-client-calibreno": "Qwen Code",
		"zed":                           "zed",
		"":                              "An agent",
	} {
		if got := agentName(name); got != want {
			t.Errorf("agentName(%q) = %q, want %q", name, got, want)
		}
	}
	a := newTestApp(t)
	port := freePort(t)
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	a.settings.MCP = settings.MCP{On: true, Port: port}
	a.applyMCP()
	line, _, address := a.mcpStatusLine(false)
	if !strings.Contains(line, "is in use") || address != "" {
		t.Errorf("status %q, address %q", line, address)
	}
	tt := ui.NewTester(a.View, 1440, 900)
	tt.Frame()
	if err := tt.Click("MCP"); err != nil {
		t.Fatalf("toolbar: %v; %q", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText(line) {
		t.Fatalf("popover: %q", tt.Texts())
	}
}
