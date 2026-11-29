package main

// Shared types and helpers for the command-line client.
// All game-file access is native; no browser / WebUI is involved.

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	workshopFormat = "mental-omega-group/1"
	metaDir        = "MO-Version-Local"
	maxFile        = 128 << 20
	maxTotal       = 384 << 20
	maxCount       = 12000
)

type settings struct{ Server, Certificate, Token string }

type fileRecord struct {
	P string  `json:"p"`
	H *string `json:"h"`
}

type deltaRecord struct {
	P   string  `json:"p"`
	Old *string `json:"old"`
	H   *string `json:"h"`
}

type manifestData struct {
	Format string       `json:"format"`
	Kind   string       `json:"kind"`
	Commit string       `json:"commit"`
	Name   string       `json:"name"`
	Files  []fileRecord `json:"files"`
	Base   []fileRecord `json:"base"`
	ID     string       `json:"id"`
}

type modInfo struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Owner string `json:"owner"`
	Head  string `json:"head"`
}

type revisionInfo struct {
	ID           string   `json:"id"`
	Mod          string   `json:"mod"`
	Name         string   `json:"name"`
	Author       string   `json:"author"`
	Created      string   `json:"created"`
	Dependencies []string `json:"dependencies"`
	Parent       *string  `json:"parent"`
	Adopted      *string  `json:"adopted"`
}

type tagInfo struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Created   string   `json:"created"`
	Author    string   `json:"author"`
	Commit    string   `json:"commit"`
	Selection []string `json:"selection"`
}

type offerInfo struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
	Target   string `json:"target"`
	Expected string `json:"expected"`
	Author   string `json:"author"`
	Status   string `json:"status"`
	Created  string `json:"created"`
}

type statusData struct {
	Format    int            `json:"format"`
	Base      string         `json:"base"`
	Mods      []modInfo      `json:"mods"`
	Revisions []revisionInfo `json:"revisions"`
	Tags      []tagInfo      `json:"tags"`
	Offers    []offerInfo    `json:"offers"`
}

type localState struct {
	Baseline *manifestData `json:"baseline"`
	Undo     *string       `json:"undo"`
	Pending  *string       `json:"pending"`
	Tip      *string       `json:"tip"`
}

type journalEntry struct {
	Previous localState    `json:"previous"`
	Steps    []deltaRecord `json:"steps"`

	ID string `json:"-"`
}

// Helpers -------------------------------------------------------------------

func strptr(s string) *string { return &s }

func value(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func same(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func keyPath(p string) string { return strings.ToLower(p) }

func sha256Hex(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// compact matches the server's json.dumps(ensure_ascii=False, separators=(',',':')).
func compact(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

func sortedRecords(rows []fileRecord) []fileRecord {
	out := append([]fileRecord(nil), rows...)
	sort.Slice(out, func(i, j int) bool { return keyPath(out[i].P) < keyPath(out[j].P) })
	return out
}

func recordsOf(rows []fileRecord) [][]any {
	out := make([][]any, 0, len(rows))
	for _, r := range sortedRecords(rows) {
		out = append(out, []any{keyPath(r.P), nil, r.H})
	}
	return out
}

func manifestID(m *manifestData) string {
	return sha256Hex(compact([]any{workshopFormat, m.Commit, recordsOf(m.Base), recordsOf(m.Files)}))
}

func loadSettings(path string) (*settings, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取连接配置失败：%w", err)
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	var cfg settings
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("connection.json 解析失败：%w", err)
	}
	cfg.Token = strings.TrimSpace(cfg.Token)
	return &cfg, nil
}

func (cfg *settings) client() (*apiClient, error) {
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(cfg.Certificate)) || len(cfg.Token) < 32 {
		return nil, fmt.Errorf("连接配置无效")
	}
	base := strings.TrimRight(cfg.Server, "/")
	return &apiClient{
		base:  base,
		token: cfg.Token,
		hc: &http.Client{
			Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}},
			Timeout:   12 * time.Minute,
		},
	}, nil
}

// API client ----------------------------------------------------------------

type apiClient struct {
	base  string
	token string
	hc    *http.Client
}

func (c *apiClient) do(method, path, contentType string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return c.hc.Do(req)
}

func (c *apiClient) getJSON(path string, out any) error {
	resp, err := c.do("GET", path, "", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("服务器响应 %d：%s", resp.StatusCode, serverError(data))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

func (c *apiClient) postJSON(path string, in, out any) error {
	data, err := json.Marshal(in)
	if err != nil {
		return err
	}
	resp, err := c.do("POST", path, "application/json", bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("服务器响应 %d：%s", resp.StatusCode, serverError(body))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(body, out)
}

func (c *apiClient) postZip(path string, data []byte, out any) error {
	resp, err := c.do("POST", path, "application/zip", bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("服务器响应 %d：%s", resp.StatusCode, serverError(body))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(body, out)
}

func serverError(data []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &e) == nil && e.Error != "" {
		return e.Error
	}
	s := strings.TrimSpace(string(data))
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// Paths ---------------------------------------------------------------------

func metaPath(parts ...string) string {
	return filepath.Join(append([]string{metaDir}, parts...)...)
}
