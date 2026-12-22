//go:build unix

package ipc

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/mh-anwar/yggdrasil/internal/paths"
)

// peerUID is a variable so that a test can play another user.
var peerUID = socketPeerUID

func address() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); runtime.GOOS != "darwin" && os.Getenv("YGG_HOME") == "" && filepath.IsAbs(dir) {
		return filepath.Join(dir, "yggdrasil", "ygg.sock")
	}
	if dir := paths.State(); dir != "" {
		return filepath.Join(dir, "run", "ygg.sock")
	}
	return ""
}

// checkFolder makes sure nobody else can put a socket there.
func checkFolder(dir string) error {
	i, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	st, ok := i.Sys().(*syscall.Stat_t)
	if !ok || !i.IsDir() || int(st.Uid) != os.Getuid() || i.Mode().Perm() != 0o700 {
		return ErrNotOurs
	}
	return nil
}

func checkPeer(c *net.UnixConn) error {
	uid, err := peerUID(c)
	if err != nil {
		return err
	}
	if uid != os.Getuid() {
		return ErrNotOurs
	}
	return nil
}

// Dial connects to a running daemon after checking that it is the user's own.
func Dial() (net.Conn, error) {
	addr := address()
	if addr == "" {
		return nil, fs.ErrNotExist
	}
	if err := checkFolder(filepath.Dir(addr)); err != nil {
		return nil, err
	}
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: addr, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err := checkPeer(c); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

type listener struct {
	*net.UnixListener
	lock *os.File
}

// Listen takes the lock that only one daemon can hold, removes a socket left
// behind by a dead one, and listens. Accept returns only connections of the
// same user. Close also gives up the lock.
func Listen() (net.Listener, error) {
	addr := address()
	if addr == "" {
		return nil, fs.ErrNotExist
	}
	lock, err := takeLock()
	if err != nil {
		return nil, err
	}
	l, err := listenUnix(addr)
	if err != nil {
		lock.Close()
		return nil, err
	}
	return &listener{l, lock}, nil
}

func listenUnix(addr string) (*net.UnixListener, error) {
	dir := filepath.Dir(addr)
	if err := paths.MakePrivate(dir); err != nil {
		return nil, err
	}
	if err := checkFolder(dir); err != nil {
		return nil, err
	}
	if err := os.Remove(addr); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: addr, Net: "unix"})
	if err != nil {
		return nil, err
	}
	// Until here the folder alone keeps others out.
	if err := os.Chmod(addr, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

func (l *listener) Accept() (net.Conn, error) {
	for {
		c, err := l.AcceptUnix()
		if err != nil {
			return nil, err
		}
		if checkPeer(c) == nil {
			return c, nil
		}
		c.Close()
	}
}

func (l *listener) Close() error {
	err := l.UnixListener.Close() // removes the socket file, so before the lock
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
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, ErrInUse
		}
		return nil, err
	}
	return f, nil
}

func control(c *net.UnixConn, f func(fd int) error) error {
	raw, err := c.SyscallConn()
	if err != nil {
		return err
	}
	var inner error
	if err := raw.Control(func(fd uintptr) { inner = f(int(fd)) }); err != nil {
		return err
	}
	return inner
}
