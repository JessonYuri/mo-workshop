package main

// Command-line combination / tag publishing with interactive conflict handling.
// All game-file access is native; no browser / WebUI is involved.

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
)

func cmdCompose(api *apiClient, ids []string, author, tagName string) error {
	// Conflict response parsing (kept local so cli_types.go stays untouched).
	type conflictField struct {
		Key   string `json:"key"`
		Field string `json:"field"`
		Base  string `json:"base"`
		Left  string `json:"left"`
		Right string `json:"right"`
	}
	type composeConflict struct {
		Token    string          `json:"token"`
		Path     string          `json:"path"`
		Incoming string          `json:"incoming"`
		Base     *string         `json:"base"`
		Left     *string         `json:"left"`
		Right    *string         `json:"right"`
		Fields   []conflictField `json:"fields"`
	}
	type composeResult struct {
		Commit    string           `json:"commit"`
		Selection []string         `json:"selection"`
		ID        string           `json:"id"`
		Name      string           `json:"name"`
		Conflict  *composeConflict `json:"conflict"`
	}

	if len(ids) == 0 {
		fmt.Println("未选择玩法：空组合（官方底版）也可行，将按此继续。")
	}
	requestBytes := make([]byte, 16)
	if _, err := rand.Read(requestBytes); err != nil {
		return fmt.Errorf("生成请求编号失败：%w", err)
	}

	answers := map[string]any{}
	req := map[string]any{
		"selection": ids,
		"answers":   answers,
		"author":    author,
		"name":      tagName,
		"request":   hex.EncodeToString(requestBytes),
	}
	endpoint := "/compose"
	if tagName != "" {
		endpoint = "/tag"
	}

	in := bufio.NewReader(os.Stdin)
	// Blank answers are re-prompted; EOF with no answer cancels to avoid looping.
	ask := func(prompt string) (string, error) {
		for {
			fmt.Print(prompt)
			line, err := in.ReadString('\n')
			if err != nil && err != io.EOF {
				return "", err
			}
			line = strings.TrimSpace(line)
			if err == io.EOF {
				if line == "" {
					return "", io.EOF
				}
				return line, nil
			}
			if line != "" {
				return line, nil
			}
		}
	}
	quit := func(s string) bool {
		switch strings.ToLower(s) {
		case "q", "quit", "exit":
			return true
		}
		return false
	}
	blob := func(p *string) string {
		if p == nil || *p == "" {
			return "（无）"
		}
		return *p
	}

	for {
		var res composeResult
		if err := api.postJSON(endpoint, req, &res); err != nil {
			return err
		}
		if res.Conflict == nil {
			if tagName != "" {
				fmt.Printf("tag 发布成功：id=%s name=%s commit=%s\n", res.ID, res.Name, res.Commit)
			} else {
				fmt.Printf("组合完成：commit=%s\n", res.Commit)
				fmt.Printf("selection：%s\n", strings.Join(res.Selection, " "))
				fmt.Println("可用 sync <commit> 预览安装。")
			}
			return nil
		}

		c := res.Conflict
		fmt.Printf("冲突文件：%s（来源玩法：%s）\n", c.Path, c.Incoming)
		fmt.Printf("blob 编号：base=%s left=%s right=%s\n", blob(c.Base), blob(c.Left), blob(c.Right))

		if len(c.Fields) > 0 {
			fields := map[string]string{}
			for _, f := range c.Fields {
				fmt.Printf("  field=%s base=%s left=%s right=%s\n", f.Field, f.Base, f.Left, f.Right)
				for {
					s, err := ask(fmt.Sprintf("  为「%s」选择 left 或 right（q 退出）：", f.Field))
					if err == io.EOF {
						fmt.Println("输入结束，已取消组合。")
						return nil
					}
					if err != nil {
						return err
					}
					if quit(s) {
						fmt.Println("已取消组合。")
						return nil
					}
					s = strings.ToLower(s)
					if s == "left" || s == "right" {
						fields[f.Key] = s
						break
					}
					fmt.Println("请输入 left 或 right。")
				}
			}
			answers[c.Token] = map[string]any{"fields": fields}
		} else {
			var choice string
			for {
				s, err := ask("文件级冲突，请选择 left / right / delete / file（q 退出）：")
				if err == io.EOF {
					fmt.Println("输入结束，已取消组合。")
					return nil
				}
				if err != nil {
					return err
				}
				if quit(s) {
					fmt.Println("已取消组合。")
					return nil
				}
				s = strings.ToLower(s)
				if s == "left" || s == "right" || s == "delete" || s == "file" {
					choice = s
					break
				}
				fmt.Println("请输入 left、right、delete 或 file。")
			}
			if choice == "file" {
				for {
					p, err := ask("输入本地合并后的文件路径（q 退出）：")
					if err == io.EOF {
						fmt.Println("输入结束，已取消组合。")
						return nil
					}
					if err != nil {
						return err
					}
					if quit(p) {
						fmt.Println("已取消组合。")
						return nil
					}
					data, err := os.ReadFile(p)
					if err != nil {
						fmt.Printf("读取文件失败：%v\n", err)
						continue
					}
					answers[c.Token] = map[string]any{
						"choice": "file",
						"data":   base64.StdEncoding.EncodeToString(data),
					}
					break
				}
			} else {
				answers[c.Token] = map[string]any{"choice": choice}
			}
		}
		req["answers"] = answers
	}
}
