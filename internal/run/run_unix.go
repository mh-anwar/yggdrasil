//go:build unix

package run

import (
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
)

type group struct {
	cmd *exec.Cmd
	tty int // -1, or the terminal lent to the command
}

func newGroup(cmd *exec.Cmd) *group {
	g := &group{cmd, -1}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// A group in the background may not read the terminal, so it has to be
	// put in the foreground, if that is where we are.
	if f, ok := cmd.Stdin.(*os.File); ok {
		fd := int(f.Fd())
		if fg, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP); err == nil && fg == unix.Getpgrp() {
			g.tty = fd
			cmd.SysProcAttr.Foreground, cmd.SysProcAttr.Ctty = true, fd
		}
	}
	return g
}

func (g *group) started() {}

func (g *group) kill() { unix.Kill(-g.cmd.Process.Pid, unix.SIGKILL) }

// release takes the terminal back.
func (g *group) release() {
	if g.tty < 0 || g.cmd.Process == nil {
		return
	}
	signal.Ignore(unix.SIGTTOU) // a background group is stopped for the next call otherwise
	unix.IoctlSetPointerInt(g.tty, unix.TIOCSPGRP, unix.Getpgrp())
	signal.Reset(unix.SIGTTOU)
}

func exitCode(p *os.ProcessState) int {
	if st, ok := p.Sys().(syscall.WaitStatus); ok && st.Signaled() {
		return 128 + int(st.Signal())
	}
	return p.ExitCode()
}
