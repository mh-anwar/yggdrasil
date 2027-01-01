package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/program"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/run"
	"github.com/mh-anwar/yggdrasil/internal/site"
)

const (
	defaultTimeout = 120
	maxTimeout     = 1800
	maxOutput      = 200000 // bytes of each stream
)

// strict refuses unknown fields, so that a misspelled one is noticed.
func strict(b json.RawMessage, v any) bool {
	if len(b) == 0 {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil
}

func (s *Server) signIn(ctx context.Context, args json.RawMessage) (any, bool) {
	var q proto.SignIn
	if !strict(args, &q) || q.URL == "" {
		return badRequest("sign_in needs url, the address the tab shows. See the tool's input schema.")
	}
	d, err := s.Dial(ctx)
	if err != nil {
		return fail(err)
	}
	defer d.Close()
	r, err := d.SignIn(ctx, q)
	if err != nil {
		return fail(err)
	}
	return r, false
}

type runArgs struct {
	Argv    []string                   `json:"argv"`
	Secrets map[string]proto.SecretRef `json:"secrets"`
	Cwd     string                     `json:"cwd"`
	Stdin   string                     `json:"stdin"`
	Timeout *int                       `json:"timeout_seconds"`
}

type runResult struct {
	Status    string `json:"status"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	Truncated bool   `json:"truncated"`
}

func (s *Server) runWithSecrets(ctx context.Context, args json.RawMessage) (any, bool) {
	var q runArgs
	if !strict(args, &q) || len(q.Argv) == 0 || q.Argv[0] == "" {
		return badRequest("run_with_secrets needs argv, a list that starts with the program, and secrets. See the tool's input schema.")
	}
	if !proto.ValidSecretRefs(q.Secrets) {
		return badRequest("Use 1 to 16 environment variable names, each with a site URL. Check the name and field limits in the tool schema.")
	}
	timeout := defaultTimeout
	if q.Timeout != nil {
		timeout = *q.Timeout
	}
	if timeout < 1 || timeout > maxTimeout {
		return badRequest("timeout_seconds must be between 1 and 1800.")
	}
	for _, r := range q.Secrets {
		if page, err := site.Named(r.URL); err == nil && !page.Known() || err == site.ErrInvalid {
			return badRequest("url must be the site the key belongs to, such as github.com.")
		}
	}
	var stdout, stderr capped
	path, err := program.Resolve(q.Argv[0], q.Cwd)
	if err != nil { // before anybody is asked for a key
		r, _ := run.NotStarted(err, &stderr)
		return runResult{Status: "exited", ExitCode: &r.ExitCode, Stderr: stderr.text()}, false
	}
	d, err := s.Dial(ctx)
	if err != nil {
		return fail(err)
	}
	defer d.Close()
	secrets, err := d.Secrets(ctx, proto.SecretsRequest{Program: path, Inline: program.Inline(path), Replaceable: program.Replaceable(path), Secrets: q.Secrets})
	if err != nil {
		return fail(err)
	}
	defer func() {
		for _, v := range secrets {
			v.Wipe()
		}
	}()
	r, err := run.Run(ctx, run.Spec{
		Program: path, Argv: q.Argv, Dir: q.Cwd, Stdin: io.Reader(strings.NewReader(q.Stdin)),
		Secrets: secrets, Timeout: time.Duration(timeout) * time.Second,
	}, &stdout, &stderr)
	if err != nil {
		var e *proto.Error
		if errors.As(err, &e) {
			return fail(e)
		}
		return badRequest("The command could not be started: check that the program in argv and the folder in cwd exist.")
	}
	out := runResult{Status: "exited", ExitCode: &r.ExitCode, Stdout: stdout.text(), Stderr: stderr.text(), Truncated: stdout.cut || stderr.cut}
	if r.TimedOut {
		out.Status, out.ExitCode = "timed_out", nil
	}
	return out, r.TimedOut
}

// capped keeps the first maxOutput bytes and takes the rest without an error,
// so that the command does not block.
type capped struct {
	b   []byte
	cut bool
}

func (c *capped) Write(p []byte) (int, error) {
	n := min(len(p), maxOutput-len(c.b))
	c.b = append(c.b, p[:n]...)
	c.cut = c.cut || n < len(p)
	return len(p), nil
}

func (c *capped) text() string { return strings.ToValidUTF8(string(c.b), "\uFFFD") }
