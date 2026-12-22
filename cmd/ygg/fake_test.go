//go:build linux

package main

import (
	"bufio"
	"bytes"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mh-anwar/yggdrasil/internal/ipc"
	"github.com/mh-anwar/yggdrasil/internal/proto"
)

var ygg string // the program under test

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "ygg-test-")
	if err != nil {
		panic(err)
	}
	ygg = filepath.Join(dir, "ygg")
	if out, err := exec.Command("go", "build", "-o", ygg, ".").CombinedOutput(); err != nil {
		os.RemoveAll(dir)
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// home is a throwaway home folder. Nothing in it reaches the real one.
func home(t *testing.T) string {
	dir, err := os.MkdirTemp("", "yh-") // short, since the path of a socket is limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	for k, v := range map[string]string{"HOME": dir, "YGG_HOME": filepath.Join(dir, "ygg"), "XDG_RUNTIME_DIR": dir,
		"XDG_CONFIG_HOME": "", "XDG_STATE_HOME": "", "CODEX_HOME": "", "CLAUDE_CONFIG_DIR": "", "PATH": "/usr/bin:/bin"} {
		t.Setenv(k, v)
	}
	return dir
}

// daemon is a fake one that answers with whatever the test says. A nil answer
// means the request stays open.
type daemon struct {
	mu     sync.Mutex
	hellos []proto.Hello
	got    []proto.Frame
}

func startDaemon(t *testing.T, answer func(h proto.Hello, f proto.Frame) proto.Message) *daemon {
	l, err := ipc.Listen()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	d := &daemon{}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go d.serve(c, answer)
		}
	}()
	return d
}

func (d *daemon) serve(c net.Conn, answer func(proto.Hello, proto.Frame) proto.Message) {
	defer c.Close()
	r := bufio.NewReader(c)
	send := func(id string, m proto.Message) {
		if b, err := proto.Encode(id, m); err == nil {
			ipc.WriteLine(c, b)
		} else {
			panic(err)
		}
	}
	var hello proto.Hello
	for {
		line, err := ipc.ReadLine(r)
		if err != nil {
			return
		}
		f, err := proto.Decode(line)
		if err != nil {
			send(f.ID, proto.NewError(proto.BadRequest))
			continue
		}
		d.mu.Lock()
		if h, ok := f.Message.(proto.Hello); ok {
			hello = h
			d.hellos = append(d.hellos, h)
			d.mu.Unlock()
			send("", proto.Welcome{Protocol: 1, Version: "0.1.0"})
			continue
		}
		d.got = append(d.got, f)
		d.mu.Unlock()
		if !proto.Allowed(hello.Role, f.Type) {
			send(f.ID, proto.NewError(proto.NotAllowed))
		} else if m := answer(hello, f); m != nil {
			send(f.ID, m)
		}
	}
}

func (d *daemon) requests() []proto.Frame {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]proto.Frame(nil), d.got...)
}

func (d *daemon) helloed() []proto.Hello {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]proto.Hello(nil), d.hellos...)
}

func result(v any) proto.Message {
	r, err := proto.NewResult(v)
	if err != nil {
		panic(err)
	}
	return r
}

type outcome struct {
	code        int
	out, errOut string
}

// do runs ygg without a terminal, as an agent's shell would.
func do(t *testing.T, stdin string, args ...string) outcome {
	t.Helper()
	cmd := exec.Command(ygg, args...)
	cmd.Dir = os.Getenv("HOME")
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	limit := time.AfterFunc(20*time.Second, func() { cmd.Process.Kill() })
	defer limit.Stop()
	cmd.Wait()
	return outcome{cmd.ProcessState.ExitCode(), out.String(), errOut.String()}
}

// person runs ygg in a terminal of its own.
type person struct {
	t    *testing.T
	cmd  *exec.Cmd
	pty  *os.File
	mu   sync.Mutex
	seen bytes.Buffer
	done chan struct{}
}

func atTerminal(t *testing.T, program string, args ...string) *person {
	t.Helper()
	pty, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skip("no pseudo terminals here: ", err)
	}
	n, err := unix.IoctlGetInt(int(pty.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.IoctlSetPointerInt(int(pty.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	tty, err := os.OpenFile("/dev/pts/"+strconv.Itoa(n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	p := &person{t: t, pty: pty, done: make(chan struct{})}
	p.cmd = exec.Command(program, args...)
	p.cmd.Dir = os.Getenv("HOME")
	p.cmd.Stdin, p.cmd.Stdout, p.cmd.Stderr = tty, tty, tty
	p.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	tty.Close()
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := pty.Read(b)
			p.mu.Lock()
			p.seen.Write(b[:n])
			p.mu.Unlock()
			if err != nil {
				close(p.done)
				return
			}
		}
	}()
	t.Cleanup(func() { p.cmd.Process.Kill(); pty.Close() })
	return p
}

func (p *person) screen() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seen.String()
}

func (p *person) waitFor(text string) {
	p.t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if strings.Contains(p.screen(), text) {
			return
		}
	}
	p.t.Fatalf("%q did not appear in:\n%s", text, p.screen())
}

func (p *person) types(s string) { p.pty.WriteString(s) }

func (p *person) end() int {
	p.t.Helper()
	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
		p.t.Fatalf("still running:\n%s", p.screen())
	}
	p.cmd.Wait()
	return p.cmd.ProcessState.ExitCode()
}
