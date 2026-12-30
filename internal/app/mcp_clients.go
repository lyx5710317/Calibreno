//go:build !lite

package app

import (
	"encoding/json"
	"fmt"
	"os"

	"dalibre/cmd/dalibre/locales"
)

// mcpSnippet is the setup that can be copied for one client.
type mcpSnippet struct {
	Client string
	Text   string
	Hint   func() string
}

func (a *App) mcpSnippets() []mcpSnippet {
	endpoint, bearer := a.mcpEndpoint(), "Bearer "+a.mcpToken()
	exe, err := os.Executable()
	if err != nil {
		exe = Name
	}
	type object = map[string]any
	config := func(server object) string {
		data, _ := json.MarshalIndent(object{"mcpServers": object{"calibreno": server}}, "", "  ")
		return string(data)
	}
	headers := map[string]string{"Authorization": bearer}
	stdioConfig := config(object{"command": exe, "args": []string{"mcp"}})
	httpConfig := config(object{"url": endpoint, "headers": headers})
	streamableHTTPConfig := config(object{"type": "streamable-http", "url": endpoint, "headers": headers})
	return []mcpSnippet{
		{"Claude Code", `claude mcp add --transport http calibreno ` + endpoint + ` --header "Authorization: ` + bearer + `"`, locales.McpHintClaudeCode},
		{"Claude Desktop", stdioConfig, locales.McpHintClaudeDesktop},
		{"Codex", fmt.Sprintf("[mcp_servers.calibreno]\nurl = %q\nhttp_headers = { Authorization = %q }", endpoint, bearer), locales.McpHintCodex},
		{"Cursor", httpConfig, locales.McpHintCursor},
		{"ZCode", config(object{"type": "http", "url": endpoint, "headers": headers}), locales.McpHintZCode},
		{"TRAE", httpConfig, locales.McpHintTrae},
		{"TraeWork", httpConfig, locales.McpHintTraeWork},
		{"Qoder", streamableHTTPConfig, locales.McpHintQoder},
		{"QoderWork", streamableHTTPConfig, locales.McpHintQoderWork},
		{locales.McpClientDoubaoWork(), exe, locales.McpHintDoubaoWork},
		{locales.McpClientQwenWork(), streamableHTTPConfig, locales.McpHintQwenWork},
		{locales.McpClientQwen(), streamableHTTPConfig, locales.McpHintQwen},
		{"Kimi Code CLI", httpConfig, locales.McpHintKimiCode},
		{"Qwen Code", config(object{"httpUrl": endpoint, "headers": headers}), locales.McpHintQwenCode},
		{"CodeBuddy IDE", config(object{"transportType": "streamable-http", "url": endpoint, "headers": headers, "disabled": false}), locales.McpHintCodeBuddyIDE},
		{"CodeBuddy CLI", `codebuddy mcp add --scope user --transport http --header "Authorization: ` + bearer + `" -- calibreno ` + endpoint, locales.McpHintCodeBuddy},
		{"WorkBuddy", stdioConfig, locales.McpHintWorkBuddy},
		{"Cherry Studio", config(object{"type": "streamableHttp", "url": endpoint, "headers": headers}), locales.McpHintCherryStudio},
	}
}
