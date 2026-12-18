package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"db-mcp-hub/internal/audit"
	"db-mcp-hub/internal/clientcfg"
	"db-mcp-hub/internal/config"
	"db-mcp-hub/internal/dbmgr"
	"db-mcp-hub/internal/mcpserver"
	"db-mcp-hub/internal/web"
)

var version = "1.1.0-preview.4"

func main() {
	hostFlag := flag.String("host", "", "HTTP listen host (overrides config, default 127.0.0.1)")
	portFlag := flag.Int("port", 0, "HTTP listen port (overrides config, default 29481)")
	configFlag := flag.String("config", "", "Path to config.json (default: <exeDir>/data/config.json)")
	noBrowser := flag.Bool("no-browser", false, "Do not open browser automatically on startup")
	openBrowserFlag := flag.Bool("open-browser", false, "Open browser automatically on startup (Windows tray mode)")
	noTray := flag.Bool("no-tray", false, "Disable the Windows notification icon")
	stdioMode := flag.Bool("stdio", false, "Run as stdio MCP server instead of HTTP server + Web UI")
	showVersion := flag.Bool("version", false, "Print version and exit")
	prepareConsole()
	flag.Parse()

	if *showVersion {
		fmt.Printf("db-mcp-hub %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		return
	}

	tray := !*noTray && !*stdioMode && useTray(false)
	if err := runWithOptions(resolveConfigPath(*configFlag), *hostFlag, *portFlag, runOptions{
		stdioMode:   *stdioMode,
		noBrowser:   *noBrowser,
		tray:        tray,
		openBrowser: *openBrowserFlag,
	}); err != nil {
		log.Print(err)
		if tray {
			showError(err.Error())
		}
		os.Exit(1)
	}
}

func run(cfgPath, hostFlag string, portFlag int, stdioMode, noBrowser, tray bool) error {
	return runWithOptions(cfgPath, hostFlag, portFlag, runOptions{
		stdioMode:   stdioMode,
		noBrowser:   noBrowser,
		tray:        tray,
		openBrowser: !noBrowser,
	})
}

func shouldAutoOpenBrowser(opts runOptions) bool {
	if opts.noBrowser {
		return false
	}
	if opts.tray && runtime.GOOS == "windows" && !opts.openBrowser {
		return false
	}
	return true
}

type runOptions struct {
	stdioMode   bool
	noBrowser   bool
	tray        bool
	openBrowser bool
}

func runWithOptions(cfgPath, hostFlag string, portFlag int, opts runOptions) error {
	store, err := config.NewStore(cfgPath)
	if err != nil {
		return fmt.Errorf("加载配置失败 (%s): %w", cfgPath, err)
	}

	auditor := audit.NewLogger(500)
	manager := dbmgr.NewManager(store, auditor)
	defer manager.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if opts.stdioMode {
		if err := mcpserver.RunStdio(ctx, manager, version); err != nil && !errors.Is(err, context.Canceled) {
			return fmt.Errorf("Stdio MCP 服务异常退出: %w", err)
		}
		return nil
	}

	srvCfg := store.GetConfig().Server
	host := srvCfg.Host
	if hostFlag != "" {
		host = hostFlag
	}
	if host == "" {
		host = "127.0.0.1"
	}
	port := srvCfg.Port
	if portFlag > 0 {
		port = portFlag
	}
	if port <= 0 {
		port = 29481
	}

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	displayHost := host
	if displayHost == "0.0.0.0" || displayHost == "::" {
		displayHost = "127.0.0.1"
	}
	uiURL := "http://" + net.JoinHostPort(displayHost, strconv.Itoa(port))
	mcpURL := uiURL + "/mcp"

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		// If already running on the same local port, open browser directly for friendly double-click UX.
		if !opts.noBrowser && isRunningHub(uiURL, cfgPath) {
			log.Printf("检测到 DB MCP Hub 已在 %s 运行，直接为您打开控制台...", uiURL)
			return openBrowser(uiURL)
		}
		return fmt.Errorf("端口 %s 监听失败: %w（可用 --port 指定其他端口）", addr, err)
	}
	defer listener.Close()

	mux := http.NewServeMux()
	webHandler := &web.Handler{
		Version:    version,
		MCPURL:     mcpURL,
		Store:      store,
		Manager:    manager,
		Auditor:    auditor,
		Installer:  clientcfg.NewInstaller(),
		ServerName: "db-mcp-hub",
		Instance:   instanceFingerprint(uiURL, cfgPath),
	}
	webHandler.RegisterRoutes(mux)

	// Mount Streamable HTTP MCP server at /mcp
	mcpHandler := mcpserver.NewScopedHTTPHandler(manager, version, func(header string) (func(string) bool, bool) {
		return store.GetConfig().Server.Authorize(header)
	})
	mux.Handle("/mcp", mcpHandler)

	httpServer := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	if opts.tray {
		removeTray, trayErr := startTray(uiURL, stop)
		if trayErr != nil {
			log.Printf("Windows 托盘初始化失败，已降级为无托盘模式继续运行：%v", trayErr)
			opts.tray = false
		}
		if removeTray != nil {
			defer removeTray()
		}
	}

	fmt.Println("====================================================")
	fmt.Printf("  DB MCP Hub v%s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
	fmt.Printf("  图形化控制台 : %s\n", uiURL)
	fmt.Printf("  MCP 端点地址 : %s\n", mcpURL)
	fmt.Printf("  配置文件路径 : %s\n", cfgPath)
	if opts.tray {
		fmt.Println("  右键单击托盘图标可停止服务")
	} else {
		fmt.Println("  按 Ctrl+C 停止服务")
	}
	fmt.Println("====================================================")

	if shouldAutoOpenBrowser(opts) {
		go func() {
			if err := openBrowser(uiURL); err != nil {
				log.Print(err)
				if opts.tray {
					showError(err.Error())
				}
			}
		}()
	}

	errCh := make(chan error, 1)
	go func() {
		if err := httpServer.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		log.Println("正在优雅关闭 DB MCP Hub...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			return httpServer.Close()
		}
	case serveErr := <-errCh:
		if serveErr != nil {
			return fmt.Errorf("HTTP 服务异常退出: %w", serveErr)
		}
	}
	return nil
}

func resolveConfigPath(explicit string) string {
	if explicit != "" {
		abs, err := filepath.Abs(explicit)
		if err == nil {
			return abs
		}
		return explicit
	}
	exe, err := os.Executable()
	if err == nil {
		exeDir := filepath.Dir(exe)
		// Avoid writing into go build temp dir during `go run`
		if !isTempPath(exeDir) {
			return filepath.Join(exeDir, "data", "config.json")
		}
	}
	cwd, err := os.Getwd()
	if err == nil {
		return filepath.Join(cwd, "data", "config.json")
	}
	return filepath.Join("data", "config.json")
}

func isTempPath(p string) bool {
	tmp := os.TempDir()
	if tmp == "" {
		return false
	}
	rel, err := filepath.Rel(tmp, p)
	return err == nil && rel != ".." && len(rel) > 0 && rel[0] != '.'
}

func isRunningHub(uiURL, cfgPath string) bool {
	client := &http.Client{
		Timeout:       1200 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Get(uiURL + "/api/auth/status")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var status struct {
		App      string `json:"app"`
		Instance string `json:"instance"`
	}
	return resp.StatusCode == http.StatusOK &&
		json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&status) == nil &&
		status.App == "db-mcp-hub" &&
		status.Instance == instanceFingerprint(uiURL, cfgPath)
}

func instanceFingerprint(uiURL, cfgPath string) string {
	sum := sha256.Sum256([]byte(uiURL + "|" + cfgPath))
	return fmt.Sprintf("%x", sum[:])
}

func validateBrowserURL(targetURL string) error {
	for _, r := range targetURL {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return fmt.Errorf("无效的浏览器 URL（包含控制字符）")
		}
	}
	u, err := url.Parse(targetURL)
	if err != nil {
		return fmt.Errorf("无效的浏览器 URL：%w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("无效的浏览器 URL（仅支持 HTTP/HTTPS）")
	}
	if u.Host == "" {
		return fmt.Errorf("无效的浏览器 URL（缺少 Host）")
	}
	return nil
}
