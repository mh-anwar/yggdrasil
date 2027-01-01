package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/proto"
)

// Stop and admission share a lock. Rotating the directory also invalidates
// a client that was suspended for the entire stop/allow interval.
type agentAccess struct {
	sync.Mutex
	running map[context.Context]context.CancelFunc
}

func accessPath() string   { return filepath.Join(paths.State(), "agent-access") }
func profilesPath() string { return filepath.Join(paths.State(), "agentsurf-profiles") }

func generation() (string, error) {
	if paths.State() == "" {
		return "", proto.NewError(proto.Internal)
	}
	b, err := os.ReadFile(accessPath())
	if errors.Is(err, os.ErrNotExist) {
		return "initial", nil
	}
	if err == nil && string(b) == "stop" {
		return "", nil
	}
	if _, e := hex.DecodeString(string(b)); err != nil || len(b) != 32 || e != nil {
		return "", proto.NewError(proto.Internal)
	}
	return string(b), nil
}

func (s *server) setAccess(mode string) (proto.AgentState, error) {
	a := &s.access
	a.Lock()
	defer a.Unlock()
	var state proto.AgentState
	gen, err := generation()
	if err != nil {
		return state, err
	}
	state.Stopped = gen == ""
	switch mode {
	case "tether_on", "tether_off":
		if err := paths.SetTether(mode == "tether_on"); err != nil {
			return state, proto.NewError(proto.Internal)
		}
		if mode == "tether_off" {
			s.mu.Lock()
			if s.phone != nil {
				s.phone.cancel()
			}
			s.mu.Unlock()
		}
	case "stop":
		if err := paths.WriteFile(accessPath(), []byte("stop")); err != nil {
			return state, proto.NewError(proto.Internal)
		}
		state.Stopped = true
		for _, cancel := range a.running {
			cancel()
		}
		s.mu.Lock()
		clear(s.paused)
		s.mu.Unlock()
		if os.RemoveAll(profilesPath()) != nil {
			return state, proto.NewError(proto.Internal)
		}
	case "allow":
		if state.Stopped {
			var nonce [16]byte
			rand.Read(nonce[:])
			if os.RemoveAll(profilesPath()) != nil || paths.WriteFile(accessPath(), []byte(hex.EncodeToString(nonce[:]))) != nil {
				return state, proto.NewError(proto.Internal)
			}
			state.Stopped = false
		}
	}
	return state, nil
}

func (s *server) admit(parent context.Context) (context.Context, func(), error) {
	a := &s.access
	a.Lock()
	defer a.Unlock()
	gen, err := generation()
	if err != nil {
		return nil, nil, err
	}
	if gen == "" {
		return nil, nil, proto.NewError(proto.DeniedByRule)
	}
	ctx, cancel := context.WithCancel(parent)
	if a.running == nil {
		a.running = make(map[context.Context]context.CancelFunc)
	}
	key := ctx
	a.running[key] = cancel
	return ctx, func() { cancel(); a.Lock(); delete(a.running, key); a.Unlock() }, nil
}
