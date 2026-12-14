//go:build !windows

package main

// superviseTUI isn't done outside Windows yet: the TUI runs in this process.
func superviseTUI() (int, bool) { return 0, false }
