// Package child runs the command line programs of password managers: no
// shell, a small environment, input through a pipe, and their error text
// thrown away.
package child

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os/exec"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

// maxOutput is far more than a real vault holds.
const maxOutput = 64 << 20

// output collects what a program prints, up to maxOutput.
type output struct{ b bytes.Buffer } // not embedded: io.Copy would use its ReadFrom

var errTooMuch = errors.New("child: too much output")

func (o *output) Write(p []byte) (int, error) {
	if o.b.Len()+len(p) > maxOutput {
		return 0, errTooMuch
	}
	return o.b.Write(p)
}

// Run returns the output. env holds NAME=value pairs on top of the small
// environment. The error is vault.ErrNotRunning if the program is not there,
// the error of ctx, or vault.ErrRefused.
func Run(ctx context.Context, program string, args, env []string, stdin []byte) ([]byte, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = append(paths.Environment(), env...)
	cmd.WaitDelay = time.Second
	cmd.Stdin = bytes.NewReader(stdin)
	prepare(cmd)
	var printed output
	cmd.Stdout = &printed // the error text goes to the null device
	err := cmd.Run()
	cmd.Env = nil
	out := printed.b.Bytes()
	var exit *exec.ExitError
	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		// In the second case it went well, but left a process behind.
		return out, nil
	case ctx.Err() != nil:
		clear(out)
		return nil, ctx.Err()
	case !errors.As(err, &exit) && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound)):
		return nil, vault.ErrNotRunning
	}
	clear(out)
	return nil, vault.ErrRefused
}
