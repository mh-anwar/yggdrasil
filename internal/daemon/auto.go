package daemon

import (
	"context"
	"encoding/json"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/history"
	"github.com/mh-anwar/yggdrasil/internal/judge"
	"github.com/mh-anwar/yggdrasil/internal/program"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/rules"
	"github.com/mh-anwar/yggdrasil/internal/site"
)

// The automatic check: docs/ARCHITECTURE.md section 6.1. It is on only while
// this process lives, and nothing on disk says so. So there is no file with
// which another program could turn it on.

const (
	autoHour  = 10 // yeses in an hour, for all agents together
	autoNew   = 3  // of these, on sites where the user has not said yes before
	autoTrust = 90 * 24 * time.Hour
)

type auto struct {
	ready func(ctx context.Context, command string) bool
	ask   func(ctx context.Context, command string, f judge.Facts) (judge.Verdict, error)

	one chan struct{} // one check at a time, so that the limits hold

	mu      sync.Mutex
	command string // empty while it is off
	turn    int    // counts how often it was turned on or off
	given   []given
}

type given struct {
	at  time.Time
	new bool
}

func (a *auto) state() (command string, turn int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.command, a.turn
}

func (a *auto) on() bool { c, _ := a.state(); return c != "" }

func (a *auto) set(command string) (changed bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	changed = a.command != command
	a.command = command
	a.turn++
	return changed
}

