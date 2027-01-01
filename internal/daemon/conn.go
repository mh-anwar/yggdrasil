package daemon

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/ipc"
	"github.com/mh-anwar/yggdrasil/internal/proto"
)

// conn is one connection. Its reader handles short messages itself and gives
// each request that can take time a goroutine.
type conn struct {
	s     *server
	rw    io.ReadWriteCloser
	out   *outbox
	hello proto.Hello
	token string // browsers: the first part of a choice
	// refusal is why this browser may not answer, or empty.
	refusal string

	ctx    context.Context // ends when the peer is gone
	cancel context.CancelFunc
	missed atomic.Int32 // pings without a pong

	mu       sync.Mutex
	requests map[string]context.CancelFunc
	waiting  map[string]chan proto.Message // browsers: who gets tabs, form, done
}

func newConn(s *server, rw io.ReadWriteCloser) *conn {
	c := &conn{s: s, rw: rw, requests: map[string]context.CancelFunc{}, waiting: map[string]chan proto.Message{}}
	c.out = newOutbox(rw)
	c.ctx, c.cancel = context.WithCancel(context.Background())
	return c
}

func (s *server) nextLocked(prefix string) string {
	s.seq++
	return prefix + strconv.Itoa(s.seq)
}

func (c *conn) send(id string, m proto.Message) {
	b, err := proto.Encode(id, m)
	if err != nil {
		// Nothing is dropped silently: a request gets an error instead, and
		// without a request the peer has to come back and ask anew.
		if b, err = proto.Encode(id, proto.NewError(proto.Internal)); err != nil || id == "" {
			c.rw.Close()
			return
		}
	}
	c.out.put(b)
}

func (c *conn) run() {
	var work sync.WaitGroup // of this connection
	defer func() {
		c.cancel() // sign-ins in this browser and requests of this client end
		c.s.browserGone(c)
		work.Wait()
		c.out.finish()
		<-c.out.done
	}()
	defer func() {
		if recover() != nil {
			c.send("", proto.NewError(proto.Internal))
		}
	}()

	r := bufio.NewReader(c.rw)
	late := time.AfterFunc(helloTime, func() { c.rw.Close() })
	ok := c.greet(r)
	late.Stop()
	if !ok {
		return
	}
	switch c.hello.Role {
	case proto.RoleBrowser:
		work.Go(c.ping)
		c.s.browserCame(c)
	case proto.RoleSurface: // not among the browsers: it sees no questions, and others not its tabs
		work.Go(c.ping)
		c.s.nameToken(c)
	}
	for {
		f, err := c.read(r)
		if err != nil {
			if !errors.Is(err, proto.NewError(proto.BadRequest)) {
				return
			}
			c.send(f.ID, proto.NewError(proto.BadRequest))
			c.deliver(f.ID, proto.NewError(proto.BadRequest)) // a sign-in must not wait for it
			continue
		}
		c.handle(f, &work)
	}
}

// read returns an error that is not bad_request if the connection is over.
func (c *conn) read(r *bufio.Reader) (proto.Frame, error) {
	line, err := ipc.ReadLine(r)
	var f proto.Frame
	if err == nil {
		f, err = proto.Decode(line)
		clear(line) // it may have held a secret
	}
	if err == proto.ErrMalformed {
		c.send("", proto.NewError(proto.BadRequest))
	}
	return f, err
}

func (c *conn) greet(r *bufio.Reader) bool {
	f, err := c.read(r)
	if err != nil && !errors.Is(err, proto.NewError(proto.BadRequest)) {
		return false
	}
	h, ok := f.Message.(proto.Hello)
	switch {
	case !ok:
		c.send(f.ID, proto.NewError(proto.BadRequest))
		return false
	case h.Protocol != proto.Protocol:
		c.send("", proto.NewError(proto.VersionMismatch))
		return false
	}
	c.hello = h
	w := proto.Welcome{Protocol: proto.Protocol, Version: c.s.version}
	if h.Role == proto.RoleBrowser {
		c.refusal = c.s.refusal(c.rw)
		may := c.refusal == ""
		w.MayAnswer, w.Reason = &may, c.refusal
	}
	c.send("", w)
	return true
}

