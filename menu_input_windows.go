//go:build windows

package main

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	// STD_INPUT_HANDLE (-10) and STD_OUTPUT_HANDLE (-11) expressed as uint32
	// first, so the sign extension to uintptr is explicit and portable.
	menuStdInputHandle  = uintptr(uint32(0xFFFFFFF6))
	menuStdOutputHandle = uintptr(uint32(0xFFFFFFF5))

	menuEnableProcessedInput uint32 = 0x0001
	menuEnableLineInput      uint32 = 0x0002
	menuEnableEchoInput      uint32 = 0x0004
	menuEnableVTProcessing   uint32 = 0x0004 // ENABLE_VIRTUAL_TERMINAL_PROCESSING (output handle)
	menuEnableMouseInput     uint32 = 0x0010 // ENABLE_MOUSE_INPUT (input handle)
	menuEnableQuickEditMode  uint32 = 0x0040 // ENABLE_QUICK_EDIT_MODE (input handle)
	menuEnableVTInput        uint32 = 0x0200 // ENABLE_VIRTUAL_TERMINAL_INPUT (input handle)

	menuKeyEvent    = uint16(1)      // INPUT_RECORD.EventType == KEY_EVENT
	menuMouseEvent  = uint16(2)      // INPUT_RECORD.EventType == MOUSE_EVENT
	menuMouseMoved  = uint32(0x0001) // MOUSE_MOVED
	menuDoubleClick = uint32(0x0002) // DOUBLE_CLICK (dwEventFlags)

	menuLeftButton  uint32 = 0x0001 // FROM_LEFT_1ST_BUTTON_PRESSED
	menuRightButton uint32 = 0x0002 // RIGHTMOST_BUTTON_PRESSED
)

// Win32 KEY_EVENT_RECORD: BOOL(4) + WORD(2) + WORD(2) + WORD(2) +
// WCHAR(2) + DWORD(4) = 16 bytes.
type menuKeyEventRecord struct {
	bKeyDown          int32
	wRepeatCount      uint16
	wVirtualKeyCode   uint16
	wVirtualScanCode  uint16
	unicodeChar       uint16
	dwControlKeyState uint32
}

// Win32 MOUSE_EVENT_RECORD: COORD(2x int16) + DWORD + DWORD + DWORD = 16 bytes,
// the same size as the KEY_EVENT_RECORD union member.
type menuMouseEventRecord struct {
	x                 int16
	y                 int16
	dwButtonState     uint32
	dwControlKeyState uint32
	dwEventFlags      uint32
}

// Win32 INPUT_RECORD: WORD EventType + WORD padding + 16-byte union = 20 bytes.
type menuInputRecord struct {
	eventType uint16
	pad       uint16
	keyEvent  menuKeyEventRecord
}

// mouseEvent reinterprets the union member for MOUSE_EVENT records. Both union
// members are 16 bytes and start at the same offset.
func (r *menuInputRecord) mouseEvent() *menuMouseEventRecord {
	return (*menuMouseEventRecord)(unsafe.Pointer(&r.keyEvent))
}

// menuBufferInfo mirrors CONSOLE_SCREEN_BUFFER_INFO. Only the window origin is
// needed: mouse records use screen-buffer coordinates.
type menuBufferInfo struct {
	Size              struct{ X, Y int16 }
	CursorPosition    struct{ X, Y int16 }
	Attributes        uint16
	Window            struct{ Left, Top, Right, Bottom int16 }
	MaximumWindowSize struct{ X, Y int16 }
}

var (
	menuKernel32          = syscall.NewLazyDLL("kernel32.dll")
	menuUser32            = syscall.NewLazyDLL("user32.dll")
	menuProcGetStdHandle  = menuKernel32.NewProc("GetStdHandle")
	menuProcGetMode       = menuKernel32.NewProc("GetConsoleMode")
	menuProcSetMode       = menuKernel32.NewProc("SetConsoleMode")
	menuProcReadInput     = menuKernel32.NewProc("ReadConsoleInputW")
	menuProcPeekInput     = menuKernel32.NewProc("PeekConsoleInputW")
	menuProcConsoleWindow = menuKernel32.NewProc("GetConsoleWindow")
	menuProcGetClassName  = menuUser32.NewProc("GetClassNameW")
	menuProcSetTitle      = menuKernel32.NewProc("SetConsoleTitleW")
	menuProcBufferInfo    = menuKernel32.NewProc("GetConsoleScreenBufferInfo")
)

type menuInputState struct {
	mu        sync.Mutex
	inited    bool
	suspended bool
	handle    uintptr
	origMode  uint32
	rawMode   uint32
	lastHover int
}

var menuWindowsInput menuInputState

