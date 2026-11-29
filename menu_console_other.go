//go:build !windows

package main

// On Unix terminals mouse motion is reported by the terminal itself, so no
// pixel mapping or click calibration is needed.
func menuIsConPTY() bool        { return false }
func menuEnableMouseTracking()  {}
func menuDisableMouseTracking() {}
func menuCalibrateHover()       {}

// menuSetTitle is a no-op outside Windows; the terminal emulator owns the
// window title.
func menuSetTitle(string) {}
