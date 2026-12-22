// Package run runs a command with secrets in its environment and removes them
// from its output.
package run

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/harden"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/redact"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

type Spec struct {
	Program string // the file to start, from program.Resolve; the one the user was asked about
	Argv    []string
	Dir     string    // empty: the current one
	Stdin   io.Reader // nil: nothing. A terminal is handed to the command.
	Secrets map[string]vault.Secret
	Timeout time.Duration // 0: none
}

type Result struct {
	ExitCode int // 128 + n after signal n; 126 or 127 if it could not be started
	TimedOut bool
}

// leftBehind is how long processes the command left running may still write.
const leftBehind = time.Second

// NotStarted is the result of a command that cannot be started, also when
// program.Resolve says so. As in a shell it is no error: a line on stderr and
// the exit code tell.
func NotStarted(why error, stderr io.Writer) (Result, error) {
	code, text := 126, "cannot be used"
	if errors.Is(why, exec.ErrNotFound) || errors.Is(why, fs.ErrNotExist) {
		code, text = 127, "was not found"
	}
	_, err := fmt.Fprintf(stderr, "yggdrasil: the command or its folder %s\n", text)
	return Result{ExitCode: code}, err
}

// Run writes the output to stdout and stderr already redacted. The command
// gets the caller's environment and the secrets, and its own process group,
// which is killed when the time is over or ctx ends; the latter gives a
// cancelled error.
func Run(ctx context.Context, s Spec, stdout, stderr io.Writer) (Result, error) {
	if len(s.Argv) == 0 || !filepath.IsAbs(s.Program) {
		return Result{}, proto.NewError(proto.BadRequest)
	}
	env := os.Environ()
	secrets := make([]vault.Secret, 0, len(s.Secrets))
	for name, v := range s.Secrets {
		if redact.TooShort(v) {
			return Result{}, proto.NewError(proto.SecretTooShort)
		}
		secrets = append(secrets, v)
		env = append(env, name+"="+string(v.Reveal())) // the last one of a name counts
	}
	if ctx.Err() != nil {
		return Result{}, proto.NewError(proto.Cancelled)
	}

	limited, stop := context.WithCancel(ctx)
	if s.Timeout > 0 {
		limited, stop = context.WithTimeout(ctx, s.Timeout)
	}
	defer stop()

	out, errOut := redact.NewWriter(stdout, secrets...), redact.NewWriter(stderr, secrets...)
	cmd := exec.CommandContext(limited, s.Program, s.Argv[1:]...)
	cmd.Dir, cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = s.Dir, env, s.Stdin, out, errOut
	cmd.WaitDelay = leftBehind
	group := newGroup(cmd)
	cmd.Cancel = func() error { group.kill(); return cmd.Process.Kill() }

	err := harden.Start(cmd.Start)
	if err == nil {
		group.started()
		err = cmd.Wait()
		group.release()
	} else {
		group.failed()
	}
	if err != nil && cmd.Process == nil && limited.Err() == nil {
		out.Close()
		errOut.Close()
		return NotStarted(err, stderr)
	}
	closeErr := errors.Join(out.Close(), errOut.Close())

	if cmd.ProcessState == nil || !cmd.ProcessState.Success() {
		if ctx.Err() != nil {
			return Result{}, proto.NewError(proto.Cancelled)
		}
		if limited.Err() != nil {
			return Result{TimedOut: true}, nil
		}
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) && !errors.Is(err, exec.ErrWaitDelay) {
		closeErr = errors.Join(err, closeErr)
	}
	return Result{ExitCode: exitCode(cmd.ProcessState)}, closeErr
}
