//go:build unix

package run

import (
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// group is the process group of a command. On a terminal it is a job, and we
// do for it what a shell does: lend it the terminal and take it back.
type group struct {
	cmd  *exec.Cmd
	tty  int // -1 without a terminal
	stop chan struct{}
	done chan struct{}
}

func newGroup(cmd *exec.Cmd) *group {
	g := &group{cmd: cmd, tty: -1}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if f, ok := cmd.Stdin.(*os.File); ok {
		fd := int(f.Fd())
		if fg, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP); err == nil {
			g.tty = fd
			if fg == unix.Getpgrp() {
				cmd.SysProcAttr.Foreground, cmd.SysProcAttr.Ctty = true, fd
			}
		}
	}
	return g
}

func (g *group) started() {
	if g.tty < 0 {
		return
	}
	g.stop, g.done = make(chan struct{}), make(chan struct{})
	changed := make(chan os.Signal, 1)
	signal.Notify(changed, unix.SIGCHLD)
	go func() {
		defer close(g.done)
		defer signal.Stop(changed)
		// Signals can be merged or come before Notify, so look now and then.
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			if stopped(g.cmd.Process.Pid) {
				g.suspend()
			}
			select {
			case <-changed:
			case <-t.C:
			case <-g.stop:
				return
			}
		}
	}()
}

const lastWords = 200 * time.Millisecond

// suspend is called when the command was stopped, by Ctrl-Z or because it
// wanted the terminal while in the background. We stop as well, so that the
// shell can go on, and wake the command when the shell wakes us.
func (g *group) suspend() {
	pid := g.cmd.Process.Pid
	fg, _ := unix.IoctlGetInt(g.tty, unix.TIOCGPGRP)
	if fg == pid {
		g.foreground(unix.Getpgrp())
	}
	if fg != unix.Getpgrp() { // else we were brought to the foreground, but not yet the command
		woken := make(chan os.Signal, 1)
		signal.Notify(woken, unix.SIGCONT)
		time.Sleep(lastWords) // what it printed just before still has to pass through us
		unix.Kill(0, unix.SIGTSTP)
		select {
		case <-woken:
		case <-time.After(time.Second): // nobody can stop us: there is no shell
		case <-g.stop:
		}
		signal.Stop(woken)
	}
	if fg, _ = unix.IoctlGetInt(g.tty, unix.TIOCGPGRP); fg == unix.Getpgrp() {
		g.foreground(pid)
	}
	unix.Kill(-pid, unix.SIGCONT)
}

func (g *group) foreground(pgrp int) {
	signal.Ignore(unix.SIGTTOU) // a background group is stopped for this otherwise
	unix.IoctlSetPointerInt(g.tty, unix.TIOCSPGRP, pgrp)
	signal.Reset(unix.SIGTTOU)
}

// failed takes the terminal back from a command that did not come to life.
func (g *group) failed() {
	if g.cmd.SysProcAttr.Foreground {
		g.foreground(unix.Getpgrp())
	}
}

func (g *group) kill() { unix.Kill(-g.cmd.Process.Pid, unix.SIGKILL) }

// release takes the terminal back if the command still has it.
func (g *group) release() {
	if g.tty < 0 {
		return
	}
	close(g.stop)
	<-g.done
	if fg, err := unix.IoctlGetInt(g.tty, unix.TIOCGPGRP); err == nil && fg == g.cmd.Process.Pid {
		g.foreground(unix.Getpgrp())
	}
}

func exitCode(p *os.ProcessState) int {
	if st, ok := p.Sys().(syscall.WaitStatus); ok && st.Signaled() {
		return 128 + int(st.Signal())
	}
	return p.ExitCode()
}