func (c *conn) handle(f proto.Frame, work *sync.WaitGroup) {
	if !proto.Allowed(c.hello.Role, f.Type) {
		c.send(f.ID, proto.NewError(proto.NotAllowed))
		return
	}
	switch f.Type {
	case "answer", "sign_ins", "put_rule", "delete_rule":
		if c.refusal != "" {
			c.send(f.ID, proto.NewError(c.refusal))
			return
		}
	}
	if c.hello.Role == proto.RoleUser {
		a, turns := f.Message.(proto.Auto)
		if (f.Type == "answer" || f.Type == "check_code" || f.Type == "sign_ins" || turns && a.On) && !c.s.byHand(c.rw, f.Type == "answer") {
			c.send(f.ID, proto.NewError(proto.NotByHand))
			return
		}
	}
	s := c.s
	agent := c.hello.Agent
	switch m := f.Message.(type) {
	case proto.Cancel:
		c.mu.Lock()
		cancel := c.requests[f.ID]
		c.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	case proto.AgentAccess:
		if (m.Mode == "allow" || m.Mode == "tether_on" || m.Mode == "tether_off") && !s.byHand(c.rw, false) {
			c.send(f.ID, proto.NewError(proto.NotByHand))
			return
		}
		c.request(work, f.ID, func(context.Context) (any, error) { return s.setAccess(m.Mode) })
	case proto.SurfaceAction:
		c.request(work, f.ID, func(ctx context.Context) (any, error) { return s.surfaceAction(ctx, c, m) })
	case proto.SurfaceAccess:
		c.request(work, f.ID, func(ctx context.Context) (any, error) { return s.surfaceAccess(c, m) })
	case proto.SignIn:
		c.request(work, f.ID, func(ctx context.Context) (any, error) {
			if m.ReportWait && c.hello.Role == proto.RoleSurface {
				ctx = context.WithValue(ctx, waitReporter{}, func(ms int64) { c.send(f.ID, proto.OwnerWait{MS: ms}) })
			}
			return s.signIn(ctx, c, m)
		})
	case proto.SecretsRequest:
		c.request(work, f.ID, func(ctx context.Context) (any, error) { return s.secrets(ctx, agent, m) })
	case proto.OpenWindow:
		c.request(work, f.ID, func(context.Context) (any, error) {
			if !s.window.Show() {
				return nil, proto.NewError(proto.Internal)
			}
			return nil, nil
		})
	case proto.StatusRequest:
		c.request(work, f.ID, func(ctx context.Context) (any, error) { return s.status(ctx), nil })
	case proto.Pair:
		c.request(work, f.ID, func(ctx context.Context) (any, error) { return nil, s.pair(ctx, m) })
	case proto.Unlock:
		c.request(work, f.ID, func(ctx context.Context) (any, error) { return nil, s.unlock(ctx, m) })
	case proto.AddCode:
		c.request(work, f.ID, func(ctx context.Context) (any, error) { return nil, s.addCode(ctx, m) })
	case proto.CheckCode:
		c.request(work, f.ID, func(ctx context.Context) (any, error) { return nil, s.checkCode(ctx, m) })
	case proto.SignIns:
		if c.hello.Role == proto.RoleBrowser {
			c.sendRules(f.ID, s.setSignIns(m.Mode, "browser"))
		} else if err := s.setSignIns(m.Mode, "terminal"); err != nil {
			c.send(f.ID, asError(err))
		} else {
			c.sendResult(f.ID, nil)
		}
	case proto.Auto:
		c.request(work, f.ID, func(ctx context.Context) (any, error) { return nil, s.setAuto(ctx, m) })
	case proto.Stop:
		s.window.File.Lock()
		c.sendResult(f.ID, nil)
		s.quit()

	case proto.Tabs, proto.Form, proto.Done:
		c.deliver(f.ID, f.Message)
	case proto.Pong:
		c.missed.Store(0)
	case proto.Answer:
		c.answer(f.ID, m)
	case proto.Questions:
		s.mu.Lock()
		a := s.questionsFor(m.Connections, m.Actions)
		s.mu.Unlock()
		c.sendResult(f.ID, a)
	case proto.GetRules:
		c.sendRules(f.ID, nil)
	case proto.PutRule:
		c.sendRules(f.ID, s.putRule(m.Rule))
	case proto.DeleteRule:
		c.sendRules(f.ID, s.deleteRule(m.Rule))
	}
}

