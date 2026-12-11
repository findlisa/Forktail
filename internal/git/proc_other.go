//go:build !windows

package git

import "os/exec"

func hideGitWindow(_ *exec.Cmd) {}
