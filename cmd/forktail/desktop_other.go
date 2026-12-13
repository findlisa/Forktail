//go:build !windows

package main

import (
	"fmt"
	"os"
	"os/exec"
)

type trayController struct{}

func (t *trayController) Close() {}

func showFatalError(_ string, msg string) {
	fmt.Fprintf(os.Stderr, "Forktail startup error: %s\n", msg)
}

func openFolderInExplorer(_ string) {}

func openURLInDefaultBrowser(rawURL string) {
	cmd := exec.Command("xdg-open", rawURL)
	_ = cmd.Start()
}

func launchDesktopApp(launchURL, _ string, _ func()) {
	openBrowser(desktopBrowserFallbackURL(launchURL))
}

func startSystemTray(_ string, _, _, _ func()) *trayController {
	return &trayController{}
}
