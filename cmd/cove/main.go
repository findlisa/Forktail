package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"cove/internal/api"
	"cove/internal/chat"
	"cove/internal/config"
	"cove/internal/git"
	"cove/internal/pty"
	"cove/internal/store"
	"cove/internal/ui"
)

// Version is set at build time via -ldflags or defaults to 0.3.0.
var Version = "0.3.0"

func main() {
	// Built-in sub-worker orchestration CLI (`cove worker start|list|read|send`).
	if len(os.Args) >= 2 && os.Args[1] == "worker" {
		os.Exit(runWorkerCLI(os.Args[2:], os.Getenv, os.Stdout, os.Stderr))
	}

	var (
		portFlag    int
		noOpenFlag  bool
		dataDirFlag string
		versionFlag bool
	)

	flag.IntVar(&portFlag, "port", -1, "HTTP listen port on 127.0.0.1 (0 = auto free port)")
	flag.BoolVar(&noOpenFlag, "no-open", false, "Do not automatically open the browser on startup")
	flag.StringVar(&dataDirFlag, "data-dir", "", "Portable data directory (default: ./data next to cove.exe)")
	flag.BoolVar(&versionFlag, "version", false, "Print version and exit")
	flag.Parse()

	if versionFlag {
		fmt.Printf("Cove v%s\n", Version)
		return
	}

	dataDir, err := config.ResolveDataDir(dataDirFlag)
	if err != nil {
		log.Fatalf("resolve data dir: %v", err)
	}

	cfgMgr, err := config.NewManager(dataDir)
	if err != nil {
		log.Fatalf("init config: %v", err)
	}

	st, err := store.Open(cfgMgr.DBPath())
	if err != nil {
		log.Fatalf("open database: %v", err)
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
		log.Fatalf("generate auth token: %v", err)
	}

	srv := api.NewServer(api.Options{
		Version:   Version,
		AuthToken: authToken,
		Config:    cfgMgr,
		Store:     st,
		Git:       gitMgr,
		PTY:       ptyMgr,
		Chat:      chatRunner,
		Events:    events,
		UIHandler: ui.Handler(),
	})

	cfg := cfgMgr.Get()
	listenPort := cfg.Port
	if portFlag >= 0 {
		listenPort = portFlag
	}

	addr := fmt.Sprintf("127.0.0.1:%d", listenPort)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("listen %s: %v", addr, err)
	}
	tcpAddr := ln.Addr().(*net.TCPAddr)
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", tcpAddr.Port)
	launchURL := fmt.Sprintf("%s/#token=%s", baseURL, authToken)

	exePath, _ := os.Executable()
	chatRunner.SetServerRuntime(baseURL, authToken, exePath)

	httpServer := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
	}

	fmt.Printf("Cove v%s listening on %s\n", Version, baseURL)
	fmt.Printf("Data dir: %s\n", cfgMgr.DataDir())
	fmt.Printf("Launch URL: %s\n", launchURL)

	if !noOpenFlag && cfg.AutoOpenBrowser {
		go openBrowser(launchURL)
	}

	errCh := make(chan error, 1)
	go func() {
		if err := httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		fmt.Printf("\nReceived %v, shutting down cleanly...\n", sig)
	case serveErr := <-errCh:
		if serveErr != nil {
			log.Printf("server error: %v", serveErr)
		}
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
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL)
	_ = cmd.Start()
}
