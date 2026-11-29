//go:build windows

package main

// Windows Terminal (ConPTY) 只转发鼠标按下/松开，不转发移动事件，所以悬停
// 高亮改为轮询系统光标位置，再把屏幕像素映射到字符格。映射关系在启动时用
// 两次合成点击自动标定（点击坐标由控制台自己给出，精确到字符格），因此不依
// 赖窗口边框、标签栏高度、DPI 缩放或字体大小。

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

type menuPoint struct{ X, Y int32 }
type menuRect struct{ Left, Top, Right, Bottom int32 }

type menuClickSample struct{ sx, sy, cx, cy int }

type menuHoverState struct {
	calibrated       bool
	originX, originY float64 // 字符格 (0,0) 左上角的屏幕坐标
	cellW, cellH     float64 // 每个字符格的像素尺寸
	lastRow          int     // 上一次轮询得到的屏幕行，-1 表示不在列表上
	sample           *menuClickSample
}

var menuHoverMap = menuHoverState{lastRow: -1}

var (
	menuProcGetCursorPos   = menuUser32.NewProc("GetCursorPos")
	menuProcSetCursorPos   = menuUser32.NewProc("SetCursorPos")
	menuProcForeground     = menuUser32.NewProc("GetForegroundWindow")
	menuProcGetClientRect  = menuUser32.NewProc("GetClientRect")
	menuProcClientToScreen = menuUser32.NewProc("ClientToScreen")
	menuProcGetWindowText  = menuUser32.NewProc("GetWindowTextW")
	menuProcGetConsoleTtl  = menuKernel32.NewProc("GetConsoleTitleW")
	menuProcMouseEvent     = menuUser32.NewProc("mouse_event")
)

const (
	menuMouseDownFlag = 0x0002 // MOUSEEVENTF_LEFTDOWN
	menuMouseUpFlag   = 0x0004 // MOUSEEVENTF_LEFTUP
	menuHostClass     = "CASCADIA_HOSTING_WINDOW_CLASS"
)

func menuCursorPos() (menuPoint, bool) {
	var p menuPoint
	if r, _, _ := menuProcGetCursorPos.Call(uintptr(unsafe.Pointer(&p))); r == 0 {
		return p, false
	}
	return p, true
}

func menuSetCursor(p menuPoint) {
	menuProcSetCursorPos.Call(uintptr(p.X), uintptr(p.Y))
}

