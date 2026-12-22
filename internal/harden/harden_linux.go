package harden

import "golang.org/x/sys/unix"

// unreadable also prevents core dumps, attaching a debugger, and reading
// /proc/PID/mem and environ.
func unreadable() { unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0) }
