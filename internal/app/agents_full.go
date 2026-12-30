//go:build !lite

package app

import (
	"sync/atomic"

	"dalibre/internal/aimemory"
)

type agentServices struct {
	aiMemory      *aimemory.Store
	aiMemoryView  aiMemoryView
	aiMemoryGrant atomic.Pointer[string] // current library authorized for MCP
	mcpEdit       mcpEdit                // Settings › MCP's port field
	mcpTab        int                    // the agent Connect an agent shows
	mcpTicking    bool                   // a rebuild is due to keep MCP's status current
	mcpTransfers  mcpTransferState
	mcpSrv        *mcpState
}

func newAgentServices(path string) agentServices {
	return agentServices{aiMemory: aimemory.NewStore(path)}
}

func (a *App) agentTransferActive() bool { return a.mcpTransfers.active != nil }
