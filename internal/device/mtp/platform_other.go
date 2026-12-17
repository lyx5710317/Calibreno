//go:build !windows

package mtp

func platform() backend { return nil }
