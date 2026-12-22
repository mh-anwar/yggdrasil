//go:build unix

package ipc

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/proto"
)

func TestLines(t *testing.T) {
	var b bytes.Buffer
	big := strings.Repeat("x", proto.MaxMessage)
	for _, s := range []string{"a", "", big} {
		if err := WriteLine(&b, []byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	r := bufio.NewReader(&b)
	for _, s := range []string{"a", "", big} {
		if got, err := ReadLine(r); err != nil || string(got) != s {
			t.Fatalf("%.10q, %v", got, err)
		}
	}
	if _, err := ReadLine(r); err != io.EOF {
		t.Error(err)
	}
	if _, err := ReadLine(bufio.NewReader(strings.NewReader(big + "x\n"))); err != proto.ErrMalformed {
		t.Error(err)
	}
	if _, err := ReadLine(bufio.NewReader(strings.NewReader("half"))); err != io.ErrUnexpectedEOF {
		t.Error(err)
	}
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	l, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func TestListenDial(t *testing.T) {
	home := t.TempDir()
	t.Setenv("YGG_HOME", home)
	if _, err := Dial(); err == nil {
		t.Fatal("connected to nothing")
	}
	// A socket left behind by a dead daemon.
	sock := filepath.Join(home, "run", "ygg.sock")
	os.Mkdir(filepath.Dir(sock), 0o755)
	os.WriteFile(sock, nil, 0o644)

	l := listen(t)
	if _, err := Listen(); err != ErrInUse {
		t.Errorf("second listener: %v", err)
	}
	for name, mode := range map[string]os.FileMode{sock: 0o600, filepath.Dir(sock): 0o700, filepath.Join(home, "daemon.lock"): 0o600} {
		if i, err := os.Stat(name); err != nil || i.Mode().Perm() != mode {
			t.Errorf("%s: %v %v", name, i.Mode(), err)
		}
	}
	go func() {
		c, err := l.Accept()
		if err == nil {
			WriteLine(c, []byte("hi"))
			c.Close()
		}
	}()
	c, err := Dial()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ReadLine(bufio.NewReader(c)); string(got) != "hi" {
		t.Error(got, err)
	}
	c.Close()

	l.Close()
	listen(t) // the lock is free again
}

func TestDialRefusesForeignFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("YGG_HOME", home)
	listen(t)
	run := filepath.Join(home, "run")
	os.Chmod(run, 0o755)
	if _, err := Dial(); err != ErrNotOurs {
		t.Errorf("open folder: %v", err)
	}
	os.Chmod(run, 0o700)
	os.Rename(run, run+"2")
	os.Symlink(run+"2", run)
	if _, err := Dial(); err != ErrNotOurs {
		t.Errorf("link: %v", err)
	}
}

func TestOtherUser(t *testing.T) {
	t.Setenv("YGG_HOME", t.TempDir())
	l := listen(t)
	real := peerUID
	defer func() { peerUID = real }()
	client, err := Dial() // checked before the stub, so only the server sees a stranger
	if err != nil {
		t.Fatal(err)
	}
	peerUID = func(*net.UnixConn) (int, error) { return os.Getuid() + 1, nil }
	if _, err := Dial(); err != ErrNotOurs {
		t.Errorf("client accepted a stranger's daemon: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := l.Accept(); err == nil {
			t.Error("server accepted a stranger")
		}
	}()
	client.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := client.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("not closed: %v", err)
	}
	l.Close()
	<-done
}

func TestDialKeePassXC(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	if _, err := DialKeePassXC(""); err == nil {
		t.Fatal("connected to nothing")
	}
	for _, rel := range []string{"", "app/org.keepassxc.KeePassXC"} {
		os.MkdirAll(filepath.Join(dir, rel), 0o700)
		l, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, rel, keepassxcName), Net: "unix"})
		if err != nil {
			t.Skip(err) // the path of the temporary folder is too long
		}
		c, err := DialKeePassXC("")
		if err != nil {
			t.Fatal(rel, err)
		}
		c.Close()
		l.Close()
	}
}

