package main

// Command-line client: status / tags / sync / verify / detect / adopt / undo.
// Game files are handled natively; no browser API is involved.

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// cmdStatus prints the server status, including all game-night tags.
func cmdStatus(api *apiClient) error {
	var s statusData
	if err := api.getJSON("/status", &s); err != nil {
		return err
	}
	waiting := 0
	for _, o := range s.Offers {
		if o.Status == "待采纳" {
			waiting++
		}
	}
	fmt.Printf("格式版本：%d\n", s.Format)
	fmt.Printf("官方底版：%s\n", s.Base)
	fmt.Printf("玩法数：%d\n", len(s.Mods))
	fmt.Printf("tag 数：%d\n", len(s.Tags))
	fmt.Printf("待采纳数：%d\n", waiting)
	if len(s.Tags) == 0 {
		fmt.Println("tags： （无）")
		return nil
	}
	fmt.Println("tags：")
	for _, t := range s.Tags {
		commit := t.Commit
		if len(commit) > 10 {
			commit = commit[:10]
		}
		fmt.Printf("  %s  %s  %s  %s\n", t.Created, t.Name, commit, t.Author)
	}
	return nil
}

// cmdTags lists tag IDs and names.
func cmdTags(api *apiClient) error {
	var s statusData
	if err := api.getJSON("/status", &s); err != nil {
		return err
	}
	if len(s.Tags) == 0 {
		fmt.Println("tags： （无）")
		return nil
	}
	fmt.Println("tags：")
	for _, t := range s.Tags {
		fmt.Printf("  %s  %s\n", t.ID, t.Name)
	}
	return nil
}

