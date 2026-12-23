//go:build !windows

package viewer

import "os/exec"

func newConsole(*exec.Cmd) {}