// Under YGG_HOME, which tests use, only XDG_RUNTIME_DIR counts: the usual
// place holds the KeePassXC of whoever runs the test. Nothing is connected to
// here, only the addresses are looked at.
func TestTestsNeverReachTheRealKeePassXC(t *testing.T) {
	t.Setenv("YGG_HOME", "/throwaway")
	for _, runtime := range []string{"", "relative"} {
		t.Setenv("XDG_RUNTIME_DIR", runtime)
		for _, folder := range []string{"", "/var/folders/x"} {
			if got := keepassxcAddresses(folder); len(got) > 0 {
				t.Errorf("%q, %q: %q", runtime, folder, got)
			}
		}
	}
	t.Setenv("XDG_RUNTIME_DIR", "/throwaway/run")
	if got := keepassxcAddresses("/var/folders/x"); len(got) != 2 || !strings.HasPrefix(got[0], "/throwaway/run/") || !strings.HasPrefix(got[1], "/throwaway/run/") {
		t.Errorf("%q", got)
	}
	t.Setenv("YGG_HOME", "")
	t.Setenv("XDG_RUNTIME_DIR", "")
	if got := keepassxcAddresses(""); len(got) != 2 || !strings.HasPrefix(got[0], "/run/user/") {
		t.Errorf("%q", got)
	}
}

// serve says hi to everybody until the listener fails.
func serve(l net.Listener) (over chan struct{}) {
	over = make(chan struct{})
	go func() {
		defer close(over)
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			WriteLine(c, []byte("hi"))
			c.Close()
		}
	}()
	return over
}

func answers() bool {
	c, err := Dial()
	if err != nil {
		return false
	}
	defer c.Close()
	got, _ := ReadLine(bufio.NewReader(c))
	return string(got) == "hi"
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for range 200 {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error(what)
}

// xdg sets up a home without YGG_HOME, which would decide everything.
func xdg(t *testing.T) (state, runtime string) {
	state, runtime = t.TempDir(), t.TempDir()
	t.Setenv("YGG_HOME", "")
	t.Setenv("XDG_STATE_HOME", state)
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	return state, runtime
}

func TestOtherVariables(t *testing.T) {
	_, run := xdg(t)
	for name, c := range map[string][2]string{"daemon of the desktop": {run, ""}, "daemon of cron": {"", run}, "two folders": {run, t.TempDir()}} {
		t.Setenv("XDG_RUNTIME_DIR", c[0])
		l, err := Listen()
		if err != nil {
			t.Skip(err)
		}
		over := serve(l)
		t.Setenv("XDG_RUNTIME_DIR", c[1])
		if !answers() {
			t.Error(name + " was not found")
		}
		if _, err := Listen(); err != ErrInUse {
			t.Error(name, err)
		}
		l.Close()
		<-over
		if answers() {
			t.Error("still there")
		}
	}
}

func TestSocketDisappears(t *testing.T) {
	defer func(d time.Duration) { checkTime = d }(checkTime)
	checkTime = 20 * time.Millisecond
	state, run := xdg(t)
	l, err := Listen()
	if err != nil {
		t.Skip(err)
	}
	over := serve(l)
	os.RemoveAll(filepath.Join(run, "yggdrasil"))
	eventually(t, "no new socket", answers)
	os.Remove(filepath.Join(run, "yggdrasil", "ygg.sock"))
	os.WriteFile(filepath.Join(run, "yggdrasil", "ygg.sock"), nil, 0o600)
	eventually(t, "no socket in place of another file", answers)
	// As at logout: the folder is gone and cannot be made again.
	os.RemoveAll(run)
	os.WriteFile(run, nil, 0o600)
	eventually(t, "no socket in the state folder", answers)

	// Without its lock file it has to go.
	lock := filepath.Join(state, "yggdrasil", "daemon.lock")
	os.Rename(lock, lock+".old")
	os.WriteFile(lock, nil, 0o600) // as another daemon would
	select {
	case <-over:
	case <-time.After(5 * time.Second):
		t.Error("goes on without the lock")
	}
	l.Close()
}

func TestCloseLeavesTheSocketOfAnother(t *testing.T) {
	home := t.TempDir()
	t.Setenv("YGG_HOME", home)
	l := listen(t)
	sock := filepath.Join(home, "run", "ygg.sock")
	os.Remove(sock)
	os.WriteFile(sock, []byte("another"), 0o600)
	l.Close()
	if _, err := os.Stat(sock); err != nil {
		t.Error(err)
	}
}
