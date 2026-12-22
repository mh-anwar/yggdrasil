//go:build unix

package child

import (
	"os/exec"
	"syscall"
)

// prepare gives the program its own group, so that its children end with it.
func prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
