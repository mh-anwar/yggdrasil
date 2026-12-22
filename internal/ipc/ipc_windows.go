package ipc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"path/filepath"
	"time"

	winio "github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"

	"github.com/mh-anwar/yggdrasil/internal/paths"
)

func userSID() (*windows.SID, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return u.User.Sid, nil
}

func address(sid *windows.SID) string {
	name := `\\.\pipe\yggdrasil-` + sid.String()
	if os.Getenv("YGG_HOME") != "" {
		h := sha256.Sum256([]byte(paths.State()))
		name += "-" + hex.EncodeToString(h[:8])
	}
	return name
}

// Dial connects to a running daemon after checking that it is the user's own.
func Dial() (net.Conn, error) {
	sid, err := userSID()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	c, err := winio.DialPipeContext(ctx, address(sid))
	if err != nil {
		return nil, err
	}
	if err := checkOwner(c, sid); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func checkOwner(c net.Conn, sid *windows.SID) error {
	h, ok := c.(interface{ Fd() uintptr })
	if !ok {
		return ErrNotOurs
	}
	sd, err := windows.GetSecurityInfo(windows.Handle(h.Fd()), windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	if owner == nil || !owner.Equals(sid) {
		return ErrNotOurs
	}
	return nil
}

type listener struct {
	net.Listener
	lock *os.File
}

// Listen takes the lock that only one daemon can hold and serves the pipe,
// which only the same user can open. Close also gives up the lock.
func Listen() (net.Listener, error) {
	sid, err := userSID()
	if err != nil {
		return nil, err
	}
	lock, err := takeLock()
	if err != nil {
		return nil, err
	}
	// The owner is set too: for an administrator it would be a group. go-winio
	// refuses remote clients and a second first instance.
	s := sid.String()
	l, err := winio.ListenPipe(address(sid), &winio.PipeConfig{SecurityDescriptor: "O:" + s + "D:P(A;;GA;;;" + s + ")"})
	if err != nil {
		lock.Close()
		return nil, err
	}
	return &listener{l, lock}, nil
}

func (l *listener) Close() error {
	err := l.Listener.Close()
	l.lock.Close()
	return err
}

func takeLock() (*os.File, error) {
	if err := paths.MakePrivate(paths.State()); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(paths.State(), "daemon.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped))
	if err != nil {
		f.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
			return nil, ErrInUse
		}
		return nil, err
	}
	return f, nil
}