// cmdSync previews and installs a tag into the game directory.
func cmdSync(api *apiClient, game, tagArg string, yes bool) error {
	if game == "" {
		return fmt.Errorf("请通过 --game 指定游戏目录")
	}
	root, err := csSetRoot(game)
	if err != nil {
		return err
	}

	var st statusData
	if err := api.getJSON("/status", &st); err != nil {
		return fmt.Errorf("获取服务器状态失败：%w", err)
	}
	tag, err := findTag(&st, tagArg)
	if err != nil {
		return err
	}
	m, err := fetchManifest(api, tag.Commit)
	if err != nil {
		return err
	}
	if err := validateManifest(m); err != nil {
		return err
	}
	local, err := scanGame(root, true)
	if err != nil {
		return err
	}

	steps := changes(local.Files, m.Files)
	baseDiff := changes(local.Base, m.Base)
	added, updated, removed := 0, 0, 0
	for _, r := range steps {
		switch {
		case r.Old == nil && r.H != nil:
			added++
		case r.H == nil:
			removed++
		default:
			updated++
		}
	}
	fmt.Printf("tag：%s（%s）\n", tag.Name, tag.ID)
	fmt.Printf("预览：新增 %d，更新 %d，移除 %d，共 %d 步。\n", added, updated, removed, len(steps))
	for _, r := range steps {
		mark := "*"
		if r.Old == nil {
			mark = "+"
		} else if r.H == nil {
			mark = "-"
		}
		fmt.Printf("  %s %s  旧:%s  新:%s\n", mark, r.P, csShort(r.Old), csShort(r.H))
	}
	if len(baseDiff) > 0 {
		fmt.Printf("本体差异（%d 处，安装不会改动这些文件，将保留原件）：\n", len(baseDiff))
		for _, r := range baseDiff {
			fmt.Printf("  %s  旧:%s  新:%s\n", r.P, csShort(r.Old), csShort(r.H))
		}
	}
	if !yes {
		if err := csConfirm("确认按以上预览安装？输入 y 继续："); err != nil {
			return err
		}
	}

	blobs, err := csDownload(api, m.Commit, steps)
	if err != nil {
		return err
	}

	id, err := csUUID()
	if err != nil {
		return fmt.Errorf("生成备份编号失败：%w", err)
	}

	// Refresh Old immediately before backing up: the game client may have
	// touched a file after the preview was made.
	for i := range steps {
		path, err := csLocal(steps[i].P)
		if err != nil {
			return err
		}
		cur, err := csHashFile(path)
		if err != nil {
			return fmt.Errorf("读取本地文件失败：%s：%w", steps[i].P, err)
		}
		if !same(cur, steps[i].Old) {
			steps[i].Old = cur
		}
	}

	state, err := readState(root)
	if err != nil {
		return err
	}
	if state.Pending != nil {
		return fmt.Errorf("上次安装中断，请先运行 recover 恢复后再安装。")
	}
	backupDir := csMeta(root, "backups", id)
	if err := os.MkdirAll(backupDir, 0755); err != nil {
		return fmt.Errorf("创建备份目录失败：%w", err)
	}
	for i, r := range steps {
		if r.Old == nil {
			continue
		}
		path, err := csLocal(r.P)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("读取备份源文件失败：%s：%w", r.P, err)
		}
		if sha256Hex(data) != *r.Old {
			return fmt.Errorf("预览后文件有变化，请重新核对：%s", r.P)
		}
		backup := filepath.Join(backupDir, fmt.Sprintf("%d.bin", i))
		if err := os.WriteFile(backup, data, 0644); err != nil {
			return fmt.Errorf("备份文件失败：%s：%w", r.P, err)
		}
		got, err := csHashFile(backup)
		if err != nil || !same(got, r.Old) {
			return fmt.Errorf("备份校验失败：%s", r.P)
		}
	}
	journal := journalEntry{Previous: *state, Steps: steps, ID: id}
	if err := csWriteJSON(filepath.Join(backupDir, "journal.json"), &journal); err != nil {
		return err
	}
	state.Pending = &id
	if err := writeState(root, state); err != nil {
		return err
	}

	applyErr := func() error {
		for _, r := range steps {
			path, err := csLocal(r.P)
			if err != nil {
				return err
			}
			cur, err := csHashFile(path)
			if err != nil {
				return fmt.Errorf("写入前读取失败：%s：%w", r.P, err)
			}
			if !same(cur, r.Old) {
				return fmt.Errorf("文件已被其他程序修改：%s", r.P)
			}
			if r.H == nil {
				if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
					return fmt.Errorf("删除文件失败：%s：%w", r.P, err)
				}
			} else {
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					return fmt.Errorf("创建目录失败：%s：%w", r.P, err)
				}
				if err := os.WriteFile(path, blobs[keyPath(r.P)], 0644); err != nil {
					return fmt.Errorf("写入文件失败：%s：%w", r.P, err)
				}
			}
			got, err := csHashFile(path)
			if err != nil || !same(got, r.H) {
				return fmt.Errorf("写入后校验失败：%s", r.P)
			}
		}
		state.Baseline = m
		state.Undo = &id
		state.Pending = nil
		state.Tip = nil
		return writeState(root, state)
	}()
	if applyErr != nil {
		if rbErr := csRestore(root, id, true); rbErr != nil {
			return fmt.Errorf("%v\n未能自动撤回，备份已保留（%s），请运行 recover 恢复：%w", applyErr, id, rbErr)
		}
		return fmt.Errorf("%v\n本次操作已撤回。", applyErr)
	}

	fmt.Printf("已安装 tag「%s」，处理 %d 个文件（新增 %d，更新 %d，移除 %d）。\n", tag.Name, len(steps), added, updated, removed)
	fmt.Printf("备份编号：%s；如需撤销请运行 undo。\n", id)
	return nil
}

