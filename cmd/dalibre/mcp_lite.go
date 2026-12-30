//go:build lite

package main

import "log"

// A bridge invocation must never start the desktop or acquire its lock.
func serveMCP() { log.Fatal("MCP is unavailable in Calibreno Lite") }
