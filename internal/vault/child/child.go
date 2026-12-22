// Package child runs the command line programs of password managers: no
// shell, a small environment, input through a pipe, and their error text
// thrown away.
package child

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/vault"
)

// kept are the variables a child gets from our own environment.
var kept = []string{
	"HOME", "PATH", "USER", "LANG", "LANGUAGE", "TMPDIR", "TMP", "TEMP", "XDG_CONFIG_HOME",
	"OP_CONFIG_DIR", "BITWARDENCLI_APPDATA_DIR",
	// Windows programs do not start without these.
	"SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT", "USERNAME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH",
	"APPDATA", "LOCALAPPDATA", "PROGRAMDATA",
}

func environment(extra []string) []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		name = strings.ToUpper(name)
		for _, k := range kept {
			if name == k || strings.HasPrefix(name, "LC_") {
				env = append(env, kv)
				break
			}
		}
	}
	return append(env, extra...)
}

// Run returns the output. env holds NAME=value pairs on top of the small
// environment. The error is vault.ErrNotRunning if the program is not there,
// the error of ctx, or vault.ErrRefused.
func Run(ctx context.Context, program string, args, env []string, stdin []byte) ([]byte, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = environment(env)
	cmd.WaitDelay = time.Second
	cmd.Stdin = bytes.NewReader(stdin)
	prepare(cmd)
	out, err := cmd.Output()
	cmd.Env = nil
	var exit *exec.ExitError
	switch {
	case err == nil:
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
