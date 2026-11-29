package main

// 本地保存、发布与采纳请求。所有游戏文件均在本机直接读写，不经过浏览器。

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

// moSaveInfo 是 info.json 的摘要，moSaveRecord 是 save.json 的完整记录。
type moSaveInfo struct {
	ID      string `json:"id"`
	Author  string `json:"author"`
	Title   string `json:"title"`
	Created string `json:"created"`
}

type moSaveRecord struct {
	ID      string        `json:"id"`
	Author  string        `json:"author"`
	Title   string        `json:"title"`
	Created string        `json:"created"`
	Base    string        `json:"base"`
	Parent  *string       `json:"parent"`
	Delta   []deltaRecord `json:"delta"`
	Files   []fileRecord  `json:"files"`
}

// 状态里的 offer 还带有改动摘要；cli_types.go 的 offerInfo 没有这个字段。
type moOfferSummary struct {
	Incoming []string `json:"incoming"`
	Replaced []string `json:"replaced"`
}

type moOfferWithSummary struct {
	offerInfo
	Summary moOfferSummary `json:"summary"`
}

type moPublishStatus struct {
	Mods      []modInfo            `json:"mods"`
	Revisions []revisionInfo       `json:"revisions"`
	Offers    []moOfferWithSummary `json:"offers"`
}

// 本地辅助函数 --------------------------------------------------------------

func moSaveID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func moSaveHex32(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func moSaveHashSafe(h string) bool {
	return h != "" && h != "." && h != ".." && !strings.ContainsAny(h, `/\\`) && !filepath.IsAbs(h)
}

func moSaveDir(game string, parts ...string) string {
	return filepath.Join(append([]string{game, metaDir}, parts...)...)
}

// 把记录里的相对路径安全地映射到游戏目录。
func moSaveGameFile(game, p string) (string, error) {
	if p == "" || filepath.IsAbs(p) || filepath.VolumeName(p) != "" ||
		strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) {
		return "", fmt.Errorf("非法文件路径：%s", p)
	}
	for _, part := range strings.Split(filepath.ToSlash(p), "/") {
		if part == ".." {
			return "", fmt.Errorf("非法文件路径：%s", p)
		}
	}
	return filepath.Join(game, filepath.FromSlash(p)), nil
}

func moSaveReadJSON(path string, out any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	return json.Unmarshal(data, out)
}

func moSaveWriteJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, compact(v), 0o644)
}

func moSaveGet(game, id string) (*moSaveRecord, error) {
	if !moSaveHex32(id) {
		return nil, fmt.Errorf("保存编号无效。")
	}
	var rec moSaveRecord
	path := moSaveDir(game, "saves", id, "save.json")
	if err := moSaveReadJSON(path, &rec); err != nil {
		return nil, fmt.Errorf("读取本地保存失败：%w", err)
	}
	if rec.ID != "" && rec.ID != id {
		return nil, fmt.Errorf("本地保存记录与编号不符。")
	}
	return &rec, nil
}

// 命令 ----------------------------------------------------------------------

