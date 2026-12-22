package ipc

import (
	"io"

	"golang.org/x/sys/windows"
)

// PeerPID returns the process at the other end of an accepted connection.
func PeerPID(c io.ReadWriteCloser) (int, error) {
	h, ok := c.(interface{ Fd() uintptr })
	if !ok {
		return 0, ErrNotOurs
	}
	var pid uint32
	err := windows.GetNamedPipeClientProcessId(windows.Handle(h.Fd()), &pid)
	return int(pid), err
}
