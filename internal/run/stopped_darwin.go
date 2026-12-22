package run

import "golang.org/x/sys/unix"

const sstop = 4 // <sys/proc.h>

// stopped reports whether the process is stopped now.
func stopped(pid int) bool {
	p, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	return err == nil && p.Proc.P_stat == sstop
}
