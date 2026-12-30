//go:build !lite

package app

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"dalibre/cmd/dalibre/locales"
	"dalibre/internal/settings"
)

func TestMCPClientPresets(t *testing.T) {
	const endpoint = "http://127.0.0.1:9876/mcp"
	const bearer = "Bearer test-token"
	a := &App{settings: &settings.Settings{MCP: settings.MCP{Port: 9876, Token: "test-token"}}}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	type object = map[string]any
	headers := object{"Authorization": bearer}
	http := object{"url": endpoint, "headers": headers}
	streamableHTTP := object{"type": "streamable-http", "url": endpoint, "headers": headers}
	presets := map[string]struct {
		fields object
		text   string
	}{
		"Claude Code":                 {text: `claude mcp add --transport http calibreno http://127.0.0.1:9876/mcp --header "Authorization: Bearer test-token"`},
		"Claude Desktop":              {fields: object{"command": exe, "args": []any{"mcp"}}},
		"Codex":                       {text: "[mcp_servers.calibreno]\nurl = \"http://127.0.0.1:9876/mcp\"\nhttp_headers = { Authorization = \"Bearer test-token\" }"},
		"Cursor":                      {fields: http},
		"ZCode":                       {fields: object{"type": "http", "url": endpoint, "headers": headers}},
		"TRAE":                        {fields: http},
		"TraeWork":                    {fields: http},
		"Qoder":                       {fields: streamableHTTP},
		"QoderWork":                   {fields: streamableHTTP},
		locales.McpClientDoubaoWork(): {text: exe},
		locales.McpClientQwenWork():   {fields: streamableHTTP},
		locales.McpClientQwen():       {fields: streamableHTTP},
		"Kimi Code CLI":               {fields: http},
		"Qwen Code":                   {fields: object{"httpUrl": endpoint, "headers": headers}},
		"CodeBuddy IDE":               {fields: object{"transportType": "streamable-http", "url": endpoint, "headers": headers, "disabled": false}},
		"CodeBuddy CLI":               {text: `codebuddy mcp add --scope user --transport http --header "Authorization: Bearer test-token" -- calibreno http://127.0.0.1:9876/mcp`},
		"WorkBuddy":                   {fields: object{"command": exe, "args": []any{"mcp"}}},
		"Cherry Studio":               {fields: object{"type": "streamableHttp", "url": endpoint, "headers": headers}},
	}
	for _, snippet := range a.mcpSnippets() {
		want, ok := presets[snippet.Client]
		if !ok {
			t.Errorf("unexpected or repeated client %q", snippet.Client)
			continue
		}
		delete(presets, snippet.Client)
		t.Run(snippet.Client, func(t *testing.T) {
			if snippet.Hint == nil || snippet.Hint() == "" {
				t.Error("missing setup instructions")
			}
			if want.text != "" {
				if snippet.Text != want.text {
					t.Errorf("setup text = %q, want %q", snippet.Text, want.text)
				}
				return
			}
			var got object
			if err := json.Unmarshal([]byte(snippet.Text), &got); err != nil {
				t.Fatal(err)
			}
			expected := object{"mcpServers": object{"calibreno": want.fields}}
			if !reflect.DeepEqual(got, expected) {
				t.Errorf("configuration = %v, want %v", got, expected)
			}
		})
	}
	if len(presets) > 0 {
		t.Errorf("missing presets: %v", presets)
	}
}
