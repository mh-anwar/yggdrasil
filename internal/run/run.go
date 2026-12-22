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
	"time"

	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/redact"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

type Spec struct {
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

// Run writes the output to stdout and stderr already redacted. The command
// gets the caller's environment and the secrets, and its own process group,
// which is killed when the time is over or ctx ends; the latter gives a
// cancelled error. A command that cannot be started is no error: as in a
// shell, a line on stderr and the exit code tell.
func Run(ctx context.Context, s Spec, stdout, stderr io.Writer) (Result, error) {
	if len(s.Argv) == 0 || s.Argv[0] == "" {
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
	cmd := exec.CommandContext(limited, s.Argv[0], s.Argv[1:]...)
	cmd.Dir, cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = s.Dir, env, s.Stdin, out, errOut
	cmd.WaitDelay = leftBehind
	group := newGroup(cmd)
	cmd.Cancel = func() error { group.kill(); return cmd.Process.Kill() }

	err := cmd.Start()
	if err == nil {
		group.started()
		err = cmd.Wait()
		group.release()
	} else {
		group.failed()
	}
	if err != nil && cmd.Process == nil && limited.Err() == nil {
		code, why := 126, "cannot be used"
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			code, why = 127, "was not found"
		}
		out.Close()
		errOut.Close()
		_, err := fmt.Fprintf(stderr, "yggdrasil: the command or its folder %s\n", why)
		return Result{ExitCode: code}, err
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
