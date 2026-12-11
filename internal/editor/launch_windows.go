//go:build windows

package editor

import (
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func launch(launcher, dir string) error {
	return startDetached(launcher, dir)
}

func openFolder(dir string) error {
	return startDetached("explorer.exe", dir)
}

func startDetached(launcher string, args ...string) error {
	ext := strings.ToLower(filepath.Ext(launcher))
	isBatch := ext == ".cmd" || ext == ".bat"

	var cmd *exec.Cmd
	if isBatch {
		// .cmd/.bat need cmd.exe; keep the launcher and path as separate argv
		// entries so Go performs the Windows quoting for us.
		cmd = exec.Command("cmd.exe", append([]string{"/d", "/c", launcher}, args...)...)
	} else {
		cmd = exec.Command(launcher, args...)
	}
	cmd.Dir = args[len(args)-1]
	// Hide only the transient cmd.exe console; GUI IDEs must keep their own windows.
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: isBatch}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
