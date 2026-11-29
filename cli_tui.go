package main

// OpenCode-style interactive shell: banner, slash commands, status bar,
// colored prompt and clean separators. No third-party dependencies.

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

const (
	tReset  = "\x1b[0m"
	tDim    = "\x1b[2m"
	tBold   = "\x1b[1m"
	tGreen  = "\x1b[32m"
	tCyan   = "\x1b[36m"
	tRed    = "\x1b[31m"
	tYellow = "\x1b[33m"
)

type tuiShell struct {
	in     *bufio.Reader
	game   string
	server string
	token  bool
}

func runTUI() error {
	enableVT()
	shell := &tuiShell{in: bufio.NewReader(os.Stdin)}
	shell.banner()
	shell.askGame()

	fmt.Printf("\n  %s输入 %s/help%s 查看命令，%s/quit%s 退出%s\n\n",
		tDim, tCyan, tDim, tCyan, tDim, tReset)

	for {
		fmt.Printf("%s  ╭─%s %s%s%s %s\n", tDim, tReset, tBold, "mo", tReset, shell.statusLine())
		fmt.Printf("%s  ╰─%s%s %s", tDim, tReset, tGreen, "❯ ")
		line, err := shell.in.ReadString('\n')
		fmt.Print(tReset)
		if err != nil {
			fmt.Println()
			return nil
		}
		text := strings.TrimSpace(line)
		if text == "" {
			continue
		}
		if strings.EqualFold(text, "/quit") || strings.EqualFold(text, "/exit") || strings.EqualFold(text, "quit") {
			fmt.Printf("\n  %s再见。%s\n\n", tCyan, tReset)
			return nil
		}
		if strings.EqualFold(text, "/help") || strings.EqualFold(text, "help") {
			shell.help()
			continue
		}
		args := shell.translate(text)
		if args == nil {
			fmt.Printf("  %s未知命令。输入 /help 查看可用命令。%s\n", tRed, tReset)
			continue
		}
		if len(args) == 0 {
			continue // command was handled internally (e.g. /game)
		}
		fmt.Printf("  %s▸ %s%s%s\n", tDim, tReset, strings.Join(args, " "), tReset)
		err = runCLI(args)
		if err != nil {
			fmt.Printf("  %s✗ %s%s\n", tRed, err, tReset)
		} else {
			fmt.Printf("  %s✓ 完成%s\n", tGreen, tReset)
		}
		fmt.Printf("%s  ─────────────────────────────────────────────────────────%s\n", tDim, tReset)
	}
}

func (s *tuiShell) banner() {
	fmt.Print("\x1b[2J\x1b[H") // clear screen, cursor home
	fmt.Printf("%s╭──────────────────────────────────────────────────────────────╮%s\n", tCyan, tReset)
	fmt.Printf("%s│%s  %s心灵终结 · 联机版本管家%s   %sCLI%s\n", tCyan, tReset, tBold, tReset, tDim, tReset)
	fmt.Printf("%s│%s  %s原生文件读写 · 无浏览器依赖%s\n", tCyan, tReset, tDim, tReset)
	fmt.Printf("%s╰──────────────────────────────────────────────────────────────╯%s\n", tCyan, tReset)
}

func (s *tuiShell) statusLine() string {
	game := s.game
	if game == "" {
		game = tYellow + "未设置游戏目录" + tReset
	}
	return fmt.Sprintf("%s游戏目录: %s%s", tDim, game, tReset)
}

func (s *tuiShell) askGame() {
	fmt.Printf("\n  %s游戏目录%s（直接回车跳过，之后可用 %s/game <目录>%s 设置）：\n", tBold, tReset, tCyan, tReset)
	fmt.Printf("  %s❯ %s", tGreen, tReset)
	line, err := s.in.ReadString('\n')
	if err != nil {
		return
	}
	s.game = strings.Trim(strings.TrimSpace(line), "\"")
}

func (s *tuiShell) help() {
	fmt.Printf("\n  %s命令%s\n", tBold, tReset)
	rows := [][2]string{
		{"/game <目录>", "设置游戏根目录（含 gamemd.exe）"},
		{"/status, /tags, /check", "服务器状态 / tag 列表 / 连接测试"},
		{"/sync <tag> [--yes]", "预览并安装 tag"},
		{"/verify, /detect, /adopt", "核对版本 / 找最接近 tag / 只登记起点"},
		{"/undo, /recover", "撤销安装 / 恢复中断操作"},
		{"/save <标题> <昵称>", "保存本机改动"},
		{"/saves, /publish, /offers, /review", "本地保存 / 发布 / 收件箱 / 处理采纳"},
		{"/compose <版本...> --author <昵称> [--tag <名>]", "组合玩法 / 发布固定 tag"},
		{"/quit", "退出"},
	}
	for _, r := range rows {
		fmt.Printf("    %s%-20s%s %s\n", tCyan, r[0], tReset, r[1])
	}
	fmt.Println()
}

// translate maps slash commands (and bare words) to CLI arguments.
func (s *tuiShell) translate(text string) []string {
	parts := splitArgs(strings.TrimSpace(text))
	if len(parts) == 0 {
		return nil
	}
	if strings.HasPrefix(parts[0], "/") {
		parts[0] = strings.TrimPrefix(parts[0], "/")
	}
	switch parts[0] {
	case "game":
		if len(parts) < 2 {
			fmt.Printf("  %s用法：/game <目录>%s\n", tYellow, tReset)
			return nil
		}
		s.game = strings.Trim(strings.Join(parts[1:], " "), "\"")
		fmt.Printf("  %s✓ 游戏目录已设为 %s%s\n", tGreen, s.game, tReset)
		return []string{}
	case "status", "tags", "check", "verify", "detect", "saves", "offers", "undo", "recover", "help":
		return withGame(parts, s.game)
	case "sync", "adopt", "save", "publish", "review", "compose":
		return withGame(parts, s.game)
	}
	return nil
}

func withGame(args []string, game string) []string {
	for _, a := range args {
		if a == "--game" {
			return args
		}
	}
	if game == "" {
		fmt.Printf("  %s请先用 /game 设置游戏目录。%s\n", tYellow, tReset)
		return []string{}
	}
	return append([]string{"--game", game}, args...)
}
