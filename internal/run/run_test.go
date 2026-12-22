//go:build unix

package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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

	"github.com/mh-anwar/yggdrasil/internal/program"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/redact"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

func sh(script string) Spec {
	return Spec{Argv: []string{"sh", "-c", script}, Secrets: map[string]vault.Secret{"KEY": vault.NewSecret([]byte("test-hunter2"))}}
}

// start is Run as our callers use it.
func start(ctx context.Context, s Spec, stdout, stderr io.Writer) (Result, error) {
	var err error
	if s.Program, err = program.Resolve(s.Argv[0], s.Dir); err != nil {
		return NotStarted(err, stderr)
	}
	return Run(ctx, s, stdout, stderr)
}

func do(t *testing.T, s Spec) (Result, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	r, err := start(t.Context(), s, &out, &errOut)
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
	if _, err := start(t.Context(), s, &out, &out); !errors.Is(err, proto.NewError(proto.SecretTooShort)) || out.Len() > 0 {
		t.Error(err, out.String())
	}
	if _, err := Run(t.Context(), Spec{}, &out, &out); err == nil {
		t.Error("no command")
	}
	if _, err := Run(t.Context(), Spec{Program: "sh", Argv: []string{"sh"}}, &out, &out); err == nil {
		t.Error("a name without its path")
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
	_, err := start(ctx, sh("sleep 60 & echo $! > "+file+"; wait"), &out, &out)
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

// TestHelper is run by the tests below on a terminal of its own.
func TestHelper(t *testing.T) {
	script := os.Getenv("YGG_TEST_SCRIPT")
	if script == "" {
		t.Skip("only for the tests below")
	}
	s := sh(script)
	if script == "noexec" {
		s.Argv = []string{os.Getenv("YGG_TEST_NOEXEC")}
	}
	s.Stdin = os.Stdin
	r, err := start(t.Context(), s, os.Stdout, os.Stderr)
	fmt.Printf("ended %d %v\n", r.ExitCode, err)
	b := make([]byte, 10)
	n, err := os.Stdin.Read(b)
	fmt.Printf("we got %s %v\n", strings.TrimSpace(string(b[:n])), err)
}

// terminal runs a command on a new terminal and types what is given, each
// after the text that has to appear first.
func terminal(t *testing.T, command string, env []string, dialog ...string) string {
	t.Helper()
	if _, err := exec.LookPath("script"); err != nil || runtime.GOOS != "linux" {
		t.Skip("needs script from util-linux")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "script", "-qec", command, "/dev/null")
	cmd.Env = append(append(os.Environ(), "SHELL=/bin/bash", "ME="+os.Args[0]+" -test.run=TestHelper", "BASH_SILENCE_DEPRECATION_WARNING=1"), env...)
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	seen, from := "", 0
	b := make([]byte, 4096)
	for i := 0; i < len(dialog); i += 2 {
		for !strings.Contains(seen[from:], dialog[i]) {
			n, err := out.Read(b)
			if seen += string(b[:n]); err != nil {
				t.Fatalf("waiting for %q: %v\n%q", dialog[i], err, seen)
			}
		}
		from += strings.Index(seen[from:], dialog[i]) + len(dialog[i])
		time.Sleep(300 * time.Millisecond)
		io.WriteString(in, dialog[i+1])
	}
	rest, _ := io.ReadAll(out)
	cmd.Wait()
	return seen + string(rest)
}

// On a terminal the command must be able to read it, and we after it. The
// prompt has to show before anything is typed.
func TestTerminal(t *testing.T) {
	out := terminal(t, "$ME", []string{`YGG_TEST_SCRIPT=printf "Name: "; read x; echo command got $x`},
		"Name: ", "one\n", "ended 0", "two\n")
	if !strings.Contains(out, "command got one") || !strings.Contains(out, "we got two") {
		t.Errorf("%q", out)
	}
}

func TestTerminalComesBackIfNothingRuns(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "bad")
	os.WriteFile(bad, []byte("\x7fELF nonsense"), 0o700)
	out := terminal(t, "$ME", []string{"YGG_TEST_SCRIPT=noexec", "YGG_TEST_NOEXEC=" + bad}, "ended 126", "two\n")
	if !strings.Contains(out, "we got two") {
		t.Errorf("%q", out)
	}
}

func TestCtrlZ(t *testing.T) {
	const script = `YGG_TEST_SCRIPT=echo rea''dy; read x; echo command got $x`
	out := terminal(t, "bash --norc -i", []string{script},
		"$ ", "$ME\n", "ready", "\x1a", "Stopped", "echo sh''ell\n", "shell", "fg\n", "$ME", "hello\n", "command got hello", "x\n",
		"we got x", "exit\n")
	if !strings.Contains(out, "ended 0 <nil>") {
		t.Errorf("%q", out)
	}
	// Begun in the background, it stops when it wants to read.
	terminal(t, "bash --norc -i", []string{script},
		"$ ", "$ME &\n", "ready", "\n", "$ ", "sleep 2; jobs\n", "Stopped", "fg\n", "$ME", "hello\n", "command got hello", "x\n",
		"we got x", "exit\n")
}

// The file that was found and asked about is the one that runs, whatever its
// name means by then.
func TestRunsTheProgramThatWasResolved(t *testing.T) {
	bin, work := t.TempDir(), t.TempDir()
	os.WriteFile(bin+"/tool", []byte("#!/bin/sh\necho right\n"), 0o700)
	os.WriteFile(work+"/tool", []byte("#!/bin/sh\necho wrong\n"), 0o700)
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	s := Spec{Argv: []string{"tool"}, Dir: work}
	s.Program, _ = program.Resolve("tool", work)
	t.Setenv("PATH", work+":/usr/bin:/bin")
	var out bytes.Buffer
	if _, err := Run(t.Context(), s, &out, &out); err != nil || out.String() != "right\n" {
		t.Error(out.String(), err)
	}
}
