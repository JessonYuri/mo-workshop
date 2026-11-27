package main

import (
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

//go:embed index.html ui.js manager.js history.js saves.js vendor/jszip.min.js
var pages embed.FS

type settings struct{ Server, Certificate, Token string }

func run() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "connection.json"))
	if err != nil {
		return fmt.Errorf("请先完整解压客户端，保留 connection.json：%w", err)
	}
	var cfg settings
	if err = json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	endpoint, err := url.Parse(cfg.Server)
	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" || endpoint.User != nil || endpoint.Path != "" {
		return fmt.Errorf("服务器地址无效")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(cfg.Certificate)) || len(cfg.Token) < 32 {
		return fmt.Errorf("连接配置无效")
	}
	upstream := http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, ResponseHeaderTimeout: 4 * time.Minute}, Timeout: 12 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	if len(os.Args) == 2 && os.Args[1] == "--check" {
		req, err := http.NewRequest("GET", cfg.Server+"/status", nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
		resp, err := upstream.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return fmt.Errorf("服务器响应 %d", resp.StatusCode)
		}
		var status struct {
			Format int
			Base   string
		}
		if err = json.NewDecoder(resp.Body).Decode(&status); err != nil {
			return err
		}
		if status.Format != 2 || len(status.Base) != 40 {
			return fmt.Errorf("主干没有版本")
		}
		fmt.Printf("连接成功，服务版本=%d，官方底版=%s\n", status.Format, status.Base)
		return nil
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:24683")
	if err != nil {
		listener, err = net.Listen("tcp4", "127.0.0.1:0")
	}
	if err != nil {
		return err
	}
	host := listener.Addr().String()
	origin := "http://" + host
	cookieName := fmt.Sprintf("mo_session_%d", listener.Addr().(*net.TCPAddr).Port)
	salt := make([]byte, 32)
	if _, err = rand.Read(salt); err != nil {
		return err
	}
	secret := hex.EncodeToString(salt)
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		if r.Host != host || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != origin) {
			http.Error(w, "拒绝外部请求", 403)
			return
		}
		if r.URL.Path == "/start/"+secret && r.Method == "GET" {
			http.SetCookie(w, &http.Cookie{Name: cookieName, Value: secret, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		cookie, err := r.Cookie(cookieName)
		if err != nil || cookie.Value != secret {
			http.Error(w, "请通过客户端启动窗口打开。", 403)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			path := strings.TrimPrefix(r.URL.Path, "/api")
			if !(r.Method == "GET" && (path == "/status" || strings.HasPrefix(path, "/manifest/") || strings.HasPrefix(path, "/blob/")) || r.Method == "POST" && (path == "/files" || path == "/snapshot" || path == "/compose" || path == "/tag" || path == "/publish" || path == "/offer" || path == "/review")) {
				http.NotFound(w, r)
				return
			}
			if r.Method == "POST" && (r.Header.Get("Origin") != origin || r.Header.Get("X-MO-Client") != "1") {
				http.Error(w, "请求来源无效", 403)
				return
			}
			req, err := http.NewRequestWithContext(r.Context(), r.Method, cfg.Server+path, r.Body)
			if err != nil {
				http.Error(w, "请求无效", 400)
				return
			}
			req.ContentLength = r.ContentLength
			req.Header.Set("Content-Type", r.Header.Get("Content-Type"))
			req.Header.Set("Authorization", "Bearer "+cfg.Token)
			response, err := upstream.Do(req)
			if err != nil {
				http.Error(w, "连接版本服务器失败："+err.Error(), 502)
				return
			}
			defer response.Body.Close()
			for _, k := range []string{"Content-Type", "Content-Length"} {
				if v := response.Header.Get(k); v != "" {
					w.Header().Set(k, v)
				}
			}
			w.WriteHeader(response.StatusCode)
			io.Copy(w, response.Body)
			return
		}
		if r.Method != "GET" {
			http.NotFound(w, r)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path == "" {
			path = "index.html"
		}
		if !fs.ValidPath(path) {
			http.NotFound(w, r)
			return
		}
		body, err := pages.ReadFile(path)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if strings.HasSuffix(path, ".js") {
			w.Header().Set("Content-Type", "application/javascript")
		} else {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		}
		w.Write(body)
	})
	start := origin + "/start/" + secret
	fmt.Println("心灵终结 · 联机版本管家\n关闭这个窗口即可退出。浏览器未自动打开时，请用 Edge 或 Chrome 打开以下本机地址：\n" + start)
	if len(os.Args) == 1 || os.Args[1] != "--no-open" {
		switch runtime.GOOS {
		case "darwin":
			go func() {
				if err := exec.Command("open", "-a", "Google Chrome", start).Run(); err != nil {
					exec.Command("open", "-a", "Microsoft Edge", start).Run()
				}
			}()
		case "windows":
			exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", "microsoft-edge:"+start).Start()
		}
	}
	server := http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	return server.Serve(listener)
}
func main() {
	if err := run(); err != nil {
		log.Print(err)
		fmt.Println("按回车退出")
		if len(os.Args) == 1 {
			fmt.Scanln()
		}
		os.Exit(1)
	}
}
