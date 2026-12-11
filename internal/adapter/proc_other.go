//go:build !windows

package adapter

import "os/exec"

func hideWindow(cmd *exec.Cmd) {}