func menuWindowsError(err error, what string) error {
	if err != nil {
		return err
	}
	return errors.New("kernel32 " + what + " failed")
}

func menuStdHandle(which uintptr) (uintptr, error) {
	h, _, err := menuProcGetStdHandle.Call(which)
	if h == 0 || h == ^uintptr(0) {
		return 0, menuWindowsError(err, "GetStdHandle")
	}
	return h, nil
}

func menuConsoleMode(h uintptr) (uint32, error) {
	var mode uint32
	r, _, err := menuProcGetMode.Call(h, uintptr(unsafe.Pointer(&mode)))
	if r == 0 {
		return 0, menuWindowsError(err, "GetConsoleMode")
	}
	return mode, nil
}

func menuSetConsoleMode(h uintptr, mode uint32) error {
	r, _, err := menuProcSetMode.Call(h, uintptr(mode))
	if r == 0 {
		return menuWindowsError(err, "SetConsoleMode")
	}
	return nil
}

// menuConsoleClass returns the class name of the console window attached to
// this process ("ConsoleWindowClass" for conhost, "PseudoConsoleWindow" when
// hosted by Windows Terminal through ConPTY).
func menuConsoleClass() string {
	h, _, _ := menuProcConsoleWindow.Call()
	if h == 0 {
		return ""
	}
	buf := make([]uint16, 128)
	n, _, _ := menuProcGetClassName.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

// menuIsConPTY reports whether the console is hosted by Windows Terminal
// through ConPTY (as opposed to the classic conhost window).
func menuIsConPTY() bool {
	return strings.Contains(menuConsoleClass(), "PseudoConsoleWindow")
}

// menuEnableMouseTracking asks the hosting terminal to report mouse clicks.
// The classic console already sends MOUSE_EVENT records by itself; Windows
// Terminal only forwards clicks after these DECSET sequences.
func menuEnableMouseTracking() {
	if !menuIsConPTY() {
		return
	}
	fmt.Print("\x1b[?1000h\x1b[?1002h\x1b[?1006h")
}

// menuDisableMouseTracking restores the terminal's normal text selection.
func menuDisableMouseTracking() {
	if !menuIsConPTY() {
		return
	}
	fmt.Print("\x1b[?1000l\x1b[?1002l\x1b[?1006l")
}

// menuSetTitle labels the console window.
func menuSetTitle(title string) {
	p, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	menuProcSetTitle.Call(uintptr(unsafe.Pointer(p)))
}

// menuEnsureRaw saves the original input mode on first use and switches the
// console into per-key and per-click mode. VT processing is (re)enabled on
// stdout so the menu's escape sequences keep working.
func menuEnsureRaw() error {
	s := &menuWindowsInput
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inited {
		return nil
	}

	h, err := menuStdHandle(menuStdInputHandle)
	if err != nil {
		return err
	}
	orig, err := menuConsoleMode(h)
	if err != nil {
		return err
	}
	// Clear line/echo/processed/quick-edit input (and VT input, which we do
	// not decode), but keep mouse input enabled so clicks reach us as
	// MOUSE_EVENT records. Classic consoles also report moves that way;
	// under ConPTY hover is tracked by polling the cursor position.
	raw := (orig | menuEnableMouseInput) &^ (menuEnableLineInput |
		menuEnableEchoInput | menuEnableProcessedInput |
		menuEnableVTInput | menuEnableQuickEditMode)
	if err := menuSetConsoleMode(h, raw); err != nil {
		return err
	}

	// VT output mode lives on the output handle; the same bit value is ECHO on
	// the input handle, so set it separately.
	if out, err := menuStdHandle(menuStdOutputHandle); err == nil {
		if mode, err := menuConsoleMode(out); err == nil {
			menuSetConsoleMode(out, mode|menuEnableVTProcessing)
		}
	}

	s.handle = h
	s.origMode = orig
	s.rawMode = raw
	s.inited = true
	return nil
}

// menuViewportTop returns the first visible screen-buffer row, so mouse
// records (buffer coordinates) can be mapped to screen rows.
func menuViewportTop() int {
	stdout, _, _ := menuProcGetStdHandle.Call(menuStdOutputHandle)
	var info menuBufferInfo
	if r, _, _ := menuProcBufferInfo.Call(stdout, uintptr(unsafe.Pointer(&info))); r == 0 {
		return 0
	}
	return int(info.Window.Top)
}

// readMenuKey blocks until a key press, a mouse click, or a mouse move into a
// different character row.
func readMenuKey() (menuKey, error) {
	if err := menuEnsureRaw(); err != nil {
		return menuKey{Kind: "unknown"}, err
	}
	s := &menuWindowsInput

	for {
		// Windows Terminal 不转发鼠标移动，改为轮询光标位置；只有换行时
		// 才产生一次 mmove，避免同一行内反复重绘。
		if row, ok := menuPollHoverRow(); ok && row != s.lastHover {
			s.lastHover = row
			return menuKey{Kind: "mmove", MY: row}, nil
		}

		var peek menuInputRecord
		var peekCount uint32
		if r, _, _ := menuProcPeekInput.Call(s.handle, uintptr(unsafe.Pointer(&peek)), 1, uintptr(unsafe.Pointer(&peekCount))); r == 0 || peekCount == 0 {
			time.Sleep(15 * time.Millisecond)
			continue
		}

		var rec menuInputRecord
		var count uint32
		r, _, err := menuProcReadInput.Call(
			s.handle,
			uintptr(unsafe.Pointer(&rec)),
			1,
			uintptr(unsafe.Pointer(&count)),
		)
		if r == 0 {
			return menuKey{Kind: "unknown"}, menuWindowsError(err, "ReadConsoleInput")
		}
		if count == 0 {
			continue // empty read
		}

		if rec.eventType == menuMouseEvent {
			m := rec.mouseEvent()
			// A double click arrives as a click plus a DOUBLE_CLICK record;
			// counting only the first one avoids delivering two clicks.
			if m.dwEventFlags&menuDoubleClick != 0 {
				continue
			}
			if m.dwButtonState&menuLeftButton != 0 {
				menuLearnHover(int(m.x), int(m.y))
				return menuKey{Kind: "mclick", MX: int(m.x), MY: int(m.y) - menuViewportTop()}, nil
			}
			if m.dwButtonState&menuRightButton != 0 {
				return menuKey{Kind: "rmouse", MX: int(m.x), MY: int(m.y) - menuViewportTop()}, nil
			}
			if m.dwEventFlags&menuMouseMoved != 0 {
				row := int(m.y) - menuViewportTop()
				if row != s.lastHover {
					s.lastHover = row
					return menuKey{Kind: "mmove", MX: int(m.x), MY: row}, nil
				}
			}
			continue // wheel, mouse-up and drags within the same row
		}

		switch rec.eventType {
		case menuKeyEvent:
			k := rec.keyEvent
			if k.bKeyDown == 0 {
				continue // key-up events are not menu input
			}
			// The pointer no longer matches the highlight once the keyboard
			// moved it, so let the next mouse move re-select its row.
			s.lastHover = -1

			if key, ok := menuKeyFromVirtualKey(k.wVirtualKeyCode); ok {
				return key, nil
			}
			ch := rune(k.unicodeChar)
			switch ch {
			case '\r', '\n':
				return menuKey{Kind: "enter"}, nil
			case '\t':
				return menuKey{Kind: "tab"}, nil
			case '\b':
				return menuKey{Kind: "backspace"}, nil
			case '\x1b':
				return menuKey{Kind: "esc"}, nil
			case ' ':
				return menuKey{Kind: "space", Rune: ch}, nil
			}
			if ch >= 0x20 && ch != 0x7f {
				return menuKey{Kind: "char", Rune: ch}, nil
			}
			return menuKey{Kind: "unknown"}, nil

		default:
			continue // focus/window buffer events
		}
	}
}

func menuKeyFromVirtualKey(vk uint16) (menuKey, bool) {
	var kind string
	switch vk {
	case 0x26: // VK_UP
		kind = "up"
	case 0x28: // VK_DOWN
		kind = "down"
	case 0x25: // VK_LEFT
		kind = "left"
	case 0x27: // VK_RIGHT
		kind = "right"
	case 0x0D: // VK_RETURN
		kind = "enter"
	case 0x1B: // VK_ESCAPE
		kind = "esc"
	case 0x08: // VK_BACK
		kind = "backspace"
	case 0x09: // VK_TAB
		kind = "tab"
	case 0x24: // VK_HOME
		kind = "home"
	case 0x23: // VK_END
		kind = "end"
	default:
		return menuKey{Kind: "unknown"}, false
	}
	return menuKey{Kind: kind}, true
}

// suspendRaw temporarily restores the console mode that was saved before raw
// mode was enabled (for legacy functions that read stdin themselves).
func suspendRaw() {
	if err := menuEnsureRaw(); err != nil {
		return
	}
	s := &menuWindowsInput
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.suspended {
		return
	}
	if err := menuSetConsoleMode(s.handle, s.origMode); err == nil {
		s.suspended = true
		menuDisableMouseTracking()
	}
}

// resumeRaw goes back to per-key mode after suspendRaw.
func resumeRaw() {
	s := &menuWindowsInput
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.inited || !s.suspended {
		return
	}
	if err := menuSetConsoleMode(s.handle, s.rawMode); err == nil {
		s.suspended = false
		menuEnableMouseTracking()
	}
}
