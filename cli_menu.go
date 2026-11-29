package main

// 菜单式 TUI：用 ↑↓ / Enter / Esc / 空格 或鼠标点击操作，不输入任何命令。
// 视觉参照 OpenCode 的 Select 对话框：深底对话框、紫色分组标题、
// 整行橙底黑字的当前项、灰边框与亮色按键提示。
// 按键层（menuKey、readMenuKey、suspendRaw、resumeRaw）由单独的按键文件提供。

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	menuHi     = "\x1b[48;5;208m\x1b[30m" // 当前项：整行橙底黑字（本文件专用）
	menuOrange = "\x1b[38;5;208m"         // 左侧小橙色块 marker
	menuGroup  = "\x1b[35m"               // 分组标题：紫色
	menuBorder = "\x1b[38;5;240m"         // 对话框边框：灰
	menuDark   = "\x1b[48;5;233m"         // 对话框底色：深灰
	menuWhite  = "\x1b[97m"               // 主文字 / 亮色键名
)

// 列表可见行数与对话框宽度按实际窗口大小调整，避免换行打乱鼠标行号。
var (
	menuRows = 16
	menuBox  = 64
)

// menuDrawLine 是自上次清屏以来打印的屏幕行号（0 基）。鼠标事件的 MY 用它
// 与列表项绘制时记录的行号比对，判断点击落在哪一项上。
var menuDrawLine int

// menuMousePos 读取按键层上报的鼠标字符坐标（Kind=="mouse" / "rmouse"）。
func menuMousePos(k menuKey) (mx, my int, ok bool) {
	if k.Kind != "mouse" && k.Kind != "mclick" && k.Kind != "mmove" && k.Kind != "rmouse" {
		return 0, 0, false
	}
	return k.MX, k.MY, true
}

type menuApp struct {
	api     *apiClient
	connErr string
	game    string
}

// runMenuApp 启动全屏菜单；由 interactive() 调用。
func runMenuApp() error {
	menuSetTitle("心灵终结 · 联机版本管家")
	enableVT()
	// 备用屏幕不写入滚动历史：Windows Terminal 右侧不会出现滚动条，
	// 退出时自动恢复原来的屏幕内容。
	fmt.Print("\x1b[?1049h")
	defer fmt.Print("\x1b[?1049l")

	// 菜单按可见字符网格排版；Windows Terminal 下不强制改窗口大小。
	cols, rows := consoleViewport()
	menuBox = cols - 2
	if menuBox > 64 {
		menuBox = 64
	}
	if menuBox < 24 {
		menuBox = 24
	}
	menuRows = rows - 10
	if menuRows > 16 {
		menuRows = 16
	}
	if menuRows < 5 {
		menuRows = 5
	}

	menuEnableMouseTracking()
	defer menuDisableMouseTracking()
	// ConPTY 不转发鼠标移动：用两次合成点击标定像素→字符格，之后轮询光标
	// 实现悬停高亮。经典控制台不需要，也不会改变窗口。
	menuCalibrateHover()

	fmt.Print("\x1b[?25l")       // 隐藏光标，避免重绘时闪烁
	defer fmt.Print("\x1b[?25h") // 退出时恢复
	app := &menuApp{}

	// 游戏目录自动取 EXE 所在目录；connection.json 也从同一目录读取。
	// 即使该目录没有 gamemd.exe，也照常把它当作游戏目录显示，不阻止启动。
	exe, err := os.Executable()
	if err != nil {
		app.connErr = err.Error()
	} else {
		app.game = filepath.Dir(exe)
		cfg, err := loadSettings(filepath.Join(app.game, "connection.json"))
		if err != nil {
			app.connErr = err.Error()
		} else {
			api, err := cfg.client()
			if err != nil {
				app.connErr = err.Error()
			} else {
				app.api = api
			}
		}
	}

	items := []string{
		"服务器状态",
		"约战 tag 列表 / 同步安装",
		"核对本机",
		"找出最接近的 tag",
		"只登记起点",
		"撤销上次安装 / 恢复中断操作",
		"保存本机改动",
		"本地保存列表",
		"发布玩法包",
		"收到的采纳请求",
		"组合玩法 / 发布固定 tag",
		"查看游戏目录",
		"退出",
	}
	descs := []string{
		"查看 /status 摘要",
		"预览 manifest 后确认安装",
		"对比本机与已登记版本",
		"按文件差异排序全部 tag",
		"不改文件，只登记基线",
		"回滚最近一次安装或中断操作",
		"保存共享文件的改动",
		"查看 MO-Version-Local/saves",
		"从本地保存发布玩法包",
		"查看并 accept / reject",
		"空格多选版本，可发布 tag",
		"查看目录（也可按 1）",
		"关闭菜单",
	}

	last := 0
	for {
		// 主菜单：Esc 留在本层；Q 退出；1 直达查看游戏目录。
		choice := app.selectList("主菜单", items, descs, last, true)
		switch choice {
		case -2: // Q
			return nil
		case -3: // 1：查看游戏目录
			app.actionShowGame()
			continue
		case -1:
			app.notice("提示", "已经在主菜单；按 Q 退出。")
			continue
		}
		last = choice
		switch choice {
		case 0:
			app.actionStatus()
		case 1:
			app.actionTags()
		case 2:
			app.actionVerify()
		case 3:
			app.actionDetect()
		case 4:
			app.actionAdopt()
		case 5:
			app.actionUndo()
		case 6:
			app.actionSave()
		case 7:
			app.actionSaves()
		case 8:
			app.actionPublish()
		case 9:
			app.actionOffers()
		case 10:
			app.actionCompose()
		case 11:
			app.actionShowGame()
		case 12:
			app.frame()
			menuLine("  %s再见。%s", tCyan, tReset)
			return nil
		}
	}
}

