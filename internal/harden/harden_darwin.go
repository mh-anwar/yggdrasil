package harden

import "golang.org/x/sys/unix"

// unreadable refuses debuggers. Reading the memory of a process needs a right
// on macOS that programs do not have by default.
func unreadable() { unix.PtraceDenyAttach() }
