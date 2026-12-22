package ipc

import (
	"io"
	"net"

	"golang.org/x/sys/unix"
)

// PeerPID returns the process at the other end of an accepted connection.
func PeerPID(c io.ReadWriteCloser) (int, error) {
	u, ok := c.(*net.UnixConn)
	if !ok {
		return 0, ErrNotOurs
	}
	pid := 0
	err := control(u, func(fd int) error {
		cred, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
		if err == nil {
			pid = int(cred.Pid)
		}
		return err
	})
	return pid, err
}