// csDownload fetches the blobs for all non-deletion steps from /files. The
// endpoint returns a binary ZIP, so the JSON helpers cannot be used here.
func csDownload(api *apiClient, commit string, steps []deltaRecord) (map[string][]byte, error) {
	expected := map[string]string{}
	for _, r := range steps {
		if r.H != nil {
			expected[keyPath(r.P)] = *r.H
		}
	}
	blobs := map[string][]byte{}
	total := 0
	for start := 0; start < len(steps); start += 32 {
		end := start + 32
		if end > len(steps) {
			end = len(steps)
		}
		seen := map[string]bool{}
		paths := []string{}
		for _, r := range steps[start:end] {
			if r.H == nil {
				continue
			}
			k := keyPath(r.P)
			if !seen[k] {
				seen[k] = true
				paths = append(paths, r.P)
			}
		}
		if len(paths) == 0 {
			continue
		}
		capBytes := maxTotal + (16 << 20)
		resp, err := api.do("POST", "/files", "application/json",
			bytes.NewReader(compact(map[string]any{"commit": commit, "paths": paths})))
		if err != nil {
			return nil, fmt.Errorf("下载文件失败：%w", err)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, int64(capBytes)+1))
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("读取下载数据失败：%w", err)
		}
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("下载文件失败：服务器响应 %d：%s", resp.StatusCode, serverError(body))
		}
		if len(body) > capBytes {
			return nil, fmt.Errorf("下载数据超出容量限制")
		}
		zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
		if err != nil {
			return nil, fmt.Errorf("下载数据不是有效的压缩包：%w", err)
		}
		for _, f := range zr.File {
			if !strings.HasPrefix(f.Name, "files/") {
				return nil, fmt.Errorf("压缩包含意外条目：%s", f.Name)
			}
			if f.UncompressedSize64 > uint64(maxFile) {
				return nil, fmt.Errorf("压缩包内文件超出容量限制：%s", f.Name)
			}
			k := keyPath(strings.TrimPrefix(f.Name, "files/"))
			want, ok := expected[k]
			if !ok {
				return nil, fmt.Errorf("压缩包含意外文件：%s", f.Name)
			}
			if _, exists := blobs[k]; exists {
				return nil, fmt.Errorf("压缩包含重复文件：%s", f.Name)
			}
			r, err := f.Open()
			if err != nil {
				return nil, fmt.Errorf("读取压缩包失败：%w", err)
			}
			data, readErr := io.ReadAll(io.LimitReader(r, maxFile+1))
			r.Close()
			if readErr != nil {
				return nil, fmt.Errorf("读取压缩包失败：%w", readErr)
			}
			if len(data) > maxFile {
				return nil, fmt.Errorf("文件超出容量限制：%s", f.Name)
			}
			total += len(data)
			if total > maxTotal {
				return nil, fmt.Errorf("下载文件总大小超出容量限制")
			}
			if sha256Hex(data) != want {
				return nil, fmt.Errorf("内容校验失败：%s", f.Name)
			}
			blobs[k] = data
		}
	}
	for k := range expected {
		if _, ok := blobs[k]; !ok {
			return nil, fmt.Errorf("下载缺少文件：%s", k)
		}
	}
	return blobs, nil
}

// cmdVerify compares the installed files with the recorded baseline.
func cmdVerify(api *apiClient, game string) error {
	if game == "" {
		return fmt.Errorf("请通过 --game 指定游戏目录")
	}
	root, err := csSetRoot(game)
	if err != nil {
		return err
	}
	state, err := readState(root)
	if err != nil {
		return err
	}
	if state.Baseline == nil {
		return fmt.Errorf("本机尚未登记版本，请先运行 sync 或 adopt")
	}
	if err := validateManifest(state.Baseline); err != nil {
		return err
	}
	local, err := scanGame(root, true)
	if err != nil {
		return err
	}
	files := changes(local.Files, state.Baseline.Files)
	base := changes(local.Base, state.Baseline.Base)
	if len(files) == 0 && len(base) == 0 {
		fmt.Println("本机文件与已登记版本一致。")
		return nil
	}
	csPrintDiff("共享文件差异", files)
	csPrintDiff("本体文件差异（备份与撤销不会改动本体）", base)
	return nil
}

