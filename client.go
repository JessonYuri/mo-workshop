package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Menu-driven terminal client. With no arguments it opens the interactive
// menu (arrow keys + Enter; no commands to type). Arguments keep the classic
// CLI for scripting.

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		if err := runMenuApp(); err != nil {
			fmt.Fprintln(os.Stderr, "错误：", err)
		}
		return
	}
	if err := runCLI(args); err != nil {
		fmt.Fprintln(os.Stderr, "错误：", err)
		fmt.Println("按回车退出。")
		var line string
		fmt.Scanln(&line)
		os.Exit(1)
	}
}

func usage() {
	fmt.Print(`心灵终结 · 联机版本管家

直接双击或不开参数运行会启动菜单界面（方向键选择、回车确认）；带参数时使用命令行。

用法：mo-workshop [全局选项] <命令> [参数]

全局选项：
  --game <目录>        覆盖游戏目录（默认 EXE 所在目录）
  --config <文件>      connection.json（默认 EXE 同目录）

命令：
  status                      查看玩法库状态
  tags                        列出约战 tag
  check                       测试服务器连接

  sync <tag|编号> [--yes]     预览并安装 tag（默认先预览）
  verify                      核对本机与已装版本
  detect                      找出与本机最接近的 tag
  adopt <tag|编号>            只登记当前版本，不改动文件
  undo                        撤销上次安装
  recover                     恢复中断的安装

  save <标题> <昵称>          保存本机共享文件的改动
  saves                       列出本地保存
  publish <保存编号> <玩法名> <昵称> [new|update|fork]
                              发布玩法包（默认 new）
  offers                      查看收到的采纳请求
  review <编号> <accept|reject> <昵称>

  compose <版本编号...> [--author <昵称>] [--tag <名称>] [--yes]
                              组合玩法；--tag 会发布固定 tag
`)
}

func runCLI(args []string) error {
	game := ""
	config := ""
	for len(args) > 0 && strings.HasPrefix(args[0], "--") {
		switch args[0] {
		case "--game":
			if len(args) < 2 {
				return fmt.Errorf("--game 缺少目录")
			}
			game, args = args[1], args[2:]
		case "--config":
			if len(args) < 2 {
				return fmt.Errorf("--config 缺少文件")
			}
			config, args = args[1], args[2:]
		case "--help", "-h":
			usage()
			return nil
		default:
			return fmt.Errorf("未知选项 %s", args[0])
		}
	}
	if len(args) == 0 {
		usage()
		return nil
	}
	cmd, rest := args[0], args[1:]
	if cmd == "help" {
		usage()
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	homeDir := filepath.Dir(exe)
	if game == "" {
		game = homeDir // EXE and connection.json live in the game directory
	}
	if config == "" {
		config = filepath.Join(homeDir, "connection.json")
	}
	cfg, err := loadSettings(config)
	if err != nil {
		return err
	}
	api, err := cfg.client()
	if err != nil {
		return err
	}
	switch cmd {
	case "check":
		var s statusData
		if err := api.getJSON("/status", &s); err != nil {
			return err
		}
		fmt.Printf("连接成功，服务版本=%d，官方底版=%s\n", s.Format, s.Base)
		return nil
	case "status":
		return cmdStatus(api)
	case "tags":
		return cmdTags(api)
	case "sync":
		if len(rest) < 1 {
			return fmt.Errorf("用法：sync <tag|编号> [--yes]")
		}
		return cmdSync(api, game, rest[0], hasFlag(rest[1:], "--yes"))
	case "verify":
		return cmdVerify(api, game)
	case "detect":
		return cmdDetect(api, game)
	case "adopt":
		if len(rest) < 1 {
			return fmt.Errorf("用法：adopt <tag|编号>")
		}
		return cmdAdopt(api, game, rest[0])
	case "undo":
		return cmdUndo(game, false)
	case "recover":
		return cmdUndo(game, true)
	case "save":
		if len(rest) < 2 {
			return fmt.Errorf("用法：save <标题> <昵称>")
		}
		return cmdSave(game, rest[0], rest[1])
	case "saves":
		return cmdSaves(game)
	case "publish":
		if len(rest) < 3 {
			return fmt.Errorf("用法：publish <保存编号> <玩法名> <昵称> [new|update|fork]")
		}
		mode := "new"
		if len(rest) > 3 {
			mode = rest[3]
		}
		return cmdPublish(api, game, rest[0], rest[1], rest[2], mode)
	case "offers":
		return cmdOffers(api)
	case "review":
		if len(rest) < 3 {
			return fmt.Errorf("用法：review <编号> <accept|reject> <昵称>")
		}
		return cmdReview(api, rest[0], rest[1] == "accept", rest[2])
	case "compose":
		var author, tag string
		ids := []string{}
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
			case "--author":
				i++
				if i < len(rest) {
					author = rest[i]
				}
			case "--tag":
				i++
				if i < len(rest) {
					tag = rest[i]
				}
			case "--yes":
			default:
				ids = append(ids, rest[i])
			}
		}
		if author == "" {
			return fmt.Errorf("compose 需要 --author <昵称>")
		}
		if tag != "" && !hasFlag(rest, "--yes") {
			fmt.Printf("将发布固定 tag「%s」，按回车确认，或加 --yes 跳过确认：", tag)
			var line string
			fmt.Scanln(&line)
		}
		return cmdCompose(api, ids, author, tag)
	default:
		return fmt.Errorf("未知命令 %s（用 help 查看用法）", cmd)
	}
}

// splitArgs tokenizes a command line, honouring double quotes so paths with spaces work.
func splitArgs(s string) []string {
	var out []string
	var cur strings.Builder
	quoted := false
	for _, r := range s {
		switch {
		case r == '"':
			quoted = !quoted
		case (r == ' ' || r == '\t') && !quoted:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func hasFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}
