package main

// Native game-directory scanning, manifest validation, state persistence and
// a few small helpers used by the command-line client. No external packages.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

const baseHashBlock = 8 << 20 // seed.py / manager.js hash body files in 8 MiB blocks

// 只遍历这些相对目录（大小写不敏感），其余目录一概跳过。
var scanDirs = map[string]bool{
	"ini":              true,
	"ini/game options": true,
	"ini/map code":     true,
	"resources":        true,
	"mapsmo":           true,
	"mapsmo/standard":  true,
}

// scanGame 遍历游戏根目录，收集共享文件与本体指纹文件。
// 返回的 manifestData 只有 Files / Base 有意义，Commit / Name 由调用方填写。
func scanGame(root string, withBase bool) (*manifestData, error) {
	root = filepath.Clean(root)
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved // 允许游戏目录本身是链接；内部链接仍不跟随
	}
	files := []fileRecord{}
	base := []fileRecord{}
	seen := map[string]bool{}
	var total int64

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "." { // 根目录本身
				return nil
			}
			if !scanDirs[keyPath(rel)] {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 { // 与 seed.py 一致，不跟随符号链接
			return nil
		}
		managed := scanShared(rel)
		fingerprint := withBase && !managed && scanBase(rel)
		if !managed && !fingerprint {
			return nil
		}
		k := keyPath(rel)
		if seen[k] {
			return fmt.Errorf("文件名冲突：%s", rel)
		}
		seen[k] = true

		info, err := d.Info()
		if err != nil {
			return fmt.Errorf("读取文件信息失败：%w", err)
		}
		if managed {
			total += info.Size()
			if info.Size() > maxFile || total > maxTotal || len(files) >= maxCount {
				return fmt.Errorf("共享内容超出此版容量，请查看使用说明。")
			}
			h, err := hashFile(path)
			if err != nil {
				return err
			}
			files = append(files, fileRecord{P: rel, H: strptr(h)})
		} else {
			h, err := baseHashFile(path)
			if err != nil {
				return err
			}
			base = append(base, fileRecord{P: rel, H: strptr(h)})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &manifestData{Files: sortedRecords(files), Base: sortedRecords(base)}, nil
}

// hashFile 流式计算普通文件的 sha256。
func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("打开文件失败 %s：%w", path, err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("读取文件失败 %s：%w", path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// baseHashFile 按 8 MiB 分块：每块 sha256，摘要拼接后再 sha256。
// 与 seed.py 的 base_hash 和 manager.js 的 baseHash 完全一致。
func baseHashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("打开文件失败 %s：%w", path, err)
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, baseHashBlock)
	for {
		n, err := io.ReadFull(f, buf)
		if n > 0 {
			part := sha256.Sum256(buf[:n])
			h.Write(part[:])
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("读取文件失败 %s：%w", path, err)
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// validateManifest 按服务端/原客户端的规则校验版本包。
func validateManifest(m *manifestData) error {
	if m == nil {
		return fmt.Errorf("这不是版本管家生成的联机版本包。")
	}
	if m.Format != workshopFormat || m.Kind != "release" {
		return fmt.Errorf("这不是版本管家生成的联机版本包。")
	}
	// Go 的空串对应原实现里的 null。
	if m.Commit != "" && !scanOID(m.Commit) {
		return fmt.Errorf("Git 版本编号异常。")
	}
	if err := scanRowsValid(m.Base, scanBase, "本体文件"); err != nil {
		return err
	}
	if err := scanRowsValid(m.Files, scanShared, "共享文件"); err != nil {
		return err
	}
	if !scanHasPath(m.Base, "gamemd.exe") {
		return fmt.Errorf("版本缺少游戏本体指纹。")
	}
	if !scanHasPath(m.Files, "ini/mentalomegamaps.ini") {
		return fmt.Errorf("版本缺少地图索引 INI/MentalOmegaMaps.ini。")
	}
	if m.ID != manifestID(m) {
		return fmt.Errorf("版本号与文件清单不符，包可能已损坏。")
	}
	return nil
}

// changes 按 keyPath 比较两组记录，返回新增/删除/修改的差量。
func changes(before, after []fileRecord) []deltaRecord {
	a := map[string]fileRecord{}
	b := map[string]fileRecord{}
	for _, r := range before {
		a[keyPath(r.P)] = r
	}
	for _, r := range after {
		b[keyPath(r.P)] = r
	}
	keys := make([]string, 0, len(a)+len(b))
	for k := range a {
		keys = append(keys, k)
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	out := []deltaRecord{}
	for _, k := range keys {
		old, hadOld := a[k]
		newer, hasNew := b[k]
		var oldHash, newHash *string
		if hadOld {
			oldHash = old.H
		}
		if hasNew {
			newHash = newer.H
		}
		if same(oldHash, newHash) {
			continue
		}
		p := ""
		if hasNew {
			p = newer.P
		} else if hadOld {
			p = old.P
		}
		out = append(out, deltaRecord{P: p, Old: oldHash, H: newHash})
	}
	return out
}

// findTag 先按 ID 精确匹配（允许至少 8 位的前缀），再按名称精确/包含匹配。
func findTag(st *statusData, nameOrID string) (*tagInfo, error) {
	q := strings.TrimSpace(nameOrID)
	if q == "" {
		return nil, fmt.Errorf("请填写标签名称或编号。")
	}
	if st == nil {
		return nil, fmt.Errorf("找不到标签「%s」。", nameOrID)
	}
	for i := range st.Tags {
		if st.Tags[i].ID == q {
			return &st.Tags[i], nil
		}
	}
	if utf8.RuneCountInString(q) >= 8 {
		var hit *tagInfo
		for i := range st.Tags {
			if len(st.Tags[i].ID) >= len(q) && strings.HasPrefix(st.Tags[i].ID, q) {
				if hit != nil {
					return nil, fmt.Errorf("标签编号前缀不唯一：%s", q)
				}
				hit = &st.Tags[i]
			}
		}
		if hit != nil {
			return hit, nil
		}
	}
	for i := range st.Tags {
		if st.Tags[i].Name == q {
			return &st.Tags[i], nil
		}
	}
	needle := strings.ToLower(q)
	var named *tagInfo
	for i := range st.Tags {
		if strings.Contains(strings.ToLower(st.Tags[i].Name), needle) {
			if named != nil {
				return nil, fmt.Errorf("标签名称不唯一：%s，请改用编号。", q)
			}
			named = &st.Tags[i]
		}
	}
	if named != nil {
		return named, nil
	}
	return nil, fmt.Errorf("找不到标签「%s」。", nameOrID)
}

// fetchManifest 拉取服务端版本包并校验。
func fetchManifest(api *apiClient, id string) (*manifestData, error) {
	var m manifestData
	if err := api.getJSON("/manifest/"+id, &m); err != nil {
		return nil, err
	}
	if err := validateManifest(&m); err != nil {
		return nil, err
	}
	return &m, nil
}

// readState 读取 <game>/MO-Version-Local/state.json；文件不存在返回空状态。
func readState(game string) (*localState, error) {
	data, err := os.ReadFile(filepath.Join(game, metaDir, "state.json"))
	if os.IsNotExist(err) {
		return &localState{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取本地状态失败：%w", err)
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if len(bytes.TrimSpace(data)) == 0 {
		return &localState{}, nil
	}
	var st localState
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("本地状态解析失败：%w", err)
	}
	return &st, nil
}

// writeState 以临时文件 + rename 的方式原子写入本地状态。
func writeState(game string, st *localState) error {
	if st == nil {
		st = &localState{}
	}
	dir := filepath.Join(game, metaDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建本地状态目录失败：%w", err)
	}
	tmp, err := os.CreateTemp(dir, "state-*.tmp")
	if err != nil {
		return fmt.Errorf("写入本地状态失败：%w", err)
	}
	name := tmp.Name()
	cleanup := true
	defer func() {
		tmp.Close()
		if cleanup {
			os.Remove(name)
		}
	}()
	if _, err := tmp.Write(compact(st)); err != nil {
		return fmt.Errorf("写入本地状态失败：%w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("写入本地状态失败：%w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("写入本地状态失败：%w", err)
	}
	if err := os.Rename(name, filepath.Join(dir, "state.json")); err != nil {
		return fmt.Errorf("写入本地状态失败：%w", err)
	}
	cleanup = false
	return nil
}

// Helpers -------------------------------------------------------------------

// scanShared 与 hub.py 的 SHARED 正则等价（路径先小写）。
func scanShared(p string) bool {
	if !scanSafePath(p) {
		return false
	}
	k := keyPath(p)
	switch k {
	case "rulesmo.ini", "artmo.ini", "aimo.ini", "soundmo.ini", "evamo.ini", "thememo.ini",
		"ra2md.csf", "ini/mentalomegamaps.ini", "ini/battleclient.ini", "resources/gameoptions.ini":
		return true
	}
	if len(k) >= len("stringtable")+len(".csf") && strings.HasPrefix(k, "stringtable") && strings.HasSuffix(k, ".csf") {
		digits := k[len("stringtable") : len(k)-len(".csf")]
		if digits != "" && scanDigits(digits) {
			return true
		}
	}
	for _, prefix := range []string{"ini/game options/", "ini/map code/"} {
		if strings.HasPrefix(k, prefix) {
			name := strings.TrimPrefix(k, prefix)
			if name != "" && !strings.Contains(name, "/") && strings.HasSuffix(name, ".ini") && len(name) > len(".ini") {
				return true
			}
		}
	}
	if strings.HasPrefix(k, "mapsmo/standard/") {
		name := strings.TrimPrefix(k, "mapsmo/standard/")
		if name != "" && !strings.Contains(name, "/") {
			for _, ext := range []string{".map", ".yrm", ".mpr", ".png"} {
				if strings.HasSuffix(name, ext) && len(name) > len(ext) {
					return true
				}
			}
		}
	}
	return false
}

// scanBase 本体指纹文件，仅根目录：任意 .mix、gamemd.exe、ares.dll、syringe.exe。
func scanBase(p string) bool {
	if !scanSafePath(p) {
		return false
	}
	k := keyPath(p)
	if strings.Contains(k, "/") {
		return false
	}
	if strings.HasSuffix(k, ".mix") && len(k) > len(".mix") {
		return true
	}
	return k == "gamemd.exe" || k == "ares.dll" || k == "syringe.exe"
}

// scanSafePath 对应 hub.py 的 shared()/manager.js 的 safePath：长度与文件名限制。
func scanSafePath(p string) bool {
	if utf8.RuneCountInString(p) > 480 {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if !scanNameOK(part) {
			return false
		}
	}
	return true
}

func scanNameOK(s string) bool {
	runes := []rune(s)
	if len(runes) == 0 || len(runes) > 220 {
		return false
	}
	if runes[0] == '.' || runes[0] == ' ' || runes[len(runes)-1] == '.' || runes[len(runes)-1] == ' ' {
		return false
	}
	for _, c := range runes {
		if c < 0x20 || c == 0x7f {
			return false
		}
		switch c {
		case '<', '>', ':', '"', '\\', '|', '?', '*':
			return false
		}
		if c >= 0x202a && c <= 0x202e || c >= 0x2066 && c <= 0x2069 {
			return false
		}
	}
	low := []rune(strings.ToLower(s))
	if len(low) >= 3 {
		head := string(low[:3])
		if head == "con" || head == "prn" || head == "aux" || head == "nul" {
			if len(low) == 3 || len(low) == 4 && low[3] == '.' {
				return false
			}
		}
		if head == "com" || head == "lpt" {
			if len(low) >= 4 {
				d := low[3]
				digit := d >= '1' && d <= '9' || strings.ContainsRune("¹²³", d)
				if digit && (len(low) == 4 || len(low) == 5 && low[4] == '.') {
					return false
				}
			}
		}
	}
	return true
}

func scanDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func scanHashOK(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

func scanOID(s string) bool {
	if len(s) != 40 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

func scanRowsValid(rows []fileRecord, predicate func(string) bool, label string) error {
	if len(rows) > maxCount {
		return fmt.Errorf("文件清单长度异常。")
	}
	seen := map[string]bool{}
	for _, r := range rows {
		name := r.P
		if name == "" {
			name = "空"
		}
		if !predicate(r.P) || seen[keyPath(r.P)] {
			return fmt.Errorf("有越界或重名的%s：%s", label, name)
		}
		seen[keyPath(r.P)] = true
		if r.H == nil || !scanHashOK(*r.H) {
			return fmt.Errorf("文件指纹无效：%s", name)
		}
	}
	return nil
}

func scanHasPath(rows []fileRecord, p string) bool {
	for _, r := range rows {
		if keyPath(r.P) == p {
			return true
		}
	}
	return false
}
