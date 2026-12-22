//go:build unix

package ipc

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mh-anwar/yggdrasil/internal/paths"
)

// peerUID is a variable so that a test can play another user.
var peerUID = socketPeerUID

func address() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); runtime.GOOS != "darwin" && os.Getenv("YGG_HOME") == "" && filepath.IsAbs(dir) {
		return filepath.Join(dir, "yggdrasil", "ygg.sock")
	}
	return stateAddress()
}

func stateAddress() string {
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
// If there is none at our address, the daemon may have been started with other
// variables; it says in its lock file where it listens.
func Dial() (net.Conn, error) {
	addr := address()
	c, err := dialUnix(addr)
	if err == nil {
		return c, nil
	}
	if b, e := os.ReadFile(lockPath()); e == nil {
		if other := string(b); filepath.IsAbs(other) && other != addr {
			if c, e := dialUnix(other); e == nil || errors.Is(e, ErrNotOurs) {
				return c, e
			}
		}
	}
	return nil, err
}

func dialUnix(addr string) (net.Conn, error) {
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

// checkTime is how often a listener looks whether its socket is still there.
// It is a variable for the tests.
var checkTime = time.Minute

type listener struct {
	lock    *os.File
	stop    chan struct{}
	watcher sync.WaitGroup

	mu     sync.Mutex
	l      *net.UnixListener
	path   string
	id     os.FileInfo // of the socket
	closed bool
}

// Listen takes the lock that only one daemon can hold, removes a socket left
// behind by a dead one, and listens. Accept returns only connections of the
// same user. If the socket disappears, as when the system clears the folder at
// logout, Listen makes a new one; if the lock file does, Accept fails, since
// another daemon could start then. Close also gives up the lock.
func Listen() (net.Listener, error) {
	lock, err := takeLock()
	if err != nil {
		return nil, err
	}
	l := &listener{lock: lock, stop: make(chan struct{})}
	if err := l.open(); err != nil {
		lock.Close()
		return nil, err
	}
	l.watcher.Go(l.watch)
	return l, nil
}

// open listens at our address, or else in the state folder, and says so in the
// lock file.
func (l *listener) open() error {
	var err error
	for _, addr := range []string{address(), stateAddress()} {
		if addr == "" {
			err = fs.ErrNotExist
			continue
		}
		var u *net.UnixListener
		if u, err = listenUnix(addr); err != nil {
			continue
		}
		var id os.FileInfo
		if id, err = os.Lstat(addr); err == nil {
			if err = l.lock.Truncate(0); err == nil {
				_, err = l.lock.WriteAt([]byte(addr), 0)
			}
		}
		if err != nil {
			u.Close()
			continue
		}
		l.l, l.path, l.id = u, addr, id
		return nil
	}
	return err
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
	l.SetUnlinkOnClose(false) // it would remove whatever has that name by then
	// Until here the folder alone keeps others out.
	if err := os.Chmod(addr, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

func (l *listener) watch() {
	t := time.NewTicker(checkTime)
	defer t.Stop()
	for {
		select {
		case <-l.stop:
			return
		case <-t.C:
			l.check()
		}
	}
}

func (l *listener) check() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	mine, err := l.lock.Stat()
	now, err2 := os.Stat(lockPath())
	if err != nil || err2 != nil || !os.SameFile(mine, now) {
		l.closed = true
		l.l.Close()
		return
	}
	if l.present() {
		return
	}
	l.l.Close() // Accept goes on with the new one
	if l.open() != nil {
		l.closed = true
	}
}

// present reports whether our socket is still at its address.
func (l *listener) present() bool {
	now, err := os.Lstat(l.path)
	return err == nil && os.SameFile(l.id, now) && checkFolder(filepath.Dir(l.path)) == nil
}

func (l *listener) Accept() (net.Conn, error) {
	l.mu.Lock()
	u := l.l
	l.mu.Unlock()
	for {
		c, err := u.AcceptUnix()
		if err != nil {
			l.mu.Lock()
			next, closed := l.l, l.closed
			l.mu.Unlock()
			if closed || next == u {
				return nil, err
			}
			u = next
			continue
		}
		if checkPeer(c) == nil {
			return c, nil
		}
		c.Close()
	}
}

func (l *listener) Addr() net.Addr {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.l.Addr()
}

func (l *listener) Close() error {
	l.mu.Lock()
	select {
	case <-l.stop:
		l.mu.Unlock()
		return net.ErrClosed
	default:
	}
	close(l.stop)
	l.closed = true
	err := l.l.Close()
	if l.present() {
		os.Remove(l.path)
	}
	l.mu.Unlock()
	l.watcher.Wait()
	l.lock.Truncate(0)
	l.lock.Close()
	return err
}

func lockPath() string {
	if paths.State() == "" {
		return ""
	}
	return filepath.Join(paths.State(), "daemon.lock")
}

func takeLock() (*os.File, error) {
	if err := paths.MakePrivate(paths.State()); err != nil {
		return nil, err
	}
	for range 10 {
		f, err := os.OpenFile(lockPath(), os.O_CREATE|os.O_RDWR, 0o600)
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
		// The lock counts only for the file that has the name now.
		mine, err := f.Stat()
		now, err2 := os.Stat(lockPath())
		if err == nil && err2 == nil && os.SameFile(mine, now) {
			return f, nil
		}
		f.Close()
	}
	return nil, ErrInUse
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
