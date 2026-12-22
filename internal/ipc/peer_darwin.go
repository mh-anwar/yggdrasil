package ipc

import (
	"net"

	"golang.org/x/sys/unix"
)

func socketPeerUID(c *net.UnixConn) (int, error) {
	uid := -1
	err := control(c, func(fd int) error {
		cred, err := unix.GetsockoptXucred(fd, unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		if err == nil {
			uid = int(cred.Uid)
		}
		return err
	})
	return uid, err
}
