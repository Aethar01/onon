package viewer

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// newConsole gives a console program a console window of its own, as onon has
// none.
func newConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE}
}
