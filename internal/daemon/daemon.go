// Package daemon holds the rules, the providers, running sign-ins and open
// questions of one user. docs/ARCHITECTURE.md sections 1 to 3 and 6.
package daemon

import (
	"context"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/ipc"
	"github.com/mh-anwar/yggdrasil/internal/judge"
	"github.com/mh-anwar/yggdrasil/internal/notify"
	"github.com/mh-anwar/yggdrasil/internal/program"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/remote"
	"github.com/mh-anwar/yggdrasil/internal/vault"
	"github.com/mh-anwar/yggdrasil/internal/window"
)

// The limits of testdata/protocol/limits.json that the daemon keeps.
const (
	helloTime    = 5 * time.Second
	findTime     = 5 * time.Second
	endTime      = 3 * time.Second
	vaultTime    = 30 * time.Second
	askTime      = 120 * time.Second
	signInTime   = 120 * time.Second
	resumeTime   = 15 * time.Minute
	pingTime     = 20 * time.Second
	idleTime     = 5 * time.Minute
	codeMinLeft  = 5 * time.Second
	maxQuestions = 20
	maxOfOne     = 5 // questions of one agent

	pairTime  = 10 * time.Minute // the user looks for the dialog
	flushTime = 5 * time.Second
)

type server struct {
	access      agentAccess
	pairing     atomic.Bool
	window      window.Window
	privateOnly bool // sign in only in tabs the extension confirms are private
	version     string
	providers   []vault.Provider
	quit        func()
	// refusal says why a browser may not answer questions and change rules:
	// "", remote_controlled or terminal_only.
	refusal func(io.ReadWriteCloser) string
	// byHand reports whether the user typed this ygg into a terminal window.
	byHand func(rw io.ReadWriteCloser, far bool) bool
	// replaceable checks the program and its parent folders.
	replaceable func(string) bool
	// tell shows a notification until its context ends.
	tell func(ctx context.Context, title, text string)
	auto auto

	conns    sync.WaitGroup
	requests sync.WaitGroup // Add only while mu is held and closing is false

	mu          sync.Mutex
	closing     bool
	open        map[*conn]bool
	browsers    []*conn // in the order they came
	busy        map[tabKey]bool
	paused      map[tabKey]paused
	questions   []*question
	phone       *phoneWait
	requestCode func(context.Context, phoneRequest) phoneReply
	seq         int
	idle        *time.Timer

	rulesMu   sync.Mutex
	rulesSeen bool
	rulesFile []byte // as last read or written
}

func newServer(version string, providers []vault.Provider, terminal bool, quit func()) *server {
	s := &server{
		requestCode: requestPhoneCode, version: version, providers: providers, quit: quit, refusal: refusal(terminal), byHand: byHand,
		tell:        func(ctx context.Context, title, text string) { tell(ctx, title, text, terminal) },
		replaceable: program.Replaceable,
		auto:        auto{one: make(chan struct{}, 1), ready: judge.Ready, ask: judge.Ask},
		open:        map[*conn]bool{}, busy: map[tabKey]bool{}, paused: map[tabKey]paused{},
	}
	s.window.Controls = desktop{s, terminal}
	s.idle = time.AfterFunc(idleTime, s.idled)
	s.rules() // from here on, changes of the file are noticed
	return s
}

func refusal(terminal bool) func(io.ReadWriteCloser) string {
	return func(rw io.ReadWriteCloser) string {
		if terminal {
			return proto.TerminalOnly
		}
		if pid, err := ipc.PeerPID(rw); err != nil || !remote.MayAnswer(pid) {
			return proto.RemoteControlled
		}
		return ""
	}
}

func byHand(rw io.ReadWriteCloser, far bool) bool {
	pid, err := ipc.PeerPID(rw)
	return err == nil && remote.ByHand(pid, far)
}

func tell(ctx context.Context, title, text string, terminal bool) {
	if exe, err := os.Executable(); err == nil {
		notify.Question(ctx, title, text, strings.TrimSuffix(exe, " (deleted)"), terminal)
	}
}

// Run serves until ctx ends, a stop message arrives or nobody needs it. It
// returns ipc.ErrInUse if another daemon runs already.
func Run(ctx context.Context, version string) error {
	l, err := ipc.Listen()
	if err != nil {
		return err
	}
	ctx, quit := context.WithCancel(ctx)
	defer quit()
	providers, policy := configured()
	s := newServer(version, providers, policy.terminal, quit)
	s.privateOnly = policy.privateOnly
	defer context.AfterFunc(ctx, func() { l.Close() })()
	for {
		c, err := l.Accept()
		if err != nil {
			s.shutdown()
			l.Close()
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		s.serve(c)
	}
}

// serve takes a connection over. It returns at once.
func (s *server) serve(rw io.ReadWriteCloser) {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		rw.Close()
		return
	}
	c := newConn(s, rw)
	s.open[c] = true
	s.idle.Stop()
	s.conns.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.conns.Done()
		c.run()
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.open, c)
		for k := range s.paused {
			if k.browser == c {
				delete(s.paused, k)
			}
		}
		if len(s.open) == 0 && !s.closing {
			s.idle.Reset(idleTime)
		}
	}()
}

func (s *server) idled() {
	if s.window.Visible.Load() || s.window.File.Agents() != nil {
		s.mu.Lock()
		if !s.closing {
			s.idle.Reset(idleTime)
		}
		s.mu.Unlock()
		return
	}
	if s.auto.on() {
		return // ending would turn it off
	}
	for _, p := range s.providers {
		if u, ok := p.(vault.Unlocker); ok && u.HoldsKey() {
			return // ending would lock it; the next connection sets the timer again
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.open) == 0 {
		s.quit()
	}
}

// shutdown ends all requests, which clears pages that are being filled, and
// then all connections.
func (s *server) shutdown() {
	s.window.File.Lock()
	s.mu.Lock()
	s.closing = true
	s.idle.Stop()
	var conns []*conn
	for c := range s.open {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	for _, c := range conns {
		c.cancelRequests()
	}
	s.requests.Wait()
	for _, c := range conns {
		c.out.finish()
	}
	s.conns.Wait()
}

func (s *server) next(prefix string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nextLocked(prefix)
}
