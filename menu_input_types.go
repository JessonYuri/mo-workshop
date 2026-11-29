package main

// menuKey is one decoded key press from the terminal input layer.
type menuKey struct {
	Kind string // up/down/left/right/enter/esc/char/backspace/tab/space/home/end/unknown/mouse/rmouse
	Rune rune   // meaningful for "char" and "space"
	MX   int    // mouse click column (0-based console character coordinate)
	MY   int    // mouse click row (0-based console character coordinate)
}
