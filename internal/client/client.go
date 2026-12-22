// Package client talks to the daemon and starts it if needed.
package client

import (
	"context"
	"io"

	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

// Options is what goes into hello. Agent is set for role agent only.
type Options struct {
	Role, Agent, Version string
	// NoStart makes a missing daemon a daemon_unavailable error.
	NoStart bool
}

// Client is one connection. Its methods may be called at the same time from
// several goroutines. They return *proto.Error for an error message, and
// cancelling ctx sends cancel.
type Client struct{}

var errTODO = proto.NewError(proto.Internal) // nothing here is written yet

// Dial starts the daemon if needed and allowed, and sends hello.
func Dial(ctx context.Context, o Options) (*Client, error) { return nil, errTODO }

func (c *Client) SignIn(ctx context.Context, r proto.SignIn) (proto.SignInResult, error) {
	return proto.SignInResult{}, errTODO
}

func (c *Client) Secrets(ctx context.Context, r proto.SecretsRequest) (map[string]vault.Secret, error) {
	return nil, errTODO
}

func (c *Client) Status(ctx context.Context) (proto.Status, error) { return proto.Status{}, errTODO }

func (c *Client) Pair(ctx context.Context, provider string) error { return errTODO }

func (c *Client) Unlock(ctx context.Context, provider string, secret vault.Secret) error {
	return errTODO
}

func (c *Client) AddCode(ctx context.Context, r proto.AddCode) error { return errTODO }

func (c *Client) Stop(ctx context.Context) error { return errTODO }

func (c *Client) Close() error { return errTODO }

// DialRaw is for the native host: connected, daemon started, no hello sent.
func DialRaw(ctx context.Context) (io.ReadWriteCloser, error) { return nil, errTODO }