// cmdDetect finds the tag closest to the local installation.
func cmdDetect(api *apiClient, game string) error {
	if game == "" {
		return fmt.Errorf("请通过 --game 指定游戏目录")
	}
	root, err := csSetRoot(game)
	if err != nil {
		return err
	}
	var st statusData
	if err := api.getJSON("/status", &st); err != nil {
		return err
	}
	local, err := scanGame(root, true)
	if err != nil {
		return err
	}
	type candidate struct {
		name, id string
		diff     int
	}
	rows := make([]candidate, 0, len(st.Tags))
	for _, t := range st.Tags {
		m, err := fetchManifest(api, t.Commit)
		if err != nil {
			fmt.Fprintf(os.Stderr, "跳过 tag「%s」：%v\n", t.Name, err)
			continue
		}
		if err := validateManifest(m); err != nil {
			fmt.Fprintf(os.Stderr, "跳过 tag「%s」：%v\n", t.Name, err)
			continue
		}
		n := len(changes(local.Files, m.Files)) + len(changes(local.Base, m.Base))
		rows = append(rows, candidate{name: t.Name, id: t.ID, diff: n})
	}
	if len(rows) == 0 {
		fmt.Println("没有可比较的 tag。")
		return nil
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].diff != rows[j].diff {
			return rows[i].diff < rows[j].diff
		}
		return rows[i].name < rows[j].name
	})
	fmt.Println("按差异数排序的 tags：")
	for _, r := range rows {
		fmt.Printf("  %d 处差异  %s（%s）\n", r.diff, r.name, r.id)
	}
	fmt.Printf("最接近的 tag：%s（%s），差异 %d 处。\n", rows[0].name, rows[0].id, rows[0].diff)
	return nil
}

// cmdAdopt records a tag as the local baseline without touching game files.
func cmdAdopt(api *apiClient, game, tagArg string) error {
	if game == "" {
		return fmt.Errorf("请通过 --game 指定游戏目录")
	}
	root, err := csSetRoot(game)
	if err != nil {
		return err
	}
	var st statusData
	if err := api.getJSON("/status", &st); err != nil {
		return err
	}
	tag, err := findTag(&st, tagArg)
	if err != nil {
		return err
	}
	m, err := fetchManifest(api, tag.Commit)
	if err != nil {
		return err
	}
	if err := validateManifest(m); err != nil {
		return err
	}
	state, err := readState(root)
	if err != nil {
		return err
	}
	state.Baseline = m
	state.Undo = nil
	state.Pending = nil
	if err := writeState(root, state); err != nil {
		return err
	}
	fmt.Printf("已登记 tag「%s」为当前基准，未改动游戏文件。\n", tag.Name)
	return nil
}

// cmdUndo restores the backed-up files, either from the last install or from
// an interrupted one (recover).
func cmdUndo(game string, recover bool) error {
	if game == "" {
		return fmt.Errorf("请通过 --game 指定游戏目录")
	}
	root, err := csSetRoot(game)
	if err != nil {
		return err
	}
	state, err := readState(root)
	if err != nil {
		return err
	}
	var id *string
	if recover {
		id = state.Pending
	} else {
		id = state.Undo
	}
	if id == nil {
		if recover {
			return fmt.Errorf("没有需要恢复的中断操作")
		}
		return fmt.Errorf("没有可撤销的安装")
	}
	if err := csRestore(root, *id, recover); err != nil {
		return err
	}
	if recover {
		fmt.Printf("已恢复中断的操作（备份 %s）。\n", *id)
	} else {
		fmt.Printf("已撤销上次安装（备份 %s）。\n", *id)
	}
	return nil
}

