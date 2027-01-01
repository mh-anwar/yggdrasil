// Package client talks to the daemon and starts it if needed.
package client

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strconv"
	"sync"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/ipc"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

const (
	startTime  = 5 * time.Second // for the daemon to come up
	retryTime  = 50 * time.Millisecond
	cancelTime = 5 * time.Second // for the daemon to clear a page; it gives up after 3 s
)

// Options is what goes into hello. Agent is set for role agent only.
type Options struct {
	Role, Agent, Version string
	// NoStart makes a missing daemon a daemon_unavailable error.
	NoStart bool
}

// Client is one connection. Its methods may be called at the same time from
// several goroutines. They return *proto.Error for an error message. When ctx
// is cancelled they send cancel and still wait for the reply, since a page may
// have to be cleared first. After the daemon has gone every call returns
// daemon_unavailable; the caller can Dial again.
type Client struct {
	rw   io.ReadWriteCloser
	done chan struct{} // the reader has ended

	writing sync.Mutex

	mu      sync.Mutex
	seq     int
	waiting map[string]chan proto.Message // nil once the reader has ended
}

func unavailable() error { return proto.NewError(proto.DaemonUnavailable) }

// Dial starts the daemon if needed and allowed, and sends hello.
func Dial(ctx context.Context, o Options) (*Client, error) {
	hello, err := proto.Encode("", proto.Hello{Protocol: proto.Protocol, Role: o.Role, Agent: o.Agent, Version: o.Version})
	if err != nil {
		return nil, proto.NewError(proto.BadRequest)
	}
	var c *Client
	err = dial(ctx, !o.NoStart, func(rw io.ReadWriteCloser) error {
		c, err = greet(ctx, rw, hello)
		return err
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// DialRaw is for the native host: connected, daemon started, no hello sent.
func DialRaw(ctx context.Context) (io.ReadWriteCloser, error) {
	var out io.ReadWriteCloser
	err := dial(ctx, true, func(rw io.ReadWriteCloser) error { out = rw; return nil })
	return out, err
}

// dial connects and calls use, again and again if the daemon is just coming
// or going. An answer of the daemon ends it.
func dial(ctx context.Context, start bool, use func(io.ReadWriteCloser) error) error {
	late := time.NewTimer(startTime)
	defer late.Stop()
	for started := false; ; {
		rw, err := ipc.Dial()
		if err == nil {
			if err = use(rw); err == nil {
				return nil
			}
			rw.Close()
			var e *proto.Error
			if errors.As(err, &e) {
				return e
			}
		}
		if ctx.Err() != nil {
			return proto.NewError(proto.Cancelled)
		}
		if !start || errors.Is(err, ipc.ErrNotOurs) {
			return unavailable()
		}
		if !started {
			started = true
			if startDaemon() != nil {
				return unavailable()
			}
		}
		select {
		case <-time.After(retryTime):
		case <-late.C:
			return unavailable()
		case <-ctx.Done():
			return proto.NewError(proto.Cancelled)
		}
	}
}

func greet(ctx context.Context, rw io.ReadWriteCloser, hello []byte) (*Client, error) {
	// A daemon that accepts but does not answer must not hold us up.
	ctx, stop := context.WithTimeout(ctx, startTime)
	defer stop()
	unwatch := context.AfterFunc(ctx, func() { rw.Close() })
	defer unwatch()
	if err := ipc.WriteLine(rw, hello); err != nil {
		return nil, err
	}
	r := bufio.NewReader(rw)
	line, err := ipc.ReadLine(r)
	if err != nil {
		return nil, err
	}
	f, err := proto.Decode(line)
	if err != nil {
		return nil, err
	}
	switch m := f.Message.(type) {
	case *proto.Error:
		return nil, m
	case proto.Welcome:
		c := &Client{rw: rw, done: make(chan struct{}), waiting: map[string]chan proto.Message{}}
		go c.read(r)
		return c, nil
	}
	return nil, proto.NewError(proto.Internal)
}

func (c *Client) read(r *bufio.Reader) {
	defer func() {
		c.rw.Close()
		c.mu.Lock()
		c.waiting = nil
		c.mu.Unlock()
		close(c.done)
	}()
	for {
		line, err := ipc.ReadLine(r)
		if err != nil {
			return
		}
		f, err := proto.Decode(line)
		clear(line) // it may have held a secret
		if err != nil {
			if f.ID == "" {
				continue // a type we do not know
			}
			f.Message = proto.NewError(proto.Internal)
		}
		switch f.Message.(type) {
		case proto.Result, *proto.Error:
			c.mu.Lock()
			ch := c.waiting[f.ID]
			delete(c.waiting, f.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- f.Message
			}
		}
	}
}

func (c *Client) send(id string, m proto.Message) error {
	b, err := proto.Encode(id, m)
	if err != nil {
		return proto.NewError(proto.BadRequest)
	}
	defer clear(b)
	c.writing.Lock()
	defer c.writing.Unlock()
	if ipc.WriteLine(c.rw, b) != nil {
		return unavailable()
	}
	return nil
}

// call sends a request and decodes the result into v, unless v is nil.
func (c *Client) call(ctx context.Context, m proto.Message, v any) error {
	c.mu.Lock()
	c.seq++
	id := strconv.Itoa(c.seq)
	c.mu.Unlock()
	return c.callAs(ctx, id, m, v)
}

func (c *Client) callAs(ctx context.Context, id string, m proto.Message, v any) error {
	if ctx.Err() != nil {
		return proto.NewError(proto.Cancelled)
	}
	ch := make(chan proto.Message, 1)
	c.mu.Lock()
	if c.waiting == nil {
		c.mu.Unlock()
		return unavailable()
	}
	c.waiting[id] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.waiting, id)
		c.mu.Unlock()
	}()
	if err := c.send(id, m); err != nil {
		return err
	}
	cancelled := ctx.Done()
	var late <-chan time.Time
	for {
		select {
		case m := <-ch:
			return reply(m, v)
		case <-c.done:
			select { // the reply may have been the last message
			case m := <-ch:
				return reply(m, v)
			default:
				return unavailable()
			}
		case <-cancelled:
			cancelled, late = nil, time.After(cancelTime)
			if err := c.send(id, proto.Cancel{}); err != nil {
				return err
			}
		case <-late:
			return proto.NewError(proto.Cancelled)
		}
	}
}

func reply(m proto.Message, v any) error {
	switch m := m.(type) {
	case *proto.Error:
		return m
	case proto.Result:
		defer clear(m.Body)
		if v == nil {
			return nil
		}
		return m.Into(v)
	}
	return proto.NewError(proto.Internal)
}

func (c *Client) SignIn(ctx context.Context, r proto.SignIn) (out proto.SignInResult, err error) {
	err = c.call(ctx, r, &out)
	return out, err
}

func (c *Client) Secrets(ctx context.Context, r proto.SecretsRequest) (map[string]vault.Secret, error) {
	var out proto.SecretsResult
	err := c.call(ctx, r, &out)
	if err != nil {
		return nil, err
	}
	for name := range r.Secrets {
		if len(out.Values[name].Reveal()) == 0 {
			return nil, proto.NewError(proto.Internal)
		}
	}
	return out.Values, nil
}

func (c *Client) Status(ctx context.Context) (out proto.Status, err error) {
	err = c.call(ctx, proto.StatusRequest{}, &out)
	return out, err
}

// Questions returns the open questions.
func (c *Client) Questions(ctx context.Context) ([]proto.Approval, error) {
	var out proto.Approvals
	err := c.call(ctx, proto.Questions{Connections: true, Actions: true}, &out)
	return out.Items, err
}

// Answer answers a question. ruleError is the code of why its rule could not be
// saved, although the answer counts this once.
func (c *Client) Answer(ctx context.Context, question string, m proto.Answer) (ruleError string, err error) {
	var out proto.AnswerResult
	err = c.callAs(ctx, question, m, &out) // the ids of questions are no numbers
	return out.RuleError, err
}

func (c *Client) Pair(ctx context.Context, provider string) error {
	return c.call(ctx, proto.Pair{Provider: provider}, nil)
}

func (c *Client) Unlock(ctx context.Context, provider string, secret vault.Secret) error {
	return c.call(ctx, proto.Unlock{Provider: provider, Secret: secret}, nil)
}

func (c *Client) AddCode(ctx context.Context, r proto.AddCode) error { return c.call(ctx, r, nil) }

func (c *Client) CheckCode(ctx context.Context, r proto.CheckCode) error { return c.call(ctx, r, nil) }

// Auto turns the automatic check on, with the claude program at this path, or
// off if it is empty.
func (c *Client) Auto(ctx context.Context, command string) error {
	return c.call(ctx, proto.Auto{On: command != "", Command: command}, nil)
}

func (c *Client) SignIns(ctx context.Context, mode string) error {
	return c.call(ctx, proto.SignIns{Mode: mode}, nil)
}

// Stop ends the daemon.
func (c *Client) Stop(ctx context.Context) error { return c.call(ctx, proto.Stop{}, nil) }

// Close ends the connection. The daemon cancels what is still running.
func (c *Client) Close() error {
	err := c.rw.Close()
	<-c.done
	return err
}

func (c *Client) OpenWindow(ctx context.Context) error { return c.call(ctx, proto.OpenWindow{}, nil) }

// AgentAccess is the user control shared by the CLI and desktop.
func (c *Client) AgentAccess(ctx context.Context, mode string) (out proto.AgentState, err error) {
	err = c.call(ctx, proto.AgentAccess{Mode: mode}, &out)
	return
}