// setAuto turns the check on or off. Before it is on, one made-up question
// shows that it works.
func (s *server) setAuto(ctx context.Context, m proto.Auto) error {
	return s.setAutoFrom(ctx, m, "terminal")
}
func (s *server) setAutoFrom(ctx context.Context, m proto.Auto, via string) error {
	if !m.On {
		s.rulesMu.Lock()
		defer s.rulesMu.Unlock()
		if s.auto.set("") {
			history.Append(history.Entry{Use: "auto", Outcome: "off", Via: via})
		}
		return nil
	}
	if !filepath.IsAbs(m.Command) || !program.Readable(m.Command) {
		return proto.NewError(proto.BadRequest)
	}
	_, turn := s.auto.state()
	if !s.auto.ready(ctx, m.Command) {
		return proto.NewError(proto.NoJudge)
	}
	if _, err := s.auto.ask(ctx, m.Command, judge.Facts{Agent: "example", Site: "forum.example.com", Domain: "example.com", Window: ownWindow}); err != nil {
		return proto.NewError(proto.NoJudge)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.rulesMu.Lock()
	defer s.rulesMu.Unlock()
	if _, now := s.auto.state(); now != turn { // turned off meanwhile
		return proto.NewError(proto.Cancelled)
	}
	if err := s.browserDefault("ask", via); err != nil {
		return err
	}
	if history.Append(history.Entry{Use: "auto", Outcome: "on", Via: via}) != nil {
		return proto.NewError(proto.Internal) // not without a record
	}
	s.auto.set(m.Command)
	return nil
}

const (
	ownWindow    = "the user's own browser"
	remoteWindow = "a browser that a tool of the agent controls"
	otherWindow  = "a browser of its own that the named program runs"
)

// check decides whether a sign-in that the default would ask about may go on
// without a question. If not, why says so to the user. Both are empty if the
// check is off.
func (s *server) check(ctx context.Context, b *conn, agent string, way rules.Way, page site.Site, es []entry, account string) (yes bool, why string) {
	if !s.auto.on() {
		return false, ""
	}
	late := time.NewTimer(judge.Time)
	defer late.Stop()
	select {
	case s.auto.one <- struct{}{}:
		defer func() { <-s.auto.one }()
	case <-late.C:
		return false, "Another check was still running."
	case <-ctx.Done():
		return false, ""
	}
	command, turn := s.auto.state()
	if command == "" || ctx.Err() != nil {
		return false, ""
	}
	host := page.Host()
	switch {
	case s.mustAsk(agent, host, way):
		return false, "One of your rules says to ask."
	case len(es) != 1:
		return false, "Several accounts fit, so the choice is yours."
	case !plainHost(host):
		return false, "This address is unusual, so it is left to you."
	}
	controlled := way.Through == "" && b.refusal == proto.RemoteControlled
	past, err := lookBack(agent, way.Through, controlled, page, es[0])
	fresh := past.yesHere == 0
	recent, recentNew := s.auto.recent()
	switch {
	case err != nil:
		return false, "The history could not be read."
	case past.yesHere+past.yesElsewhere == 0:
		return false, "You have not said yes to this agent before."
	case past.no:
		return false, "Your last answer for this site was no."
	case past.rejected:
		return false, "The site did not accept the last sign-in."
	case recent >= autoHour || fresh && recentNew >= autoNew:
		return false, "Many sign-ins were allowed automatically within an hour."
	}
	if account != "" && fresh {
		// The agent has picked one, and the user never has.
		if all, err := s.find(ctx, page, ""); err != nil || len(all) != 1 {
			return false, "Several accounts fit, so the choice is yours."
		}
	}
	f := judge.Facts{Agent: agent, Through: way.Through, Site: host, Domain: page.Domain(), Window: ownWindow,
		YesHere: past.yesHere, YesElsewhere: past.yesElsewhere, LastHour: recent}
	switch {
	case way.Through != "":
		f.Window = otherWindow
	case controlled:
		f.Window = remoteWindow
	}
	if !fresh {
		days := int(time.Since(past.last) / (24 * time.Hour))
		f.DaysSinceYes = &days
	}
	v, err := s.auto.ask(ctx, command, f)
	if err != nil {
		return false, "Claude gave no usable answer."
	}
	if !v.Allow {
		return false, "Claude: " + v.Reason
	}
	// The user may have changed their mind while it was thinking.
	if ctx.Err() != nil || s.mustAsk(agent, host, way) || !s.auto.count(turn, fresh) {
		return false, "The settings changed meanwhile."
	}
	return true, "Claude: " + v.Reason
}

// mustAsk reports whether the user's own rules, and not just the default, keep
// this for them. It is also true if they cannot be read.
func (s *server) mustAsk(agent, host string, way rules.Way) bool {
	set, err := s.rules()
	return err != nil || set.DecideFor(agent, rules.SignIn, host, way) == rules.Never || set.AsksFor(agent, host, "", way)
}

func (a *auto) recent() (all, fresh int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, g := range a.given {
		if time.Since(g.at) < time.Hour {
			all++
			if g.new {
				fresh++
			}
		}
	}
	return all, fresh
}

// count notes one yes, unless the check was turned off or on since.
func (a *auto) count(turn int, fresh bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.command == "" || a.turn != turn {
		return false
	}
	if len(a.given) >= autoHour { // older ones no longer matter
		a.given = append([]given{}, a.given[len(a.given)-autoHour+1:]...)
	}
	a.given = append(a.given, given{time.Now(), fresh})
	return true
}

// plainHost refuses what could be a message to the model, or not the site it
// looks like. This computer and bare numbers are refused too, since any
// program can show pages there.
func plainHost(host string) bool {
	labels := strings.Split(host, ".")
	if _, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil || len(labels) < 2 || len(labels) > 5 || len(host) > 60 || strings.HasSuffix(host, ".localhost") {
		return false
	}
	for _, l := range labels {
		if len(l) > 24 || strings.Count(l, "-") > 2 || strings.HasPrefix(l, "xn--") {
			return false
		}
	}
	return true
}

type past struct {
	yesHere, yesElsewhere int
	last                  time.Time // yes here
	no, rejected          bool      // the latest word on this site
}

// lookBack reads what the user has answered to this agent, coming the same way.
// Only an explicit yes counts, never one of the model. A no, and a password the
// site did not take, count for the whole site and whichever way they came, until
// the user says yes to this very host.
func lookBack(agent, through string, controlled bool, page site.Site, e entry) (p past, err error) {
	host, account, name := page.Host(), e.label(), clip(e.Name)
	err = history.Read(func(line []byte) bool {
		var h history.Entry
		if json.Unmarshal(line, &h) != nil || h.Use != rules.SignIn || h.Agent != agent || h.Outcome == "started" {
			return true
		}
		if there, err := site.Named(h.Site); h.Site == host || err == nil && there.Same(page) {
			if h.Answer == "yes" && h.Site == host {
				p.no, p.rejected = false, false
			}
			switch {
			case h.Answer == "no", h.Outcome == proto.DeniedByRule:
				p.no = true
			case h.Outcome == "failed" && (h.Reason == "rejected" || h.Reason == "code_rejected"):
				p.rejected = true
			}
		}
		same := h.Browser == through
		if through == "" {
			same = !proto.ValidSurface(h.Browser) && h.Controlled == controlled
		}
		at, err := time.Parse(time.RFC3339, h.Time)
		if h.Answer != "yes" || !same || err != nil || time.Since(at) > autoTrust {
			return true
		}
		if h.Site == host && h.Vault == e.from.Name() && h.Account == account && h.Entry == name {
			p.yesHere++
			p.last = at
		} else {
			p.yesElsewhere++
		}
		return true
	})
	return p, err
}
