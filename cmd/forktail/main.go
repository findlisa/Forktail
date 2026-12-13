package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"forktail/internal/adapter"
	"forktail/internal/api"
	"forktail/internal/chat"
	"forktail/internal/config"
	"forktail/internal/git"
	"forktail/internal/pty"
	"forktail/internal/store"
	"forktail/internal/ui"
)

// Version is set at build time via -ldflags or defaults to 0.9.0.
var Version = "0.9.0"

func desktopBrowserFallbackURL(rawURL string) string {
	return strings.Replace(rawURL, "?forktailDesktop=1", "", 1)
}

func main() {
	// Built-in sub-worker orchestration CLI (`forktail worker start|list|read|send`).
	if len(os.Args) >= 2 && os.Args[1] == "worker" {
		os.Exit(runWorkerCLI(os.Args[2:], os.Getenv, os.Stdout, os.Stderr))
	}

	var (
		portFlag    int
		noOpenFlag  bool
		dataDirFlag string
		modeFlag    string
		versionFlag bool
	)

	flag.IntVar(&portFlag, "port", -1, "HTTP listen port on 127.0.0.1 (0 = auto free port)")
	flag.BoolVar(&noOpenFlag, "no-open", false, "Do not automatically open the browser or desktop window on startup")
	flag.StringVar(&dataDirFlag, "data-dir", "", "Portable data directory (default: D:\\Forktail on Windows)")
	flag.StringVar(&modeFlag, "mode", defaultAppMode, "Launch mode: cli | web | app")
	flag.BoolVar(&versionFlag, "version", false, "Print version and exit")
	flag.Parse()

	mode := strings.ToLower(strings.TrimSpace(modeFlag))
	if mode != "cli" && mode != "web" && mode != "app" {
		mode = defaultAppMode
	}

	if versionFlag {
		fmt.Printf("Forktail v%s (%s)\n", Version, mode)
		return
	}

	fatal := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		log.Print(msg)
		showFatalError(mode, msg)
		os.Exit(1)
	}

	dataDir, err := config.ResolveDataDir(dataDirFlag)
	if err != nil {
		fatal("解析数据目录失败: %v", err)
	}

	// Single-instance reuse for GUI modes (Forktail web / app): if an instance is already running
	// on this dataDir, simply bring up its browser / standalone window instead of spawning duplicates.
	instanceFile := filepath.Join(dataDir, "forktail-instance.json")
	if mode != "cli" && portFlag < 0 && !noOpenFlag {
		if existingLaunch, ok := probeRunningInstance(instanceFile); ok {
			if mode == "app" {
				launchDesktopApp(existingLaunch, filepath.Join(dataDir, "app-profile"), nil)
			} else {
				openURLInDefaultBrowser(existingLaunch)
			}
			return
		}
	}

	cfgMgr, err := config.NewManager(dataDir)
	if err != nil {
		fatal("初始化配置失败: %v", err)
	}

	// In GUI modes (web / app), write server logs to portable <dataDir>/logs/forktail-server.log.
	if mode != "cli" {
		logFile := filepath.Join(cfgMgr.LogsDir(), "forktail-server.log")
		if f, fErr := os.OpenFile(logFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); fErr == nil {
			defer f.Close()
			log.SetOutput(f)
		}
	}

	// Pre-warm runtime CLI model catalogs in the background so the UI gets real models immediately.
	adapter.WarmupModels(cfgMgr.Get().Adapters)

	st, err := store.Open(cfgMgr.DBPath())
	if err != nil {
		fatal("打开数据库失败: %v", err)
	}
	defer st.Close()

	events := api.NewEventHub()

	ptyMgr := pty.NewManager(func(sessionID, status string, pid *int, exitCode *int) {
		_ = st.UpdateSessionStatus(context.Background(), sessionID, status, pid, exitCode)
		events.Publish("session.status", map[string]any{
			"sessionId": sessionID,
			"status":    status,
			"pid":       pid,
			"exitCode":  exitCode,
		})
	})

	chatRunner := chat.NewRunner(st, func(eventType string, payload any) {
		events.Publish(eventType, payload)
	})

	gitMgr := git.NewManager(func() string {
		return cfgMgr.Get().GitPath
	})

	authToken, err := api.GenerateAuthToken()
	if err != nil {
		fatal("生成本地认证令牌失败: %v", err)
	}

	shutdownCh := make(chan struct{})
	var shutdownOnce sync.Once
	triggerShutdown := func() {
		shutdownOnce.Do(func() {
			close(shutdownCh)
		})
	}

	srv := api.NewServer(api.Options{
		Version:      Version,
		AuthToken:    authToken,
		Config:       cfgMgr,
		Store:        st,
		Git:          gitMgr,
		PTY:          ptyMgr,
		Chat:         chatRunner,
		Events:       events,
		UIHandler:    ui.Handler(),
		ShutdownFunc: triggerShutdown,
	})

	cfg := cfgMgr.Get()
	listenPort := cfg.Port
	if portFlag >= 0 {
		listenPort = portFlag
	}

	addr := fmt.Sprintf("127.0.0.1:%d", listenPort)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fatal("监听端口 %s 失败: %v", addr, err)
	}
	tcpAddr := ln.Addr().(*net.TCPAddr)
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", tcpAddr.Port)
	launchURL := fmt.Sprintf("%s/#token=%s", baseURL, authToken)
	if mode == "app" {
		// Mark the dedicated desktop window so the frontend can keep its native title blank.
		launchURL = fmt.Sprintf("%s/?forktailDesktop=1#token=%s", baseURL, authToken)
	}

	writeRunningInstance(instanceFile, os.Getpid(), mode, baseURL, launchURL)
	defer removeRunningInstance(instanceFile, os.Getpid())

	exePath, _ := os.Executable()
	chatRunner.SetServerRuntime(baseURL, authToken, exePath)

	httpServer := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
	}

	if mode == "cli" {
		fmt.Printf("Forktail v%s (%s) listening on %s\n", Version, mode, baseURL)
		fmt.Printf("Data dir: %s\n", cfgMgr.DataDir())
		fmt.Printf("Launch URL: %s\n", launchURL)
	} else {
		log.Printf("Forktail v%s (%s) listening on %s (dataDir=%s)", Version, mode, baseURL, cfgMgr.DataDir())
	}

	errCh := make(chan error, 1)
	go func() {
		if err := httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	var tray *trayController
	switch mode {
	case "cli":
		if !noOpenFlag && cfg.AutoOpenBrowser {
			go openBrowser(launchURL)
		}
	case "web":
		tray = startSystemTray(
			fmt.Sprintf("Forktail v%s · 运行中 (%s)", Version, baseURL),
			func() { openBrowser(launchURL) },
			func() { openFolderInExplorer(cfgMgr.DataDir()) },
			triggerShutdown,
		)
		if !noOpenFlag && cfg.AutoOpenBrowser {
			go openBrowser(launchURL)
		}
	case "app":
		openAppWindow := func() {
			launchDesktopApp(launchURL, cfgMgr.AppProfileDir(), triggerShutdown)
		}
		tray = startSystemTray(
			fmt.Sprintf("Forktail v%s 桌面版 · 运行中", Version),
			openAppWindow,
			func() { openFolderInExplorer(cfgMgr.DataDir()) },
			triggerShutdown,
		)
		if !noOpenFlag {
			go func() {
				time.Sleep(180 * time.Millisecond)
				openAppWindow()
			}()
		}
	}
	if tray != nil {
		defer tray.Close()
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		if mode == "cli" {
			fmt.Printf("\nReceived %v, shutting down cleanly...\n", sig)
		}
	case <-shutdownCh:
		if mode == "cli" {
			fmt.Printf("\nShutdown requested, closing cleanly...\n")
		}
	case serveErr := <-errCh:
		if serveErr != nil {
			log.Printf("server error: %v", serveErr)
		}
	}

	if tray != nil {
		tray.Close()
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)

	chatRunner.CloseAll()
	ptyMgr.CloseAll()
	_ = st.Close()
}

func openBrowser(rawURL string) {
	time.Sleep(250 * time.Millisecond)
	openURLInDefaultBrowser(rawURL)
}

type instanceRecord struct {
	PID       int    `json:"pid"`
	Mode      string `json:"mode"`
	BaseURL   string `json:"baseUrl"`
	LaunchURL string `json:"launchUrl"`
}

func probeRunningInstance(path string) (string, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var rec instanceRecord
	if err := json.Unmarshal(raw, &rec); err != nil || rec.BaseURL == "" || rec.LaunchURL == "" {
		return "", false
	}
	client := &http.Client{Timeout: 600 * time.Millisecond}
	resp, err := client.Get(rec.BaseURL + "/api/health")
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	return rec.LaunchURL, true
}

func writeRunningInstance(path string, pid int, mode, baseURL, launchURL string) {
	b, err := json.MarshalIndent(instanceRecord{
		PID:       pid,
		Mode:      mode,
		BaseURL:   baseURL,
		LaunchURL: launchURL,
	}, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, b, 0o600)
}

func removeRunningInstance(path string, pid int) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var rec instanceRecord
	if json.Unmarshal(raw, &rec) == nil && rec.PID == pid {
		_ = os.Remove(path)
	}
}
