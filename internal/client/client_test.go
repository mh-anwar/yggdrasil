//go:build unix

package client

import (
	"bufio"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/daemon"
	"github.com/mh-anwar/yggdrasil/internal/ipc"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

// The test program is also the daemon that it starts.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "daemon" {
		// Beside its home, since it gets no variables of the test.
		env := strings.Join(os.Environ(), "\n")
		// Other contenders can still be starting when the winning daemon
		// answers. Publish the environment only once its contents are complete.
		name := filepath.Join(os.Getenv("YGG_HOME")+".pids", strconv.Itoa(os.Getpid()))
		tmp := name + ".pending"
		if os.WriteFile(tmp, []byte(env), 0o600) != nil || os.Rename(tmp, name) != nil {
			os.Exit(2)
		}
		if err := daemon.Run(context.Background(), "0.1.0"); err != nil {
			os.Exit(3)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func home(t *testing.T) string {
	dir := t.TempDir()
	t.Setenv("YGG_HOME", dir)
	t.Setenv("XDG_RUNTIME_DIR", dir) // no KeePassXC there
	return dir
}

func fails(t *testing.T, err error, code string) {
	t.Helper()
	if !errors.Is(err, proto.NewError(code)) {
		t.Errorf("got %v, want %s", err, code)
	}
}

// waitGone waits until no daemon holds the lock.
func waitGone(t *testing.T) {
	t.Helper()
	for range 200 {
		if l, err := ipc.Listen(); err == nil {
			l.Close()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the daemon is still there")
}

func TestRealDaemon(t *testing.T) {
	dir := home(t)
	pids := dir + ".pids"
	os.Mkdir(pids, 0o700)
	defer os.RemoveAll(pids)
	t.Setenv("SOME_API_KEY", "test-value-0123456789")
	_, err := Dial(t.Context(), Options{Role: proto.RoleUser, NoStart: true})
	fails(t, err, proto.DaemonUnavailable)
	if es, _ := os.ReadDir(pids); len(es) > 0 {
		t.Fatal("NoStart started one")
	}

	// Many start it at once. All reach the same one.
	var wg sync.WaitGroup
	var mu sync.Mutex
	seen := map[int]bool{}
	for range 8 {
		wg.Go(func() {
			c, err := Dial(t.Context(), Options{Role: proto.RoleUser, Version: "0.1.0"})
			if err != nil {
				t.Error(err)
				return
			}
			defer c.Close()
			st, err := c.Status(t.Context())
			if err != nil || len(st.Providers) != 1 || st.Providers[0] != (proto.ProviderState{Name: "keepassxc", State: "not_running"}) {
				t.Error(st, err)
			}
			mu.Lock()
			defer mu.Unlock()
			seen[st.PID] = true
		})
	}
	wg.Wait()
	if len(seen) != 1 {
		t.Fatalf("daemons %v", seen)
	}
	var pid int
	for pid = range seen {
	}
	if sid, _, _ := syscall.Syscall(syscall.SYS_GETSID, uintptr(pid), 0, 0); int(sid) != pid {
		t.Error("the daemon is not detached")
	}
	es, _ := os.ReadDir(pids)
	for _, e := range es {
		if strings.HasSuffix(e.Name(), ".pending") {
			continue
		}
		other, _ := strconv.Atoi(e.Name())
		if b, _ := os.ReadFile(filepath.Join(pids, e.Name())); len(b) == 0 || strings.Contains(string(b), "SOME_API_KEY") {
			t.Error("missing or unsafe daemon environment")
		}
		for i := 0; other != pid && syscall.Kill(other, 0) == nil; i++ {
			if i > 100 {
				t.Fatal("a second daemon stayed")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	t.Logf("%d were started", len(es))

	a, err := Dial(t.Context(), Options{Role: proto.RoleAgent, Agent: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.SignIn(t.Context(), proto.SignIn{URL: "https://github.com"})
	fails(t, err, proto.NoBrowser)
	_, err = a.Secrets(t.Context(), proto.SecretsRequest{Program: "/usr/bin/x", Secrets: map[string]proto.SecretRef{"A": {URL: "github.com"}}})
	fails(t, err, proto.VaultNotRunning)
	fails(t, a.Stop(t.Context()), proto.NotAllowed)

	raw, err := DialRaw(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ipc.WriteLine(raw, []byte(`{"type":"hello","protocol":9}`))
	if l, _ := ipc.ReadLine(bufio.NewReader(raw)); !strings.Contains(string(l), "version_mismatch") {
		t.Errorf("%s", l)
	}
	raw.Close()

	u, err := Dial(t.Context(), Options{Role: proto.RoleUser, NoStart: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := u.Stop(t.Context()); err != nil {
		t.Error(err)
	}
	waitGone(t)
	_, err = a.SignIn(t.Context(), proto.SignIn{URL: "https://github.com"})
	fails(t, err, proto.DaemonUnavailable)
	a.Close()
	u.Close()

	// It wrote only what it should.
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() != "daemon.lock" && d.Name() != "history.jsonl" {
			t.Errorf("found %s", path)
		}
		return nil
	})
}

// fake serves connections with f until the test ends.
func fake(t *testing.T, f func(in *bufio.Reader, say func(string))) {
	home(t)
	l, err := ipc.Listen()
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			wg.Go(func() {
				defer c.Close()
				f(bufio.NewReader(c), func(s string) { ipc.WriteLine(c, []byte(s)) })
			})
		}
	})
	t.Cleanup(func() { l.Close(); wg.Wait() })
}

const welcome = `{"type":"welcome","protocol":1,"version":"0.1.0"}`

func TestCalls(t *testing.T) {
	cancels := make(chan string, 10)
	fake(t, func(in *bufio.Reader, say func(string)) {
		ipc.ReadLine(in)
		say(welcome)
		held := ""
		for {
			l, err := ipc.ReadLine(in)
			if err != nil {
				return
			}
			f, _ := proto.Decode(l)
			switch m := f.Message.(type) {
			case proto.Pair: // answered last
				held = f.ID
			case proto.StatusRequest:
				say(`{"type":"something_new","x":1}`)
				say(`{"type":"result","id":"` + f.ID + `","result":{"pid":7}}`)
				say(`{"type":"result","id":"` + held + `","result":{}}`)
			case proto.Cancel:
				cancels <- f.ID
				say(`{"type":"error","id":"` + f.ID + `","code":"cancelled","message":"The request was cancelled."}`)
			case proto.SecretsRequest:
				say(`{"type":"result","id":"` + f.ID + `","result":{"values":{"A":"test-1"}}}`)
			case proto.Unlock:
				if string(m.Secret.Reveal()) == "bye" {
					return
				}
			}
		}
	})
	c, err := Dial(t.Context(), Options{Role: proto.RoleUser})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	paired := make(chan error)
	go func() { paired <- c.Pair(t.Context(), "keepassxc") }()
	time.Sleep(50 * time.Millisecond)
	if st, err := c.Status(t.Context()); err != nil || st.PID != 7 {
		t.Error(st, err)
	}
	if err := <-paired; err != nil {
		t.Error(err)
	}
	ask := func(names ...string) error {
		r := proto.SecretsRequest{Program: "/usr/bin/x", Secrets: map[string]proto.SecretRef{}}
		for _, n := range names {
			r.Secrets[n] = proto.SecretRef{URL: "x"}
		}
		_, err := c.Secrets(t.Context(), r)
		return err
	}
	if err := ask("A"); err != nil {
		t.Error(err)
	}
	fails(t, ask("A", "B"), proto.Internal) // a command must not run with one missing

	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	_, err = c.SignIn(ctx, proto.SignIn{URL: "x"})
	fails(t, err, proto.Cancelled)
	if len(cancels) != 1 {
		t.Error("no cancel was sent")
	}
	_, err = c.SignIn(ctx, proto.SignIn{URL: "x"})
	fails(t, err, proto.Cancelled)

	fails(t, c.Unlock(t.Context(), "x", vault.NewSecret([]byte("bye"))), proto.DaemonUnavailable)
	fails(t, c.Pair(t.Context(), "x"), proto.DaemonUnavailable)
}

func TestDialAnswers(t *testing.T) {
	n := 0
	var mu sync.Mutex
	fake(t, func(in *bufio.Reader, say func(string)) {
		l, _ := ipc.ReadLine(in)
		if strings.Contains(string(l), "agent") {
			say(`{"type":"error","code":"version_mismatch","message":"x"}`)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if n++; n > 2 { // the first two times it is just ending
			say(welcome)
		}
	})
	_, err := Dial(t.Context(), Options{Role: proto.RoleAgent, Agent: "a"})
	fails(t, err, proto.VersionMismatch)
	// The daemon started in between finds the lock taken and ends.
	c, err := Dial(t.Context(), Options{Role: proto.RoleUser})
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}

func TestNotOurs(t *testing.T) {
	dir := home(t)
	os.Mkdir(filepath.Join(dir, "run"), 0o755)
	os.Chmod(filepath.Join(dir, "run"), 0o755)
	was := time.Now()
	_, err := Dial(t.Context(), Options{Role: proto.RoleUser})
	fails(t, err, proto.DaemonUnavailable)
	if time.Since(was) > time.Second {
		t.Error("tried on")
	}
}