func cmdSave(game, title, author string) error {
	if strings.TrimSpace(game) == "" {
		return fmt.Errorf("请用 --game 指定游戏目录。")
	}
	st, err := readState(game)
	if err != nil {
		return err
	}
	if st.Baseline == nil || st.Baseline.Commit == "" {
		return fmt.Errorf("先同步一个 tag，或登记已知的开发起点。")
	}
	var before []fileRecord
	if st.Tip != nil {
		prev, err := moSaveGet(game, *st.Tip)
		if err != nil {
			return err
		}
		before = prev.Files
	} else {
		before = st.Baseline.Files
	}

	scan, err := scanGame(game, false)
	if err != nil {
		return err
	}
	delta := changes(before, scan.Files)
	if len(delta) == 0 {
		return fmt.Errorf("从上次保存或同步起，共享文件没有变化。")
	}

	// 记录当前扫描结果，供下面按路径取回新文件。
	current := make(map[string]string, len(scan.Files))
	for _, f := range scan.Files {
		current[keyPath(f.P)] = f.P
	}

	id, err := moSaveID()
	if err != nil {
		return err
	}
	created := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	info := moSaveInfo{ID: id, Author: author, Title: title, Created: created}

	for _, d := range delta {
		if d.H == nil {
			continue // 删除的文件不需要对象
		}
		h := *d.H
		if !moSaveHashSafe(h) {
			return fmt.Errorf("保存记录含非法哈希：%s", h)
		}
		obj := moSaveDir(game, "objects", h)
		data, err := os.ReadFile(obj)
		if err != nil || sha256Hex(data) != h {
			src, ok := current[keyPath(d.P)]
			if !ok {
				return fmt.Errorf("找不到改动文件：%s", d.P)
			}
			path, err := moSaveGameFile(game, src)
			if err != nil {
				return err
			}
			data, err = os.ReadFile(path)
			if err != nil {
				return fmt.Errorf("读取文件 %s 失败：%w", d.P, err)
			}
			if sha256Hex(data) != h {
				return fmt.Errorf("保存期间文件变化，请重试：%s", d.P)
			}
			if err := os.MkdirAll(filepath.Dir(obj), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(obj, data, 0o644); err != nil {
				return err
			}
		}
		if sha256Hex(data) != h {
			return fmt.Errorf("对象文件校验失败：%s", h)
		}
	}

	rec := moSaveRecord{
		ID: id, Author: author, Title: title, Created: created,
		Base: st.Baseline.Commit, Delta: delta, Files: scan.Files,
	}
	if st.Tip != nil {
		parent := *st.Tip
		rec.Parent = &parent
	}
	if err := moSaveWriteJSON(moSaveDir(game, "saves", id, "save.json"), &rec); err != nil {
		return err
	}
	if err := moSaveWriteJSON(moSaveDir(game, "saves", id, "info.json"), &info); err != nil {
		return err
	}
	st.Tip = &id
	if err := writeState(game, st); err != nil {
		return err
	}
	fmt.Printf("已保存 #%s「%s」（%d 项改动）\n", id, title, len(delta))
	return nil
}

func cmdSaves(game string) error {
	if strings.TrimSpace(game) == "" {
		return fmt.Errorf("请用 --game 指定游戏目录。")
	}
	root := moSaveDir(game, "saves")
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		fmt.Println("暂无本地保存。")
		return nil
	}
	if err != nil {
		return err
	}
	type row struct {
		info  moSaveInfo
		count int
	}
	rows := make([]row, 0, len(entries))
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
		rows = append(rows, row{info: info, count: len(rec.Delta)})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].info.Created > rows[j].info.Created })
	if len(rows) == 0 {
		fmt.Println("暂无本地保存。")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "编号\t标题\t作者\t时间\t改动")
	for _, r := range rows {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\n", r.info.ID, r.info.Title, r.info.Author, r.info.Created, r.count)
	}
	return w.Flush()
}