func (c *conn) sendResult(id string, v any) {
	r, err := proto.NewResult(v)
	if err != nil {
		c.send(id, proto.NewError(proto.Internal))
		return
	}
	c.send(id, r)
	clear(r.Body) // it may have held a secret
}

// request runs f and sends its result, or its error, exactly once.
func (c *conn) request(work *sync.WaitGroup, id string, f func(context.Context) (any, error)) {
	ctx, cancel := context.WithCancel(c.ctx)
	c.mu.Lock()
	taken := c.requests[id] != nil
	if !taken {
		c.requests[id] = cancel
	}
	c.mu.Unlock()
	if taken {
		cancel()
		c.send(id, proto.NewError(proto.BadRequest))
		return
	}
	c.s.mu.Lock()
	closing := c.s.closing
	if !closing {
		c.s.requests.Add(1)
	}
	c.s.mu.Unlock()

	reply := func(v any, err error) {
		cancel()
		c.mu.Lock()
		delete(c.requests, id)
		c.mu.Unlock()
		if err != nil {
			c.send(id, asError(err))
			return
		}
		c.sendResult(id, v)
		if released, ok := v.(proto.SecretsResult); ok {
			for _, secret := range released.Values {
				secret.Wipe()
			}
		}
	}
	if closing {
		reply(nil, proto.NewError(proto.Cancelled))
		return
	}
	work.Go(func() {
		defer c.s.requests.Done()
		v, err := guard(func() (any, error) { return f(ctx) })
		reply(v, err)
	})
}

// guard turns a panic into an internal error.
func guard[T any](f func() (T, error)) (v T, err error) {
	defer func() {
		if recover() != nil {
			var zero T
			v, err = zero, proto.NewError(proto.Internal)
		}
	}()
	return f()
}

// asError makes sure that no foreign text gets out.
func asError(err error) *proto.Error {
	var e *proto.Error
	switch {
	case errors.As(err, &e):
		return e
	case errors.Is(err, context.Canceled):
		return proto.NewError(proto.Cancelled)
	}
	return proto.NewError(proto.Internal)
}

func (c *conn) cancelRequests() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, cancel := range c.requests {
		cancel()
	}
}

// expect registers for the messages with this id until forget is called.
func (c *conn) expect(id string) (_ <-chan proto.Message, forget func()) {
	ch := make(chan proto.Message, 16)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waiting[id] = ch
	return ch, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.waiting, id)
	}
}

func (c *conn) deliver(id string, m proto.Message) {
	c.mu.Lock()
	ch := c.waiting[id]
	c.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- m:
	default:
		c.rw.Close() // no honest extension sends that many
	}
}

func (c *conn) ping() {
	t := time.NewTicker(pingTime)
	defer t.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-t.C:
			if c.missed.Add(1) > 2 {
				c.rw.Close()
				return
			}
			c.send("", proto.Ping{})
		}
	}
}

func (s *server) nameToken(c *conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	taken := func() bool {
		for o := range s.open {
			if o != c && o.token == c.token {
				return true
			}
		}
		return false
	}
	for c.token == "" || taken() {
		c.token = strings.ToLower(rand.Text()[:4])
	}
}

func (s *server) browserCame(c *conn) {
	s.nameToken(c)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.browsers = append(s.browsers, c)
	c.send("", s.approvals())
}

func (s *server) browserGone(c *conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.Index(s.browsers, c)
	if i < 0 {
		return
	}
	s.browsers = slices.Delete(s.browsers, i, i+1)
}
