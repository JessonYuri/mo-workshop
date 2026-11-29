//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

// enableVT turns on ANSI escape processing in the Windows console so the
// OpenCode-style prompt keeps its colours and box drawing.
func enableVT() {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	getStdHandle := kernel32.NewProc("GetStdHandle")
	getConsoleMode := kernel32.NewProc("GetConsoleMode")
	setConsoleMode := kernel32.NewProc("SetConsoleMode")

	h, _, _ := getStdHandle.Call(uintptr(uint32(0xFFFFFFF5))) // STD_OUTPUT_HANDLE (-11)
	var mode uint32
	if r, _, _ := getConsoleMode.Call(h, uintptr(unsafe.Pointer(&mode))); r == 0 {
		return
	}
	// ENABLE_VIRTUAL_TERMINAL_PROCESSING | ENABLE_PROCESSED_OUTPUT
	setConsoleMode.Call(h, uintptr(mode|0x0004|0x0001))

	// Windows Terminal owns its window size; resizing the pseudo console there
	// only adds a scrollbar without making the window bigger. Keep the user's
	// window as-is and let the menu adapt to the visible grid.
	if menuIsConPTY() {
		return
	}

	// Give the menu enough room: an 80x25 console wraps the two-column rows.
	procSetBuffer := kernel32.NewProc("SetConsoleScreenBufferSize")
	procSetWindow := kernel32.NewProc("SetConsoleWindowInfo")
	coord := uintptr(uint32(uint16(120)) | uint32(uint16(45))<<16) // COORD{X:120,Y:45}
	procSetBuffer.Call(h, coord)
	type smallRect struct{ Left, Top, Right, Bottom int16 }
	rect := smallRect{0, 0, 119, 44}
	procSetWindow.Call(h, 1, uintptr(unsafe.Pointer(&rect)))
}

// consoleViewport returns the visible character grid (columns, rows). Under
// ConPTY this is the Windows Terminal window's text area, which is what the
// menu must fit into.
func consoleViewport() (int, int) {
	h, _, _ := menuProcGetStdHandle.Call(menuStdOutputHandle)
	var info menuBufferInfo
	if r, _, _ := menuProcBufferInfo.Call(h, uintptr(unsafe.Pointer(&info))); r == 0 {
		return 100, 30
	}
	cols := int(info.Window.Right-info.Window.Left) + 1
	rows := int(info.Window.Bottom-info.Window.Top) + 1
	if cols < 20 {
		cols = 20
	}
	if rows < 12 {
		rows = 12
	}
	return cols, rows
}