// 绘制 ----------------------------------------------------------------------

// menuLine 每行以回车开头，兼容 raw 模式（OPOST 关闭）与普通终端模式。
func menuLine(format string, args ...any) {
	fmt.Print("\r")
	fmt.Printf(format, args...)
	fmt.Print("\n")
	menuDrawLine++
}

// menuDarkLine 在深色对话框底色上绘制一行，右侧补空格形成完整的深色面板。
func menuDarkLine(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	fmt.Print("\r", menuDark, line)
	if w := menuVisibleWidth(line); w < menuBox {
		fmt.Print(strings.Repeat(" ", menuBox-w))
	}
	fmt.Print(tReset, "\n")
	menuDrawLine++
}

// menuVisibleWidth 估算显示宽度：CJK 全角字符按两列计，ANSI 序列不计入。
func menuVisibleWidth(s string) int {
	n := 0
	esc := false
	for _, r := range s {
		if esc {
			if r == 'm' {
				esc = false
			}
			continue
		}
		if r == '\x1b' {
			esc = true
			continue
		}
		if r > 0x2e80 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// menuRight 生成把标签右对齐到 width 列所需的空格。
func menuRight(label string, width int) string {
	pad := width - menuVisibleWidth(label)
	if pad <= 0 {
		return label
	}
	return strings.Repeat(" ", pad) + label
}

// menuTitleLine 对话框标题：左对齐紫色分组名，右上角灰字 esc。
func menuTitleLine(title, hint string) {
	pad := menuBox - 2 - menuVisibleWidth(title) - menuVisibleWidth(hint)
	if pad < 1 {
		pad = 1
	}
	menuDarkLine("  %s%s%s%s%s", menuGroup, title, strings.Repeat(" ", pad), tDim, hint)
}

// menuSelectedRow 当前项：左侧橙色小方块，整行橙底黑字，右侧灰标签。
func menuSelectedRow(mark, title, label string) {
	prefixW := 4 // 两个空格 + ▌ + 一个空格
	markPart := ""
	if mark != "" {
		markPart = mark + " "
		prefixW += menuVisibleWidth(mark) + 1
	}
	text := title + menuRight(label, menuBox-prefixW-menuVisibleWidth(title))
	fmt.Print("\r", menuDark, "  ", menuOrange, "▌", tReset, " ")
	fmt.Print(menuHi, markPart, text, tReset, "\n")
	menuDrawLine++
}

// menuPlainRow 普通项：灰白主文字，深灰次要文字右对齐。
func menuPlainRow(mark, title, label string) {
	prefix := "    " // 与选中行的「两空格 + ▌ + 空格」对齐
	if mark != "" {
		prefix += mark + " "
	}
	pad := menuBox - menuVisibleWidth(prefix) - menuVisibleWidth(title) - menuVisibleWidth(label)
	if pad < 1 {
		pad = 1
	}
	menuDarkLine("%s%s%s%s%s%s", menuWhite, prefix, title, strings.Repeat(" ", pad), tDim, label)
}

func menuFooter() {
	menuDarkLine("%s%s", menuBorder, strings.Repeat("─", menuBox))
	menuDarkLine("  %s↑↓/点击%s 选择   %sEnter/单击%s 确认   %sEsc%s 返回   %sQ%s 退出",
		menuWhite, tDim, menuWhite, tDim, menuWhite, tDim, menuWhite, tDim)
}

// menuListTop 返回滚动列表当前可见的第一项下标。
func menuListTop(sel, n int) int {
	if n <= 0 {
		return 0
	}
	top := sel - menuRows + 1
	if top < 0 {
		top = 0
	}
	if top+menuRows > n {
		top = n - menuRows
	}
	if top < 0 {
		top = 0
	}
	return top
}

// menuDesc 安全读取描述文本。
func menuDesc(descs []string, i int) string {
	if i >= 0 && i < len(descs) {
		return descs[i]
	}
	return ""
}

// menuRepaintRow 把光标移到指定屏幕行重画该行，不整屏清屏，鼠标悬停时不会闪。
func menuRepaintRow(y int, draw func()) {
	fmt.Printf("\x1b[%d;1H", y+1)
	saved := menuDrawLine
	draw()
	menuDrawLine = saved
}

func (m *menuApp) frame() {
	m.drawFrame(true)
}

// drawFrame 重画整页。clear=false 时只把光标移回左上角逐行覆盖，不整屏
// 清屏，用于键盘上下移动导致的滚动重绘，避免闪一下黑屏。
func (m *menuApp) drawFrame(clear bool) {
	if clear {
		fmt.Print("\x1b[2J")
	}
	fmt.Print("\x1b[H")
	menuDrawLine = 0 // 从屏幕第 0 行开始计数

	left := "╭─ 心灵终结 · 联机版本管家"
	right := "esc ─╮"
	pad := menuBox - menuVisibleWidth(left) - menuVisibleWidth(right)
	if pad < 1 {
		pad = 1
	}
	menuDarkLine("%s%s%s%s%s", menuBorder, left, strings.Repeat("─", pad), tDim, right)
	subtitle := "  原生文件读写 · 无浏览器依赖"
	menuDarkLine("%s│%s%s%s│", menuBorder, subtitle,
		strings.Repeat(" ", menuBox-2-menuVisibleWidth(subtitle)), menuBorder)
	menuDarkLine("%s╰%s╯", menuBorder, strings.Repeat("─", menuBox-2))

	menuTitleLine("状态", "esc")
	game := tYellow + "未识别到 EXE 所在目录"
	if m.game != "" {
		game = tGreen + m.game
	}
	conn := tGreen + "已连接"
	if m.api == nil {
		conn = tRed + "未连接：" + menuShort(m.connErr, 50)
	}
	menuDarkLine("  %s游戏目录（随 EXE 所在目录自动识别）%s：%s", menuWhite, tDim, game)
	menuDarkLine("  %s服务器%s：%s", menuWhite, tDim, conn)
}

func menuShort(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// waitAny 等同于“按任意键继续”：鼠标点击（mouse / rmouse）也直接返回。
func (m *menuApp) waitAny() {
	menuLine("  %s按 Enter 继续…%s", tDim, tReset)
	// Ignore mouse events here: the click that opened the action can still be
	// queued, and consuming it would make the result screen flash and vanish.
	for {
		k, err := readMenuKey()
		if err != nil || k.Kind == "enter" || k.Kind == "esc" || k.Kind == "char" {
			return
		}
	}
}

func (m *menuApp) notice(title, msg string) {
	m.frame()
	menuTitleLine(title, "esc")
	menuDarkLine("  %s%s", menuWhite, msg)
	menuFooter()
	m.waitAny()
}

// runCmd 统一包裹 cmd*：先清屏画好页头，再退出 raw、执行，执行后恢复并暂停等待按键。
func (m *menuApp) runCmd(fn func() error) {
	m.frame()
	menuTitleLine("执行结果", "esc")
	suspendRaw()
	err := fn()
	resumeRaw()
	menuLine("")
	if err != nil {
		menuLine("  %s✗ %s%s", tRed, err, tReset)
	} else {
		menuLine("  %s✓ 完成%s", tGreen, tReset)
	}
	m.waitAny()
}

func (m *menuApp) requireGame() bool {
	if strings.TrimSpace(m.game) == "" {
		m.notice("需要游戏目录", "未能识别 EXE 所在目录；程序会自动使用 EXE 所在目录作为游戏目录。")
		return false
	}
	return true
}

func (m *menuApp) requireAPI() bool {
	if m.api == nil {
		m.notice("需要服务器连接", "connection.json 不可用："+menuShort(m.connErr, 120))
		return false
	}
	return true
}

func (m *menuApp) fetchStatus() (*statusData, bool) {
	if !m.requireAPI() {
		return nil, false
	}
	var s statusData
	if err := m.api.getJSON("/status", &s); err != nil {
		m.notice("服务器状态", "获取 /status 失败："+err.Error())
		return nil, false
	}
	return &s, true
}

// 控件 ----------------------------------------------------------------------

// selectList 返回选中下标；Esc 返回 -1。allowQuit 时 Q 返回 -2、1 返回 -3。
func (m *menuApp) selectList(title string, items, descs []string, initial int, allowQuit bool) int {
	sel := initial
	if sel < 0 || sel >= len(items) {
		sel = 0
	}
	var rowsY map[int]int
	var rowItem map[int]int
	top := 0

	render := func(clear bool) {
		m.drawFrame(clear)
		menuTitleLine(title, "esc")
		rowsY = map[int]int{}   // 可见项下标 -> 绘制时的屏幕行 Y
		rowItem = map[int]int{} // 屏幕行 Y -> 可见项下标
		top = menuListTop(sel, len(items))
		if len(items) == 0 {
			menuDarkLine("  %s（无可选项目）%s", tDim, "")
		} else {
			if top > 0 {
				menuDarkLine("  %s⋮ 上方还有 %d 项%s", tDim, top, "")
			}
			for i := top; i < len(items) && i < top+menuRows; i++ {
				rowsY[i] = menuDrawLine
				rowItem[menuDrawLine] = i
				if i == sel {
					menuSelectedRow("", items[i], menuDesc(descs, i))
				} else {
					menuPlainRow("", items[i], menuDesc(descs, i))
				}
			}
			if top+menuRows < len(items) {
				menuDarkLine("  %s⋮ 下方还有 %d 项%s", tDim, len(items)-top-menuRows, "")
			}
		}
		menuFooter()
	}

	// 移动选中项：同一屏内只重画旧行和新行（和悬停一样不闪）；
	// 需要滚动时才整页覆盖重画，且不清屏。
	drawItem := func(i int, selected bool) {
		if selected {
			menuSelectedRow("", items[i], menuDesc(descs, i))
		} else {
			menuPlainRow("", items[i], menuDesc(descs, i))
		}
	}
	moveSel := func(old, new int) {
		if old == new || old < 0 || new < 0 || old >= len(items) || new >= len(items) {
			return
		}
		if menuListTop(new, len(items)) != top {
			render(false)
			return
		}
		menuRepaintRow(rowsY[old], func() { drawItem(old, false) })
		menuRepaintRow(rowsY[new], func() { drawItem(new, true) })
	}
	render(true)

	for {
		k, err := readMenuKey()
		if err != nil {
			return -1
		}
		switch k.Kind {
		case "mmove":
			// 鼠标悬停：只高亮该项，不进入；同一屏内只重画两行。
			if _, my, ok := menuMousePos(k); ok {
				if idx, hit := rowItem[my]; hit && idx != sel {
					moveSel(sel, idx)
					sel = idx
				}
			}
		case "mclick", "mouse":
			// 单击 = Enter：进入鼠标所指（当前高亮）的项。
			if len(items) == 0 {
				return -1
			}
			if _, my, ok := menuMousePos(k); ok {
				if idx, hit := rowItem[my]; hit {
					sel = idx
				}
			}
			return sel
		case "up":
			if len(items) > 0 {
				old := sel
				sel = (sel - 1 + len(items)) % len(items)
				moveSel(old, sel)
			}
		case "down":
			if len(items) > 0 {
				old := sel
				sel = (sel + 1) % len(items)
				moveSel(old, sel)
			}
		case "home":
			old := sel
			sel = 0
			moveSel(old, sel)
		case "end":
			if len(items) > 0 {
				old := sel
				sel = len(items) - 1
				moveSel(old, sel)
			}
		case "enter":
			if len(items) == 0 {
				return -1
			}
			return sel
		case "esc":
			return -1
		case "char":
			if allowQuit {
				switch k.Rune {
				case 'q', 'Q':
					return -2
				case '1':
					return -3
				}
			}
		}
	}
}

// multiSelect 空格勾选、Enter 确认返回下标集合；Esc 返回 nil。
func (m *menuApp) multiSelect(title string, items, descs []string) []int {
	sel := 0
	checked := map[int]bool{}
	var rowsY map[int]int
	var rowItem map[int]int
	top := 0

	mark := func(i int) string {
		if checked[i] {
			return "✔"
		}
		return "○"
	}
	countChecked := func() int {
		n := 0
		for _, v := range checked {
			if v {
				n++
			}
		}
		return n
	}

	var countRow int
	render := func(clear bool) {
		m.drawFrame(clear)
		menuTitleLine(title, "esc")
		menuDarkLine("  %s空格%s 勾选 / 取消   %s点击勾选%s / 取消   %sEnter%s 确认",
			menuWhite, tDim, menuWhite, tDim, menuWhite, tDim)
		rowsY = map[int]int{}   // 可见项下标 -> 绘制时的屏幕行 Y
		rowItem = map[int]int{} // 屏幕行 Y -> 可见项下标
		top = menuListTop(sel, len(items))
		if len(items) == 0 {
			menuDarkLine("  %s（无可选项目）%s", tDim, "")
		} else {
			if top > 0 {
				menuDarkLine("  %s⋮ 上方还有 %d 项%s", tDim, top, "")
			}
			for i := top; i < len(items) && i < top+menuRows; i++ {
				rowsY[i] = menuDrawLine
				rowItem[menuDrawLine] = i
				if i == sel {
					menuSelectedRow(mark(i), items[i], menuDesc(descs, i))
				} else {
					menuPlainRow(mark(i), items[i], menuDesc(descs, i))
				}
			}
			if top+menuRows < len(items) {
				menuDarkLine("  %s⋮ 下方还有 %d 项%s", tDim, len(items)-top-menuRows, "")
			}
		}
		countRow = menuDrawLine
		menuDarkLine("  %s已勾选 %d 项%s", tYellow, countChecked(), "")
		menuFooter()
	}

	drawItem := func(i int, selected bool) {
		if selected {
			menuSelectedRow(mark(i), items[i], menuDesc(descs, i))
		} else {
			menuPlainRow(mark(i), items[i], menuDesc(descs, i))
		}
	}
	redrawCount := func() {
		menuRepaintRow(countRow, func() {
			menuDarkLine("  %s已勾选 %d 项%s", tYellow, countChecked(), "")
		})
	}
	moveSel := func(old, new int) {
		if old == new || old < 0 || new < 0 || old >= len(items) || new >= len(items) {
			return
		}
		if menuListTop(new, len(items)) != top {
			render(false)
			return
		}
		menuRepaintRow(rowsY[old], func() { drawItem(old, false) })
		menuRepaintRow(rowsY[new], func() { drawItem(new, true) })
	}
	toggle := func(i int) {
		checked[i] = !checked[i]
		menuRepaintRow(rowsY[i], func() { drawItem(i, i == sel) })
		redrawCount()
	}
	render(true)

	for {
		k, err := readMenuKey()
		if err != nil {
			return nil
		}
		switch k.Kind {
		case "mmove":
			// 悬停：只高亮，不勾选；同一屏内只重画两行。
			if _, my, ok := menuMousePos(k); ok {
				if idx, hit := rowItem[my]; hit && idx != sel {
					moveSel(sel, idx)
					sel = idx
				}
			}
		case "mclick", "mouse":
			// 单击 = 空格：切换鼠标所指（当前高亮）项的勾选，Enter 确认。
			if len(items) == 0 {
				break
			}
			if _, my, ok := menuMousePos(k); ok {
				if idx, hit := rowItem[my]; hit {
					if idx != sel {
						moveSel(sel, idx)
						sel = idx
					}
				}
			}
			toggle(sel)
		case "up":
			if len(items) > 0 {
				old := sel
				sel = (sel - 1 + len(items)) % len(items)
				moveSel(old, sel)
			}
		case "down":
			if len(items) > 0 {
				old := sel
				sel = (sel + 1) % len(items)
				moveSel(old, sel)
			}
		case "home":
			old := sel
			sel = 0
			moveSel(old, sel)
		case "end":
			if len(items) > 0 {
				old := sel
				sel = len(items) - 1
				moveSel(old, sel)
			}
		case "space":
			if len(items) > 0 {
				toggle(sel)
			}
		case "char":
			if k.Rune == ' ' && len(items) > 0 {
				toggle(sel)
			}
		case "enter":
			out := make([]int, 0, len(checked))
			for i := range items {
				if checked[i] {
					out = append(out, i)
				}
			}
			return out
		case "esc":
			return nil
		}
	}
}

// inputText 文本输入控件：char / space 输入，backspace 删除，Enter 确认，Esc 取消。
func (m *menuApp) inputText(title, prompt, initial string) (string, bool) {
	chars := []rune(initial)
	for {
		m.frame()
		menuTitleLine(title, "esc")
		menuDarkLine("%s╭─ %s", menuBorder, prompt)
		menuDarkLine("%s╰─%s%s %s█", menuBorder, tGreen, menuWhite+string(chars), "")
		menuDarkLine("  %sEnter%s 确认   %sEsc%s 取消", menuWhite, tDim, menuWhite, tDim)
		menuFooter()

		k, err := readMenuKey()
		if err != nil {
			return "", false
		}
		switch k.Kind {
		case "mouse", "rmouse":
			// 文本输入只接受键盘；鼠标事件忽略。
		case "char":
			if k.Rune != 0 {
				chars = append(chars, k.Rune)
			}
		case "space":
			chars = append(chars, ' ')
		case "backspace":
			if len(chars) > 0 {
				chars = chars[:len(chars)-1]
			}
		case "enter":
			return strings.TrimSpace(string(chars)), true
		case "esc":
			return "", false
		}
	}
}

// 菜单动作 ------------------------------------------------------------------

func (m *menuApp) actionStatus() {
	if !m.requireAPI() {
		return
	}
	m.runCmd(func() error { return cmdStatus(m.api) })
}

func (m *menuApp) actionTags() {
	s, ok := m.fetchStatus()
	if !ok {
		return
	}
	items, descs := []string{}, []string{}
	for _, t := range s.Tags {
		items = append(items, t.Name)
		descs = append(descs, t.ID+" · "+t.Author+" · "+t.Created)
	}
	idx := m.selectList("约战 tag · 选择安装", items, descs, 0, false)
	if idx < 0 {
		return
	}
	tag := s.Tags[idx]

	// manifest 预览：列出 changes 数量与路径。
	mf, err := fetchManifest(m.api, tag.Commit)
	if err != nil {
		m.notice("manifest 预览", "读取失败："+err.Error())
		return
	}
	var before []fileRecord
	if info, err := os.Stat(m.game); err == nil && info.IsDir() {
		if local, err := scanGame(m.game, false); err == nil {
			before = local.Files
		}
	}
	diffs := changes(before, mf.Files)

	m.frame()
	menuTitleLine("manifest 预览", "esc")
	menuDarkLine("  %stag%s：%s（%s）", menuGroup, tDim, tag.Name, tag.ID)
	menuDarkLine("  %scommit%s：%s  %sfiles%s：%d  %sbase%s：%d",
		menuWhite, tDim, mf.Commit, menuWhite, tDim, len(mf.Files), menuWhite, tDim, len(mf.Base))
	scope := "与本机共享文件的差异"
	if before == nil {
		scope = "未识别游戏目录，按全量新增预览"
	}
	menuDarkLine("  %s：%s%d%s 处", scope, tYellow, len(diffs), "")
	for i, d := range diffs {
		if i >= 40 {
			menuDarkLine("  %s… 其余 %d 项省略%s", tDim, len(diffs)-i, "")
			break
		}
		mark := "*"
		switch {
		case d.Old == nil && d.H != nil:
			mark = "+"
		case d.H == nil:
			mark = "-"
		}
		menuDarkLine("    %s %s", mark, d.P)
	}
	m.waitAny()

	if !m.requireGame() {
		return
	}
	choice := m.selectList("确认安装", []string{"确认安装", "返回"},
		[]string{"按预览写入游戏目录", "不改动任何文件"}, 0, false)
	if choice != 0 {
		return
	}
	m.runCmd(func() error { return cmdSync(m.api, m.game, tag.ID, true) })
}

func (m *menuApp) actionVerify() {
	if !m.requireGame() || !m.requireAPI() {
		return
	}
	m.runCmd(func() error { return cmdVerify(m.api, m.game) })
}

func (m *menuApp) actionDetect() {
	if !m.requireGame() || !m.requireAPI() {
		return
	}
	m.runCmd(func() error { return cmdDetect(m.api, m.game) })
}

func (m *menuApp) actionAdopt() {
	s, ok := m.fetchStatus()
	if !ok || !m.requireGame() {
		return
	}
	items, descs := []string{}, []string{}
	for _, t := range s.Tags {
		items = append(items, t.Name)
		descs = append(descs, t.ID+" · "+t.Author)
	}
	idx := m.selectList("只登记起点 · 选择 tag", items, descs, 0, false)
	if idx < 0 {
		return
	}
	id := s.Tags[idx].ID
	m.runCmd(func() error { return cmdAdopt(m.api, m.game, id) })
}

func (m *menuApp) actionUndo() {
	idx := m.selectList("撤销 / 恢复", []string{"撤销上次安装", "恢复中断操作"},
		[]string{"回滚最近一次安装的备份", "继续被中断的安装"}, 0, false)
	if idx < 0 || !m.requireGame() {
		return
	}
	recover := idx == 1
	m.runCmd(func() error { return cmdUndo(m.game, recover) })
}

func (m *menuApp) actionSave() {
	if !m.requireGame() {
		return
	}
	title, ok := m.inputText("保存本机改动", "标题", "")
	if !ok || strings.TrimSpace(title) == "" {
		return
	}
	author, ok := m.inputText("保存本机改动", "昵称", "")
	if !ok || strings.TrimSpace(author) == "" {
		return
	}
	m.runCmd(func() error { return cmdSave(m.game, title, author) })
}

type menuSaveRow struct {
	ID, Title, Author, Created string
	Count                      int
}

func menuListSaves(game string) []menuSaveRow {
	root := moSaveDir(game, "saves")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	rows := make([]menuSaveRow, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() || !moSaveHex32(e.Name()) {
			continue
		}
		var info moSaveInfo
		if err := moSaveReadJSON(moSaveDir(game, "saves", e.Name(), "info.json"), &info); err != nil {
			continue
		}
		if info.ID == "" {
			info.ID = e.Name()
		}
		rec, err := moSaveGet(game, e.Name())
		if err != nil {
			continue
		}
		rows = append(rows, menuSaveRow{
			ID: info.ID, Title: info.Title, Author: info.Author,
			Created: info.Created, Count: len(rec.Delta),
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Created > rows[j].Created })
	return rows
}

func (m *menuApp) actionSaves() {
	if !m.requireGame() {
		return
	}
	m.runCmd(func() error { return cmdSaves(m.game) })
}

func (m *menuApp) actionPublish() {
	if !m.requireGame() || !m.requireAPI() {
		return
	}
	rows := menuListSaves(m.game)
	if len(rows) == 0 {
		m.notice("发布玩法包", "暂无本地保存，请先使用「保存本机改动」。")
		return
	}
	items, descs := []string{}, []string{}
	for _, r := range rows {
		items = append(items, r.Title)
		descs = append(descs, r.ID+" · "+r.Author+" · "+r.Created+" · "+fmt.Sprint(r.Count)+" 项改动")
	}
	idx := m.selectList("发布玩法包 · 选择本地保存", items, descs, 0, false)
	if idx < 0 {
		return
	}
	name, ok := m.inputText("发布玩法包", "玩法名", "")
	if !ok || strings.TrimSpace(name) == "" {
		return
	}
	author, ok := m.inputText("发布玩法包", "昵称", "")
	if !ok || strings.TrimSpace(author) == "" {
		return
	}
	modes := []string{"new", "update", "fork"}
	modeIdx := m.selectList("发布方式", modes,
		[]string{"发布为新玩法", "更新已有玩法", "派生为新玩法"}, 0, false)
	if modeIdx < 0 {
		return
	}
	saveID, mode := rows[idx].ID, modes[modeIdx]
	m.runCmd(func() error { return cmdPublish(m.api, m.game, saveID, name, author, mode) })
}

func (m *menuApp) actionOffers() {
	if !m.requireAPI() {
		return
	}
	m.runCmd(func() error { return cmdOffers(m.api) })

	s, ok := m.fetchStatus()
	if !ok {
		return
	}
	pending := make([]offerInfo, 0, len(s.Offers))
	for _, o := range s.Offers {
		if o.Status == "待采纳" {
			pending = append(pending, o)
		}
	}
	if len(pending) == 0 {
		m.notice("收到的采纳请求", "暂无待采纳的请求。")
		return
	}
	items, descs := []string{}, []string{}
	for _, o := range pending {
		items = append(items, o.ID)
		descs = append(descs, "作者 "+o.Author+" · 目标 "+o.Target)
	}
	idx := m.selectList("收到的采纳请求 · 选择", items, descs, 0, false)
	if idx < 0 {
		return
	}
	choices := []string{"accept", "reject"}
	decision := m.selectList("处理方式", choices, []string{"采纳该改动", "拒绝该改动"}, 0, false)
	if decision < 0 {
		return
	}
	author, ok := m.inputText("处理采纳请求", "昵称", "")
	if !ok || strings.TrimSpace(author) == "" {
		return
	}
	offerID, accept := pending[idx].ID, decision == 0
	m.runCmd(func() error { return cmdReview(m.api, offerID, accept, author) })
}

func (m *menuApp) actionCompose() {
	s, ok := m.fetchStatus()
	if !ok {
		return
	}
	revs := s.Revisions
	items, descs := []string{}, []string{}
	for _, r := range revs {
		items = append(items, r.Name+"（"+r.ID+"）")
		descs = append(descs, r.Author+" · "+r.Created)
	}
	chosen := m.multiSelect("组合玩法 · 空格多选版本", items, descs)
	if chosen == nil {
		return
	}
	author, ok := m.inputText("组合玩法", "作者昵称", "")
	if !ok || strings.TrimSpace(author) == "" {
		return
	}
	pub := m.selectList("是否发布固定 tag", []string{"不发布，仅生成组合", "发布固定 tag"},
		[]string{"生成组合版本", "同时发布一个 tag"}, 0, false)
	if pub < 0 {
		return
	}
	tagName := ""
	if pub == 1 {
		tagName, ok = m.inputText("发布固定 tag", "tag 名称", "")
		if !ok || strings.TrimSpace(tagName) == "" {
			return
		}
	}
	ids := make([]string, 0, len(chosen))
	for _, i := range chosen {
		ids = append(ids, revs[i].ID)
	}
	m.runCmd(func() error { return cmdCompose(m.api, ids, author, tagName) })
}

// actionShowGame 只读展示自动识别到的游戏目录，不再进入文本输入。
func (m *menuApp) actionShowGame() {
	if strings.TrimSpace(m.game) == "" {
		m.notice("查看游戏目录", "未能识别 EXE 所在目录。")
		return
	}
	m.notice("查看游戏目录", "游戏目录（随 EXE 所在目录自动识别）："+m.game)
}
