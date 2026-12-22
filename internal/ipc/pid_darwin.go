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
	err := control(u, func(fd int) (err error) {
		pid, err = unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID)
		return err
	})
	return pid, err
}