func menuConsoleTitle() string {
	buf := make([]uint16, 256)
	n, _, _ := menuProcGetConsoleTtl.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

// menuTerminalWindow 找到承载本控制台的 Windows Terminal 窗口。只认前台窗口：
// 合成点击必须落在自己的窗口里才安全。启动时 WT 的标题还是 EXE 文件名，稍后
// 才跟随控制台标题，所以两个都接受。
func menuTerminalWindow() uintptr {
	fg, _, _ := menuProcForeground.Call()
	if fg == 0 {
		return 0
	}
	class := make([]uint16, 128)
	cn, _, _ := menuProcGetClassName.Call(fg, uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
	if cn == 0 || syscall.UTF16ToString(class[:cn]) != menuHostClass {
		return 0
	}
	buf := make([]uint16, 512)
	n, _, _ := menuProcGetWindowText.Call(fg, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	title := syscall.UTF16ToString(buf[:n])
	want := menuConsoleTitle()
	if strings.Contains(title, want) {
		return fg
	}
	if exe, err := os.Executable(); err == nil {
		if strings.Contains(title, filepath.Base(exe)) {
			return fg
		}
	}
	return 0
}

// menuClientRect 返回客户区在屏幕上的左上角与尺寸。
func menuClientRect(h uintptr) (menuPoint, int, int, bool) {
	var r menuRect
	if ok, _, _ := menuProcGetClientRect.Call(h, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return menuPoint{}, 0, 0, false
	}
	org := menuPoint{}
	if ok, _, _ := menuProcClientToScreen.Call(h, uintptr(unsafe.Pointer(&org))); ok == 0 {
		return menuPoint{}, 0, 0, false
	}
	return org, int(r.Right - r.Left), int(r.Bottom - r.Top), true
}

// menuHoverCellAt 把屏幕坐标换算成控制台字符格（缓冲坐标）。
func menuHoverCellAt(sx, sy int) (int, int, bool) {
	h := &menuHoverMap
	if !h.calibrated || h.cellW <= 0 || h.cellH <= 0 {
		return 0, 0, false
	}
	fx := (float64(sx) - h.originX) / h.cellW
	fy := (float64(sy) - h.originY) / h.cellH
	if fx < 0 || fy < 0 || fx > 1000 || fy > 500 {
		return 0, 0, false
	}
	return int(math.Floor(fx)), int(math.Floor(fy)), true
}

// menuPollHoverRow 返回鼠标当前所在的屏幕行；只有换行时才返回 true。
func menuPollHoverRow() (int, bool) {
	h := &menuHoverMap
	if !h.calibrated {
		return 0, false
	}
	p, ok := menuCursorPos()
	if !ok {
		return 0, false
	}
	_, cellRow, ok := menuHoverCellAt(int(p.X), int(p.Y))
	if !ok {
		h.lastRow = -1
		return 0, false
	}
	row := cellRow - menuViewportTop()
	if row == h.lastRow {
		return 0, false
	}
	h.lastRow = row
	return row, true
}

// menuLearnHover 用真实点击校正映射：先累积两次点击求出字符格尺寸，已经标定
// 过时则把原点微调到这次点击上（窗口被拖动后也能自动对齐）。
func menuLearnHover(cellX, cellY int) {
	p, ok := menuCursorPos()
	if !ok {
		return
	}
	h := &menuHoverMap
	if h.calibrated {
		fx := (float64(p.X) - h.originX) / h.cellW
		fy := (float64(p.Y) - h.originY) / h.cellH
		if math.Abs(fx-float64(cellX)) > 0.75 || math.Abs(fy-float64(cellY)) > 0.75 {
			h.originX += float64(p.X) - (h.originX + (float64(cellX)+0.5)*h.cellW)
			h.originY += float64(p.Y) - (h.originY + (float64(cellY)+0.5)*h.cellH)
		}
		return
	}
	if h.sample == nil {
		h.sample = &menuClickSample{sx: int(p.X), sy: int(p.Y), cx: cellX, cy: cellY}
		return
	}
	s := h.sample
	if s.cx == cellX || s.cy == cellY {
		return // 两次点击必须斜向分开才能同时求出宽和高
	}
	cw := float64(int(p.X)-s.sx) / float64(cellX-s.cx)
	ch := float64(int(p.Y)-s.sy) / float64(cellY-s.cy)
	if cw < 4 || cw > 40 || ch < 8 || ch > 60 {
		h.sample = nil
		return
	}
	h.calibrated = true
	h.cellW, h.cellH = cw, ch
	h.originX = float64(s.sx) - float64(s.cx)*cw
	h.originY = float64(s.sy) - float64(s.cy)*ch
	h.lastRow = -1
	h.sample = nil
}

// menuReadRecord 在 wait 时间内读取一条控制台输入记录。
func menuReadRecord(wait time.Duration) (menuInputRecord, bool) {
	s := &menuWindowsInput
	if err := menuEnsureRaw(); err != nil {
		return menuInputRecord{}, false
	}
	deadline := time.Now().Add(wait)
	for {
		var rec menuInputRecord
		var n uint32
		if r, _, _ := menuProcPeekInput.Call(s.handle, uintptr(unsafe.Pointer(&rec)), 1, uintptr(unsafe.Pointer(&n))); r != 0 && n > 0 {
			var got uint32
			if r, _, _ := menuProcReadInput.Call(s.handle, uintptr(unsafe.Pointer(&rec)), 1, uintptr(unsafe.Pointer(&got))); r != 0 && got > 0 {
				return rec, true
			}
		}
		if time.Now().After(deadline) {
			return menuInputRecord{}, false
		}
		time.Sleep(4 * time.Millisecond)
	}
}

// menuFlushInput 丢弃标定前积压的输入（例如双击启动时残留的事件）。
func menuFlushInput() {
	for {
		rec, ok := menuReadRecord(0)
		if !ok {
			return
		}
		_ = rec
	}
}

// menuClickCell 把光标移到 p 点并单击一次，返回控制台报告的字符格。
func menuClickCell(p menuPoint) (menuPoint, bool) {
	menuSetCursor(p)
	time.Sleep(25 * time.Millisecond)
	menuProcMouseEvent.Call(menuMouseDownFlag, 0, 0, 0, 0)
	menuProcMouseEvent.Call(menuMouseUpFlag, 0, 0, 0, 0)
	deadline := time.Now().Add(800 * time.Millisecond)
	for time.Now().Before(deadline) {
		rec, ok := menuReadRecord(25 * time.Millisecond)
		if !ok || rec.eventType != menuMouseEvent {
			continue
		}
		m := rec.mouseEvent()
		if m.dwButtonState&menuLeftButton != 0 {
			return menuPoint{X: int32(m.x), Y: int32(m.y)}, true
		}
	}
	return menuPoint{}, false
}

// menuCalibrateHover 在 Windows Terminal 里做一次自动标定：窗口在前台时，
// 在自己的文本区里合成两次点击，用控制台回报的字符格求出像素映射，然后把
// 光标放回原处。窗口不在前台就跳过，之后可以用两次真实点击补上。
func menuCalibrateHover() {
	if !menuIsConPTY() {
		return
	}
	var hwnd uintptr
	deadline := time.Now().Add(2500 * time.Millisecond)
	for {
		hwnd = menuTerminalWindow()
		if hwnd != 0 {
			break
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond) // 等窗口尺寸稳定

	org, w, hgt, ok := menuClientRect(hwnd)
	if !ok || w < 240 || hgt < 120 {
		return
	}
	p1 := menuPoint{X: org.X + int32(w*30/100), Y: org.Y + int32(hgt*30/100)}
	p2 := menuPoint{X: org.X + int32(w*80/100), Y: org.Y + int32(hgt*80/100)}

	menuFlushInput()
	saved, hasSaved := menuCursorPos()
	c1, ok1 := menuClickCell(p1)
	if !ok1 {
		if hasSaved {
			menuSetCursor(saved)
		}
		return
	}
	c2, ok2 := menuClickCell(p2)
	if hasSaved {
		menuSetCursor(saved)
	}
	if !ok2 || c1.X == c2.X || c1.Y == c2.Y {
		return
	}
	cw := float64(p2.X-p1.X) / float64(c2.X-c1.X)
	ch := float64(p2.Y-p1.Y) / float64(c2.Y-c1.Y)
	if cw < 4 || cw > 40 || ch < 8 || ch > 60 {
		return
	}
	ox := float64(p1.X) - float64(c1.X)*cw
	oy := float64(p1.Y) - float64(c1.Y)*ch
	// 文本区必然落在客户区内（左边留一点内边距，上面是标签栏）。
	if ox < float64(org.X)-8 || ox > float64(org.X)+80 {
		return
	}
	if oy < float64(org.Y) || oy > float64(org.Y)+200 {
		return
	}
	h := &menuHoverMap
	h.calibrated = true
	h.cellW, h.cellH = cw, ch
	h.originX, h.originY = ox, oy
	h.lastRow = -1
}