// csRestore applies a journal in reverse. All checks are done before any file
// is changed, so a modified game file is preserved rather than overwritten.
func csRestore(game, id string, recover bool) error {
	if !csValidUUID(id) {
		return fmt.Errorf("备份编号错误。")
	}
	root, err := csSetRoot(game)
	if err != nil {
		return err
	}
	dir := csMeta(root, "backups", id)
	data, err := os.ReadFile(filepath.Join(dir, "journal.json"))
	if err != nil {
		return fmt.Errorf("读取备份清单失败：%w", err)
	}
	var entry journalEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return fmt.Errorf("本地备份清单解析失败：%w", err)
	}
	if entry.Previous.Pending != nil || entry.Previous.Undo != nil && !csValidUUID(*entry.Previous.Undo) {
		return fmt.Errorf("本地备份清单损坏。")
	}
	if entry.Previous.Baseline != nil {
		if err := validateManifest(entry.Previous.Baseline); err != nil {
			return fmt.Errorf("备份中的基准无效：%w", err)
		}
	}

	emptyHash := sha256Hex(nil)
	type restorePlan struct {
		path, backup string
		old          *string
	}
	plans := make([]restorePlan, 0, len(entry.Steps))
	for i, r := range entry.Steps {
		path, err := csLocal(r.P)
		if err != nil {
			return err
		}
		cur, err := csHashFile(path)
		if err != nil {
			return fmt.Errorf("读取本地文件失败：%s：%w", r.P, err)
		}
		ok := same(cur, r.H) || recover && same(cur, r.Old)
		// An interrupted creation can leave an empty file behind.
		if recover && cur != nil && *cur == emptyHash && (r.Old == nil || r.H == nil) {
			ok = true
		}
		if !ok {
			return fmt.Errorf("此文件另有修改，已保留。请先复制并处理后再恢复：%s", r.P)
		}
		backup := filepath.Join(dir, fmt.Sprintf("%d.bin", i))
		if r.Old != nil {
			got, err := csHashFile(backup)
			if err != nil {
				return fmt.Errorf("读取备份失败：%s：%w", r.P, err)
			}
			if !same(got, r.Old) {
				return fmt.Errorf("备份校验失败：%s", r.P)
			}
		}
		plans = append(plans, restorePlan{path: path, backup: backup, old: r.Old})
	}

	state, err := readState(root)
	if err != nil {
		return err
	}
	state.Pending = &id
	if err := writeState(root, state); err != nil {
		return err
	}
	for _, p := range plans {
		cur, err := csHashFile(p.path)
		if err != nil {
			return err
		}
		if same(cur, p.old) {
			continue
		}
		if p.old == nil {
			if err := os.Remove(p.path); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("移除文件失败：%s：%w", p.path, err)
			}
		} else {
			original, err := os.ReadFile(p.backup)
			if err != nil {
				return fmt.Errorf("读取备份失败：%s：%w", p.path, err)
			}
			if sha256Hex(original) != *p.old {
				return fmt.Errorf("备份校验失败：%s", p.path)
			}
			if err := os.MkdirAll(filepath.Dir(p.path), 0755); err != nil {
				return err
			}
			if err := os.WriteFile(p.path, original, 0644); err != nil {
				return fmt.Errorf("写回备份失败：%s：%w", p.path, err)
			}
		}
		got, err := csHashFile(p.path)
		if err != nil || !same(got, p.old) {
			return fmt.Errorf("写回备份失败：%s", p.path)
		}
	}
	if err := writeState(root, &entry.Previous); err != nil {
		return err
	}
	return nil
}

// ---- small helpers -------------------------------------------------------

var csRoot string

func csSetRoot(game string) (string, error) {
	root, err := filepath.Abs(game)
	if err != nil {
		return "", fmt.Errorf("游戏目录无效：%w", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		return "", fmt.Errorf("无法访问游戏目录：%w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("游戏路径不是文件夹：%s", root)
	}
	csRoot = root
	return root, nil
}

func csLocal(rel string) (string, error) {
	if csRoot == "" {
		return "", fmt.Errorf("未设置游戏目录")
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	if filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") || rel == "" {
		return "", fmt.Errorf("非法的文件路径：%s", rel)
	}
	return filepath.Join(csRoot, clean), nil
}

func csMeta(root string, parts ...string) string {
	return filepath.Join(root, metaPath(parts...))
}

func csHashFile(path string) (*string, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	s := hex.EncodeToString(h.Sum(nil))
	return &s, nil
}

func csShort(p *string) string {
	if p == nil {
		return "-"
	}
	if len(*p) > 12 {
		return (*p)[:12]
	}
	return *p
}

func csPrintDiff(title string, rows []deltaRecord) {
	if len(rows) == 0 {
		return
	}
	fmt.Printf("%s（%d）：\n", title, len(rows))
	for _, r := range rows {
		fmt.Printf("  %s  旧:%s  新:%s\n", r.P, csShort(r.Old), csShort(r.H))
	}
}

func csConfirm(prompt string) error {
	fmt.Print(prompt)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && err != io.EOF {
		return fmt.Errorf("读取确认失败：%w", err)
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	if answer != "y" && answer != "yes" {
		return fmt.Errorf("已取消。")
	}
	return nil
}

func csWriteJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	if err := os.WriteFile(path, compact(v), 0644); err != nil {
		return fmt.Errorf("写入 %s 失败：%w", filepath.Base(path), err)
	}
	return nil
}

func csUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func csValidUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if s[i] != '-' {
				return false
			}
			continue
		}
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
