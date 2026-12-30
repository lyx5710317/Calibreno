//go:build lite

package app

import "github.com/egoist/mygo/ui"

// Keep shared application lifecycle calls independent of the full services.
// Lite never opens a memory database or creates an MCP listener.
type agentServices struct{}

func newAgentServices(string) agentServices { return agentServices{} }
func (*App) agentTransferActive() bool      { return false }
func (*App) applyMCP()                      {}
func (*App) ShutdownMCP()                   {}
func (*App) ShutdownMCPTransfer()           {}
func (*App) ShutdownAIMemory()              {}
func (*App) syncAIMemoryLibrary()           {}
func (*App) reloadAIMemory()                {}
func (*App) agentsButton(*ui.Context)       {}
func (*App) mcpPane(*ui.Context)            {}
func (*App) aiMemoryPane(*ui.Context)       {}
