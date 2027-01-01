package kdbx

import (
	"context"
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
	p      *Provider
	ctx    context.Context
	cancel context.CancelFunc
	until  time.Time
	timer  *time.Timer
}

func (g *Grant) Name() string             { return "kdbx" }
func (g *Grant) Context() context.Context { return g.ctx }
func (g *Grant) State(context.Context) vault.State {
	if g == nil || g.ctx.Err() != nil || !g.until.IsZero() && !time.Now().Before(g.until) {
		return vault.Locked
	}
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
		if g.timer != nil {
			g.timer.Stop()
		}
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
func (p *Provider) enable(mode Access) {
	if mode == Off {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	g := &Grant{p: p, ctx: ctx, cancel: cancel}
	p.grant = g
	if mode == TwelveHours {
		g.until = time.Now().Add(12 * time.Hour)
		g.timer = time.AfterFunc(12*time.Hour, func() {
			g.cancel()
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.grant == g {
				p.grant = nil
				if !p.view {
					p.lock()
				}
			}
		})
	}
}
