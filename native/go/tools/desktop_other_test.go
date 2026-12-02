//go:build !windows

package tools

// visibleDesktop matters only to the Windows host-surface tests.
func visibleDesktop() bool { return true }
