//go:build !windows

package runner

import "os/exec"

func hideConsoleWindow(_ *exec.Cmd) {}
