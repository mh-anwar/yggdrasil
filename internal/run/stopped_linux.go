package run

import "golang.org/x/sys/unix"

// stopped reports whether our child was stopped since the last call. It does
// not collect the end of the child, which os/exec waits for.
func stopped(pid int) bool {
	var info unix.Siginfo
	err := unix.Waitid(unix.P_PID, pid, &info, unix.WSTOPPED|unix.WNOHANG, nil)
	return err == nil && info.Signo != 0
}
