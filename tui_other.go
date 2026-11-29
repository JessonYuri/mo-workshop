//go:build !windows

package main

func enableVT() {}

// Unix terminals size themselves; use a conservative grid for the menu.
func consoleViewport() (int, int) { return 100, 40 }
