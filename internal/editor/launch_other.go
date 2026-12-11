//go:build !windows

package editor

import (
	"os/exec"
	"runtime"
)

func launch(launcher, dir string) error {
	return startDetached(launcher, dir)
}

func openFolder(dir string) error {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	return startDetached(opener, dir)
}

func startDetached(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = args[len(args)-1]
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
