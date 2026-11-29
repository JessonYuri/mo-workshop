//go:build linux

package main

import (
	"io"
	"os"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"
)

// menuEscapeWait bounds how long a lone Escape is held back while deciding
// whether an ANSI sequence follows.
const menuEscapeWait = 40 * time.Millisecond

type menuInputState struct {
	mu        sync.Mutex
	inited    bool
	suspended bool
	saved     syscall.Termios
	raw       syscall.Termios
	pending   []byte // bytes consumed while probing an ANSI sequence
}

var menuUnixInput menuInputState

func menuGetTermios() (syscall.Termios, error) {
	var t syscall.Termios
	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		os.Stdin.Fd(),
		uintptr(syscall.TCGETS),
		uintptr(unsafe.Pointer(&t)),
	)
	if errno != 0 {
		return t, errno
	}
	return t, nil
}

func menuSetTermios(t *syscall.Termios) error {
	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		os.Stdin.Fd(),
		uintptr(syscall.TCSETS),
		uintptr(unsafe.Pointer(t)),
	)
	if errno != 0 {
		return errno
	}
	return nil
}

// menuEnsureRaw saves the original termios on first use and puts the terminal
// into per-byte mode: no canonical line buffering, no echo, one byte per read.
func menuEnsureRaw() error {
	s := &menuUnixInput
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inited {
		return nil
	}

	saved, err := menuGetTermios()
	if err != nil {
		return err
	}
	raw := saved
	raw.Lflag &^= syscall.ICANON | syscall.ECHO
	raw.Cc[syscall.VMIN] = 1
	raw.Cc[syscall.VTIME] = 0
	if err := menuSetTermios(&raw); err != nil {
		return err
	}

	s.saved = saved
	s.raw = raw
	s.inited = true
	return nil
}

// menuReadByte reads exactly one byte, never buffering ahead with bufio.
func menuReadByte() (byte, error) {
	s := &menuUnixInput
	s.mu.Lock()
	if len(s.pending) > 0 {
		b := s.pending[0]
		s.pending = s.pending[1:]
		s.mu.Unlock()
		return b, nil
	}
	s.mu.Unlock()

	var buf [1]byte
	n, err := os.Stdin.Read(buf[:])
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, io.EOF
	}
	return buf[0], nil
}

// menuUnread pushes bytes back in front of any future reads, in order.
func menuUnread(bs ...byte) {
	s := &menuUnixInput
	s.mu.Lock()
	if len(bs) > 0 {
		rest := s.pending
		s.pending = make([]byte, 0, len(bs)+len(rest))
		s.pending = append(s.pending, bs...)
		s.pending = append(s.pending, rest...)
	}
	s.mu.Unlock()
}

// menuWaitByte reports whether a byte is already available, without consuming
// it. It lets a lone Escape be returned promptly instead of blocking forever.
func menuWaitByte() (bool, error) {
	var fds syscall.FdSet
	fd := int(os.Stdin.Fd())
	fds.Bits[fd/64] |= 1 << (uint(fd) % 64)
	tv := syscall.NsecToTimeval(int64(menuEscapeWait))
	n, err := syscall.Select(fd+1, &fds, nil, nil, &tv)
	if err != nil {
		if err == syscall.EINTR {
			return false, nil
		}
		return false, err
	}
	return n > 0, nil
}

// readMenuKey blocks until one key press (or ANSI sequence) has been decoded.
func readMenuKey() (menuKey, error) {
	if err := menuEnsureRaw(); err != nil {
		return menuKey{Kind: "unknown"}, err
	}

	b, err := menuReadByte()
	if err != nil {
		return menuKey{Kind: "unknown"}, err
	}

	switch b {
	case '\r', '\n':
		return menuKey{Kind: "enter"}, nil
	case '\t':
		return menuKey{Kind: "tab"}, nil
	case '\b', 0x7f:
		return menuKey{Kind: "backspace"}, nil
	case ' ':
		return menuKey{Kind: "space", Rune: ' '}, nil
	case 0x1b:
		return menuReadEscape()
	}
	if b >= 0x20 && b < 0x7f {
		return menuKey{Kind: "char", Rune: rune(b)}, nil
	}
	if b >= 0x80 {
		return menuReadUTF8(b)
	}
	return menuKey{Kind: "unknown"}, nil
}

func menuReadEscape() (menuKey, error) {
	ok, err := menuWaitByte()
	if err != nil || !ok {
		return menuKey{Kind: "esc"}, nil
	}
	second, err := menuReadByte()
	if err != nil {
		return menuKey{Kind: "esc"}, nil
	}
	if second != '[' && second != 'O' {
		menuUnread(second)
		return menuKey{Kind: "esc"}, nil
	}

	ok, err = menuWaitByte()
	if err != nil || !ok {
		menuUnread(second)
		return menuKey{Kind: "esc"}, nil
	}
	third, err := menuReadByte()
	if err != nil {
		return menuKey{Kind: "esc"}, nil
	}
	switch third {
	case 'A': // ESC [ A
		return menuKey{Kind: "up"}, nil
	case 'B': // ESC [ B
		return menuKey{Kind: "down"}, nil
	case 'C': // ESC [ C
		return menuKey{Kind: "right"}, nil
	case 'D': // ESC [ D
		return menuKey{Kind: "left"}, nil
	case 'H': // ESC [ H / ESC O H
		return menuKey{Kind: "home"}, nil
	case 'F': // ESC [ F / ESC O F
		return menuKey{Kind: "end"}, nil
	}
	menuUnread(second, third)
	return menuKey{Kind: "esc"}, nil
}

func menuReadUTF8(first byte) (menuKey, error) {
	n := 0
	switch {
	case first&0xe0 == 0xc0:
		n = 2
	case first&0xf0 == 0xe0:
		n = 3
	case first&0xf8 == 0xf0:
		n = 4
	default:
		return menuKey{Kind: "unknown"}, nil
	}

	buf := [4]byte{first}
	for i := 1; i < n; i++ {
		ok, err := menuWaitByte()
		if err != nil || !ok {
			menuUnread(buf[1:i]...)
			return menuKey{Kind: "unknown"}, nil
		}
		c, err := menuReadByte()
		if err != nil {
			menuUnread(buf[1:i]...)
			return menuKey{Kind: "unknown"}, err
		}
		buf[i] = c
	}
	r, size := utf8.DecodeRune(buf[:n])
	if r == utf8.RuneError && size == 1 {
		return menuKey{Kind: "unknown"}, nil
	}
	return menuKey{Kind: "char", Rune: r}, nil
}

// suspendRaw temporarily restores the saved termios, e.g. before calling a
// legacy function that reads stdin in canonical mode.
func suspendRaw() {
	if err := menuEnsureRaw(); err != nil {
		return
	}
	s := &menuUnixInput
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.suspended {
		return
	}
	if err := menuSetTermios(&s.saved); err == nil {
		s.suspended = true
	}
}

// resumeRaw re-enters raw mode after suspendRaw.
func resumeRaw() {
	s := &menuUnixInput
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.inited || !s.suspended {
		return
	}
	if err := menuSetTermios(&s.raw); err == nil {
		s.suspended = false
	}
}