func cmdPublish(api *apiClient, game, saveID, name, author, mode string) error {
	if api == nil {
		return fmt.Errorf("服务器连接无效。")
	}
	if strings.TrimSpace(game) == "" {
		return fmt.Errorf("请用 --game 指定游戏目录。")
	}
	if !moSaveHex32(saveID) {
		return fmt.Errorf("保存编号无效。")
	}
	if mode == "" {
		mode = "new"
	}
	switch mode {
	case "new", "update", "fork":
	default:
		return fmt.Errorf("发布方式无效。")
	}
	rec, err := moSaveGet(game, saveID)
	if err != nil {
		return err
	}
	if rec.Base == "" {
		return fmt.Errorf("保存记录缺少基线编号。")
	}
	if len(rec.Delta) == 0 {
		return fmt.Errorf("该保存没有文件改动。")
	}
	if strings.TrimSpace(name) == "" || strings.TrimSpace(author) == "" {
		return fmt.Errorf("请填写玩法名称和昵称。")
	}
	changeAuthor, changeTitle := rec.Author, rec.Title
	if changeAuthor == "" {
		changeAuthor = author
	}
	if changeTitle == "" {
		changeTitle = name
	}
	changeRequest := rec.ID
	if !moSaveHex32(changeRequest) {
		changeRequest = saveID
	}

	buf := new(bytes.Buffer)
	zw := zip.NewWriter(buf)
	change := struct {
		Base    string        `json:"base"`
		Request string        `json:"request"`
		Author  string        `json:"author"`
		Title   string        `json:"title"`
		Files   []deltaRecord `json:"files"`
	}{Base: rec.Base, Request: changeRequest, Author: changeAuthor, Title: changeTitle, Files: rec.Delta}
	entry, err := zw.Create("change.json")
	if err != nil {
		return err
	}
	if _, err := entry.Write(compact(&change)); err != nil {
		return err
	}
	for _, d := range rec.Delta {
		if d.H == nil {
			continue
		}
		if !moSaveHashSafe(*d.H) {
			return fmt.Errorf("保存记录含非法哈希：%s", *d.H)
		}
		data, err := os.ReadFile(moSaveDir(game, "objects", *d.H))
		if err != nil {
			return fmt.Errorf("本地保存的文件缺失：%s", d.P)
		}
		if sha256Hex(data) != *d.H {
			return fmt.Errorf("本地保存的文件损坏：%s", d.P)
		}
		entry, err := zw.Create("files/" + strings.ReplaceAll(d.P, `\`, "/"))
		if err != nil {
			return err
		}
		if _, err := entry.Write(data); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}

	var snapshot struct {
		Branch string `json:"branch"`
		Commit string `json:"commit"`
	}
	if err := api.postZip("/snapshot", buf.Bytes(), &snapshot); err != nil {
		return err
	}
	if snapshot.Commit == "" {
		return fmt.Errorf("服务器未返回快照编号。")
	}

	var source *string // new 传 null
	if mode != "new" {
		var st moPublishStatus
		if err := api.getJSON("/status", &st); err != nil {
			return err
		}
		choices := make([]revisionInfo, 0, len(st.Revisions))
		for _, rev := range st.Revisions {
			if rev.Author == author {
				choices = append(choices, rev)
			}
		}
		if len(choices) == 0 {
			return fmt.Errorf("没有找到「%s」发布的玩法版本。", author)
		}
		fmt.Println("请选择要更新或复制的版本：")
		for i, rev := range choices {
			fmt.Printf("  %d) %s  %s  %s\n", i+1, rev.ID, rev.Name, rev.Created)
		}
		fmt.Print("请输入版本编号或序号：")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		line = strings.TrimSpace(line)
		picked := ""
		if n, e := strconv.Atoi(line); e == nil && n >= 1 && n <= len(choices) {
			picked = choices[n-1].ID
		} else {
			for _, rev := range choices {
				if rev.ID == line {
					picked = rev.ID
					break
				}
			}
		}
		if picked == "" {
			return fmt.Errorf("选择的版本无效。")
		}
		source = &picked
	}

	request, err := moSaveID()
	if err != nil {
		return err
	}
	payload := struct {
		Author       string   `json:"author"`
		Mode         string   `json:"mode"`
		Source       *string  `json:"source"`
		Save         string   `json:"save"`
		Name         string   `json:"name"`
		Dependencies []string `json:"dependencies"`
		Request      string   `json:"request"`
	}{Author: author, Mode: mode, Source: source, Save: snapshot.Commit,
		Name: name, Dependencies: []string{}, Request: request}
	var result struct {
		Mod      string `json:"mod"`
		Revision string `json:"revision"`
	}
	if err := api.postJSON("/publish", &payload, &result); err != nil {
		return err
	}
	fmt.Printf("已发布「%s」，玩法 %s，版本 %s\n", name, result.Mod, result.Revision)
	return nil
}

func cmdOffers(api *apiClient) error {
	if api == nil {
		return fmt.Errorf("服务器连接无效。")
	}
	var st moPublishStatus
	if err := api.getJSON("/status", &st); err != nil {
		return err
	}
	modNames := make(map[string]string, len(st.Mods))
	for _, m := range st.Mods {
		modNames[m.ID] = m.Name
	}
	found := false
	for _, o := range st.Offers {
		if o.Status != "待采纳" {
			continue
		}
		found = true
		target := o.Target
		if n := modNames[o.Target]; n != "" {
			target = n
		}
		fmt.Printf("%s  作者 %s  目标玩法 %s\n", o.ID, o.Author, target)
		files := append(append([]string{}, o.Summary.Incoming...), o.Summary.Replaced...)
		if len(files) == 0 {
			fmt.Println("  涉及文件：无")
		} else {
			fmt.Printf("  涉及文件：%s\n", strings.Join(files, "、"))
		}
	}
	if !found {
		fmt.Println("暂无待采纳的请求。")
	}
	return nil
}

func cmdReview(api *apiClient, offerID string, accept bool, author string) error {
	if api == nil {
		return fmt.Errorf("服务器连接无效。")
	}
	var st moPublishStatus
	if err := api.getJSON("/status", &st); err != nil {
		return err
	}
	var offer *moOfferWithSummary
	for i := range st.Offers {
		if st.Offers[i].ID == offerID {
			offer = &st.Offers[i]
			break
		}
	}
	if offer == nil {
		return fmt.Errorf("找不到该采纳请求。")
	}
	head := ""
	for _, m := range st.Mods {
		if m.ID == offer.Target {
			head = m.Head
			break
		}
	}
	if head == "" {
		return fmt.Errorf("找不到目标玩法的当前版本。")
	}
	request, err := moSaveID()
	if err != nil {
		return err
	}
	payload := struct {
		Request string `json:"request"`
		Author  string `json:"author"`
		Offer   string `json:"offer"`
		Accept  bool   `json:"accept"`
		Head    string `json:"head"`
	}{Request: request, Author: author, Offer: offerID, Accept: accept, Head: head}
	var result struct {
		Status string `json:"status"`
	}
	if err := api.postJSON("/review", &payload, &result); err != nil {
		return err
	}
	fmt.Printf("已处理请求 %s：%s\n", offerID, result.Status)
	return nil
}
