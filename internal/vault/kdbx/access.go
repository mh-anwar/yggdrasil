package kdbx

import (
	"context"
	"crypto/rand"
	"sync"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/vault"
)

type Access string

const (
	Off         Access = "off"
	TwelveHours Access = "12h"
	UntilLock   Access = "lock"
)

// Grant pins a request to one unlock. A paused sign-in cannot carry consent
// across lock, expiry, or a switch to another file with the same entry IDs.
type Grant struct {
	id      string
	p       *Provider
	ctx     context.Context
	cancel  context.CancelFunc
	until   time.Time
	clockMu sync.Mutex
	now     func() time.Time
	last    time.Time
}

// ID distinguishes successive grants even for the same file after a restart.
func (g *Grant) ID() string {
	if g == nil {
		return ""
	}
	return g.id
}
func (g *Grant) Name() string             { return "kdbx" }
func (g *Grant) Context() context.Context { return g.ctx }
func (g *Grant) State(context.Context) vault.State {
	if g == nil || g.ctx.Err() != nil {
		return vault.Locked
	}
	if g.until.IsZero() {
		return vault.Ready
	}
	// Linux monotonic time pauses during suspend. Compare wall readings
	// under one lock so concurrent callers cannot look like a rollback.
	g.clockMu.Lock()
	defer g.clockMu.Unlock()
	now := g.now().Round(0)
	if now.Before(g.last) || !now.Before(g.until) || g.ctx.Err() != nil {
		g.cancel()
		return vault.Locked
	}
	g.last = now
	return vault.Ready
}
func (g *Grant) Label() string {
	if g.State(context.Background()) != vault.Ready {
		return "off"
	}
	if g.until.IsZero() {
		return "until you lock the file"
	}
	return "until " + g.until.Local().Format("Mon 15:04 MST")
}

// Deliver serializes the last check and the handoff with explicit revocation.
func (g *Grant) Deliver(send func()) bool {
	g.p.mu.Lock()
	defer g.p.mu.Unlock()
	if g.p.grant != g || g.State(context.Background()) != vault.Ready {
		return false
	}
	send()
	return true
}

func (p *Provider) Agents() *Grant {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.grant.State(context.Background()) != vault.Ready {
		return nil
	}
	return p.grant
}
func (p *Provider) WindowOpen() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.view
}
func (p *Provider) Hide() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.view = false
	p.undo = nil
	if p.grant.State(context.Background()) != vault.Ready {
		p.lock()
	}
}
func (p *Provider) Lock() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lock()
}
func (p *Provider) lock() {
	if g := p.grant; g != nil {
		g.cancel()
		p.grant = nil
	}
	if p.db != nil {
		clear(p.db.Credentials.Passphrase)
	}
	p.db = nil
	p.data = nil
	p.undo = nil
	p.view = false
	p.path = ""
}
func (p *Provider) enable(mode Access, now func() time.Time) {
	if mode == Off {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	g := &Grant{id: rand.Text(), p: p, ctx: ctx, cancel: cancel}
	p.grant = g
	if mode == TwelveHours {
		g.now = now
		g.last = now().Round(0)
		g.until = g.last.Add(12 * time.Hour)
		// Retain the original elapsed-time cap even if the clock is adjusted.
		go g.watch(time.NewTimer(12 * time.Hour))
	}
}

func (g *Grant) watch(limit *time.Timer) {
	defer limit.Stop()
	check := time.NewTicker(10 * time.Second)
	defer check.Stop()
	for {
		select {
		case <-g.ctx.Done():
		case <-limit.C:
			g.cancel()
		case <-check.C:
			if g.State(context.Background()) == vault.Ready {
				continue
			}
		}
		p := g.p
		p.mu.Lock()
		if p.grant == g {
			p.grant = nil
			if !p.view {
				p.lock()
			}
		}
		p.mu.Unlock()
		return
	}
}
