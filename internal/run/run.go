// Package run runs a command with secrets in its environment.
package run

import (
	"context"
	"io"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

type Spec struct {
	Argv    []string
	Dir     string
	Stdin   io.Reader
	Secrets map[string]vault.Secret
	Timeout time.Duration
}

type Result struct {
	ExitCode int
	TimedOut bool
}

// Run writes the output to stdout and stderr already redacted.
func Run(ctx context.Context, s Spec, stdout, stderr io.Writer) (Result, error) {
	return Result{}, proto.NewError(proto.Internal)
}
