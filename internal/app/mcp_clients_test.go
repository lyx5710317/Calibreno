package app

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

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
	qoder := object{"type": "streamable-http", "url": endpoint, "headers": headers}
	presets := map[string]struct {
		fields object
		cmd    string
	}{
		"Claude Code":    {cmd: `claude mcp add --transport http calibreno http://127.0.0.1:9876/mcp --header "Authorization: Bearer test-token"`},
		"Claude Desktop": {fields: object{"command": exe, "args": []any{"mcp"}}},
		"Cursor":         {fields: http},
		"TRAE":           {fields: http},
		"TraeWork":       {fields: http},
		"Qoder":          {fields: qoder},
		"QoderWork":      {fields: qoder},
		"Kimi Code CLI":  {fields: http},
		"Qwen Code":      {fields: object{"httpUrl": endpoint, "headers": headers}},
		"CodeBuddy IDE":  {fields: object{"transportType": "streamable-http", "url": endpoint, "headers": headers, "disabled": false}},
		"CodeBuddy CLI":  {cmd: `codebuddy mcp add --scope user --transport http --header "Authorization: Bearer test-token" -- calibreno http://127.0.0.1:9876/mcp`},
		"Cherry Studio":  {fields: object{"type": "streamableHttp", "url": endpoint, "headers": headers}},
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
			if want.cmd != "" {
				if snippet.Text != want.cmd {
					t.Errorf("command = %q, want %q", snippet.Text, want.cmd)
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
