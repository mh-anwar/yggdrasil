//go:build unix

package run

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/redact"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

func sh(script string) Spec {
	return Spec{Argv: []string{"sh", "-c", script}, Secrets: map[string]vault.Secret{"KEY": vault.NewSecret([]byte("test-hunter2"))}}
}

func do(t *testing.T, s Spec) (Result, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	r, err := Run(t.Context(), s, &out, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	return r, out.String(), errOut.String()
}

func TestRedactedOutputAndCode(t *testing.T) {
	t.Setenv("KEY", "from the caller")
	t.Setenv("OTHER", "kept")
	r, out, errOut := do(t, sh(`echo "a $KEY $OTHER"; printf %s "$KEY" | base64 >&2; exit 7`))
	if r != (Result{ExitCode: 7}) || out != "a "+redact.Mark+" kept\n" || !strings.HasPrefix(errOut, redact.Mark) {
		t.Errorf("%v %q %q", r, out, errOut)
	}
}

func TestDirAndStdin(t *testing.T) {
	s := sh("pwd; cat")
	s.Dir, s.Stdin = t.TempDir(), strings.NewReader("in $KEY")
	if _, out, _ := do(t, s); out != s.Dir+"\nin $KEY" {
		t.Errorf("%q", out)
	}
}

func TestRefuses(t *testing.T) {
	s := sh("echo ran")
	s.Secrets["PIN"] = vault.NewSecret([]byte("123"))
	var out bytes.Buffer
	if _, err := Run(t.Context(), s, &out, &out); !errors.Is(err, proto.NewError(proto.SecretTooShort)) || out.Len() > 0 {
		t.Error(err, out.String())
	}
	if _, err := Run(t.Context(), Spec{}, &out, &out); err == nil {
		t.Error("no command")
	}
}

func TestNotStarted(t *testing.T) {
	r, _, errOut := do(t, Spec{Argv: []string{"no-such-command-here"}})
	if r.ExitCode != 127 || !strings.Contains(errOut, "not found") {
		t.Error(r, errOut)
	}
	r, _, _ = do(t, Spec{Argv: []string{t.TempDir()}})
	if r.ExitCode != 126 {
		t.Error(r)
	}
	r, _, _ = do(t, sh("kill -9 $$"))
	if r.ExitCode != 137 {
		t.Error(r)
	}
}

// gone waits for the process whose id the command wrote to the file.
func gone(t *testing.T, file string) {
	t.Helper()
	b, _ := os.ReadFile(file)
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		if st, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil && strings.Contains(string(st), ") Z ") {
			return // dead, waiting for its new parent
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("a child survived")
}

func TestTimeoutKillsTheGroup(t *testing.T) {
	file := filepath.Join(t.TempDir(), "pid")
	s := sh("sleep 60 & echo $! > " + file + "; echo $KEY; wait")
	s.Timeout = 500 * time.Millisecond
	start := time.Now()
	r, out, _ := do(t, s)
	if !r.TimedOut || out != redact.Mark+"\n" || time.Since(start) > 5*time.Second {
		t.Error(r, out, time.Since(start))
	}
	gone(t, file)
}

func TestCancelKillsTheGroup(t *testing.T) {
	file := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(500*time.Millisecond, cancel)
	var out bytes.Buffer
	_, err := Run(ctx, sh("sleep 60 & echo $! > "+file+"; wait"), &out, &out)
	if !errors.Is(err, proto.NewError(proto.Cancelled)) {
		t.Error(err)
	}
	gone(t, file)
}

func TestLeftBehindDoesNotBlock(t *testing.T) {
	start := time.Now()
	r, out, _ := do(t, sh("sleep 20 & echo $KEY"))
	if r != (Result{}) || out != redact.Mark+"\n" || time.Since(start) > 10*time.Second {
		t.Error(r, out, time.Since(start))
	}
}

// On a terminal the command must be able to read it, and we after it.
func TestTerminal(t *testing.T) {
	if os.Getenv("YGG_TEST_TERMINAL") != "" {
		s := sh("read x; echo command got $x")
		s.Stdin = os.Stdin
		Run(t.Context(), s, os.Stdout, os.Stderr)
		b := make([]byte, 10)
		n, err := os.Stdin.Read(b)
		os.Stdout.WriteString("we got " + strings.TrimSpace(string(b[:n])) + "\n")
		if err != nil {
			t.Error(err)
		}
		return
	}
	if _, err := exec.LookPath("script"); err != nil || runtime.GOOS != "linux" {
		t.Skip("needs script from util-linux")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "script", "-qec", os.Args[0]+" -test.run=TestTerminal", "/dev/null")
	cmd.Env = append(os.Environ(), "YGG_TEST_TERMINAL=1", "SHELL=/bin/sh")
	in, _ := cmd.StdinPipe()
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	io.WriteString(in, "one\n")
	time.Sleep(time.Second)
	io.WriteString(in, "two\n")
	cmd.Wait()
	if !strings.Contains(out.String(), "command got one") || !strings.Contains(out.String(), "we got two") {
		t.Errorf("%q", out.String())
	}
}
