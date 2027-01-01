package daemon

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/history"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/rules"
	"github.com/mh-anwar/yggdrasil/internal/site"
	"github.com/mh-anwar/yggdrasil/internal/vault"
	"github.com/mh-anwar/yggdrasil/internal/vault/kdbx"
)

type tabKey struct {
	browser *conn
	tab     int
}

// paused is a sign-in that waits for the user. It holds no secret.
type paused struct {
	hosts        []string
	agent        string
	page         site.Site
	entry        entry
	decision     string
	check        string          // what the automatic check said
	asked        map[string]bool // hosts for which the user has allowed it
	sentPassword bool
	codeUntil    time.Time // last code sent to this tab, never the value
	until        time.Time
}

var (
	errBrowserGone = errors.New("daemon: the browser is gone")
	errTimeIsUp    = errors.New("daemon: the sign-in took too long")
)

// signIn makes the checks in the order of section 3.2.
func (s *server) signIn(ctx context.Context, c *conn, req proto.SignIn) (res proto.SignInResult, err error) {
	ctx, finish, err := s.admit(ctx)
	if err != nil {
		return res, err
	}
	defer finish()
	began, agent, way := time.Now(), c.hello.Agent, rules.Way{}
	if c.hello.Role == proto.RoleSurface {
		// A surface owns the pages it presents. It cannot attest to a browser window.
		if s.privateOnly {
			return res, proto.NewError(proto.PrivateTabOnly)
		}
		way.Through = c.hello.Browser
	}
	// 1. The tab. What it shows decides, not what the agent says.
	b, tab, err := s.findTab(ctx, c, req)
	if err != nil {
		return res, err
	}
	page, err := site.Page(tab.Origin)
	if err != nil {
		return res, proto.NewError(proto.NotHTTPS)
	}

	h := history.Entry{Agent: agent, Use: rules.SignIn, Site: page.Host(), Browser: b.hello.Browser, Controlled: b.refusal == proto.RemoteControlled, Decision: "rule"}
	defer func() {
		if recover() != nil {
			res, err = proto.SignInResult{}, proto.NewError(proto.Internal)
		}
		h.Outcome, h.Reason = res.Status, res.Reason
		if err != nil {
			h.Outcome, h.Reason = asError(err).Code, ""
		}
		history.Append(h) // if this fails there is still the started line
		res.Site, res.Browser, res.TabID, res.Account = page.Host(), b.hello.Browser, tab.TabID, h.Account
		if err != nil {
			res = proto.SignInResult{}
		}
	}()

	if !tab.Access {
		return res, proto.NewError(proto.NoSiteAccess)
	}
	// Older extensions omit Private. Check before a paused sign-in can resume
	// or the vault can learn which site is being visited.
	if s.privateOnly && !tab.Private {
		return res, proto.NewError(proto.PrivateTabOnly)
	}
	key := tabKey{b, tab.TabID}
	s.mu.Lock()
	if s.busy[key] {
		s.mu.Unlock()
		return res, proto.NewError(proto.TabBusy)
	}
	s.busy[key] = true
	old, waiting := s.paused[key]
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.busy, key)
	}()

	set, err := s.rules()
	if err != nil {
		return res, err
	}
	action := set.DecideFor(agent, rules.SignIn, page.Host(), way)
	if action == rules.Never { // before any password manager hears of this
		return res, proto.NewError(proto.DeniedByRule)
	}
	startConnect := time.Now()
	digest, err := s.connectSurface(ctx, c, req.SurfaceKey)
	if err != nil {
		return res, err
	}
	if digest != "" {
		way.Connected = connected(digest)
		set, err = s.rules()
		if err != nil {
			return res, err
		}
		action = set.DecideFor(agent, rules.SignIn, page.Host(), way)
		if action == rules.Never {
			return res, proto.NewError(proto.DeniedByRule)
		}
	}
	began = began.Add(time.Since(startConnect))
	p := &paused{hosts: []string{page.Host()}, agent: agent, page: page, decision: "rule", asked: map[string]bool{}}
	if digest != "" {
		admission := ctx
		defer func() {
			if err == nil && admission.Err() == nil {
				g, _ := p.entry.from.(*kdbx.Grant)
				res.Profile, _ = s.profile(c, digest, p.hosts, g.ID())
				if g != nil && g != s.window.File.Agents() {
					res.Profile = nil
				}
			}
		}()
	}
	var asked time.Duration
	// 2. An unfinished sign-in.
	if g, ok := old.entry.from.(*kdbx.Grant); ok && g.State(ctx) != vault.Ready {
		waiting = false
	}
	if old.decision == "model" && !s.auto.on() { // its yes ends with it
		waiting = false
	}
	resumed := waiting && old.agent == agent && old.page.Same(page) && time.Now().Before(old.until) && old.entry.named(req.Account) &&
		(action == rules.Allow || old.asked[page.Host()])
	if resumed {
		if g, ok := old.entry.from.(*kdbx.Grant); ok {
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			defer cancel()
			defer context.AfterFunc(g.Context(), cancel)()
		}
		*p = old
		p.asked = maps.Clone(old.asked)
		p.hosts = slices.Clone(old.hosts)
		p.addHost(page.Host())
	} else {
		// 4. The entry.
		h.Decision = p.decision
		es, err := s.find(ctx, page, req.Account)
		if err != nil {
			return res, err
		}
		p.entry = es[0]
		// Withdraw a pending approval too if its file is locked.
		for _, candidate := range es {
			if g, ok := candidate.from.(*kdbx.Grant); ok {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				defer cancel()
				defer context.AfterFunc(g.Context(), cancel)()
				break
			}
		}
		if action != rules.Allow { // 5.
			start := time.Now()
			yes, why := s.check(ctx, b, agent, way, page, es, req.Account)
			h.Check, p.check = why, why
			if yes {
				p.decision = "model"
			} else {
				p.decision, h.Decision = "asked", "asked"
				q := newQuestion(set, agent, rules.SignIn, page.Host(), way, es)
				q.Note = why
				waited := time.Now()
				got, err := s.ask(ctx, b, nil, q)
				h.Answer, h.Waited = answered(err, waited)
				if err == errBrowserGone && way.Through != "" {
					// The program that shows the page is also the one that asked, and it
					// has given up waiting. Nothing happened to any browser.
					err = proto.NewError(proto.NoAnswer)
				}
				if err == errBrowserGone {
					return proto.NewSignInResult("failed", "browser_gone"), nil
				}
				if err != nil {
					return res, err
				}
				p.entry = got[0]
			}
			asked = time.Since(start)
			p.asked[page.Host()] = true
		} else if len(es) > 1 {
			return res, ambiguous(es)
		}
	}
	h.Check = p.check
	h.Decision, h.Vault, h.Entry, h.Account = p.decision, p.entry.from.Name(), clip(p.entry.Name), p.entry.label()

	f := &filling{
		digest: digest, s: s, b: b, tab: tab.TabID, page: page, agent: agent, way: way, p: p, resumed: resumed, again: p.sentPassword, h: &h,
		checked: map[string]bool{page.Host(): !resumed}, left: signInTime - time.Since(began) + asked,
	}
	v := f.run(ctx)
	p.sentPassword = f.again || f.sentPassword
	if !resumed || f.renewed {
		p.until = time.Now().Add(resumeTime)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case v.keep(resumed):
		if s.open[b] && ctx.Err() == nil {
			s.paused[key] = *p
		}
	case v.err == nil || v.mid: // this sign-in is over, and an older one with it
		delete(s.paused, key)
	}
	if v.err != nil {
		e := asError(v.err)
		e.AfterSubmit = v.mid
		return res, e
	}
	return v.res, nil
}

// answered is what the history says of a question that ended with err.
func answered(err error, since time.Time) (answer string, waited int) {
	switch {
	case err == nil:
		return "yes", 0
	case errors.Is(err, proto.NewError(proto.RefusedByUser)):
		return "no", 0
	}
	return "", max(1, int(time.Since(since).Round(time.Second)/time.Second))
}

var ranks = map[string]int{"exact": 4, "no_fragment": 3, "no_query": 2, "origin": 1}

// findTab asks the browsers for the tab that shows the address. A surface has
// only its own tabs, and nobody else sees those.
func (s *server) findTab(ctx context.Context, c *conn, req proto.SignIn) (*conn, proto.FoundTab, error) {
	fail := func(code string) (*conn, proto.FoundTab, error) { return nil, proto.FoundTab{}, proto.NewError(code) }
	want, err := site.Origin(req.URL)
	if err == site.ErrNotHTTPS {
		return fail(proto.NotHTTPS)
	}
	if err != nil {
		return fail(proto.BadRequest)
	}
	s.mu.Lock()
	browsers := slices.Clone(s.browsers)
	s.mu.Unlock()
	if c.hello.Role == proto.RoleSurface {
		browsers = []*conn{c}
	}
	if len(browsers) == 0 {
		return fail(proto.NoBrowser)
	}
	msg := proto.FindTabs{URL: req.URL, TabID: req.TabID, PrivateOnly: s.privateOnly}
	if req.Choice != "" {
		token, tab, _ := strings.Cut(req.Choice, "-")
		n, err := strconv.Atoi(tab)
		browsers = slices.DeleteFunc(browsers, func(b *conn) bool { return b.token != token })
		if err != nil || len(browsers) == 0 {
			return fail(proto.NoTab)
		}
		msg.TabID = &n
	}

	type hit struct {
		b   *conn
		tab proto.FoundTab
	}
	var hits []hit
	best, gone := 1, 0
	id := s.next("f")
	replies := make([]<-chan proto.Message, len(browsers))
	for i, b := range browsers {
		ch, forget := b.expect(id)
		defer forget()
		replies[i] = ch
		b.send(id, msg)
	}
	limited, stop := context.WithTimeout(ctx, findTime)
	defer stop()
	for i, b := range browsers {
		var m proto.Message
		select {
		case m = <-replies[i]:
		default:
			select {
			case m = <-replies[i]:
			case <-b.ctx.Done():
				gone++
			case <-limited.Done():
			}
		}
		tabs, _ := m.(proto.Tabs)
		for _, t := range tabs.Tabs {
			// Not trusted to have compared: the origin has to be that of url.
			if o, err := site.Origin(t.Origin); err != nil || o != want || msg.TabID != nil && t.TabID != *msg.TabID {
				continue
			}
			if r := ranks[tabs.Match]; r > best {
				best, hits = r, nil
			}
			if ranks[tabs.Match] == best {
				hits = append(hits, hit{b, t})
			}
		}
	}
	if ctx.Err() != nil {
		return nil, proto.FoundTab{}, ctx.Err()
	}
	switch {
	case len(hits) == 1:
		return hits[0].b, hits[0].tab, nil
	case len(hits) == 0 && gone == len(browsers) && req.Choice == "":
		return fail(proto.NoBrowser)
	case len(hits) == 0:
		return fail(proto.NoTab)
	}
	many := proto.NewError(proto.AmbiguousTab)
	for _, h := range hits {
		many.Tabs = append(many.Tabs, proto.Tab{
			TabID: h.tab.TabID, Browser: h.b.hello.Browser, Choice: h.b.token + "-" + strconv.Itoa(h.tab.TabID),
		})
	}
	return nil, proto.FoundTab{}, many
}

// verdict is how a sign-in ended: err, or res.
type verdict struct {
	res proto.SignInResult
	err error
	mid bool // err came after something was submitted
}

func result(status, reason string) *verdict {
	return &verdict{res: proto.NewSignInResult(status, reason)}
}

// goOn are the errors after which a sign-in can be continued.
var goOn = []string{
	proto.VaultLocked, proto.VaultNotRunning, proto.VaultNotPaired, proto.VaultTimeout, proto.VaultError,
	proto.Cancelled, proto.NoAnswer, proto.TabHidden,
}

// keep reports whether the sign-in can be continued: the tab waits for the
// user, or the vault or the agent failed halfway.
func (v *verdict) keep(resumed bool) bool {
	if v.err != nil {
		return (v.mid || resumed) && slices.Contains(goOn, asError(v.err).Code)
	}
	return v.res.Status == "needs_user" || v.res.Status == "needs_code"
}

// filling is one sign-in while the extension works in the page.
type filling struct {
	digest  string
	s       *server
	b       *conn
	tab     int
	page    site.Site // of the first step
	agent   string
	way     rules.Way
	p       *paused // what will be remembered
	resumed bool
	h       *history.Entry
	checked map[string]bool // hosts for which the entry was found

	// The time for all this. It stands still while the user is asked.
	left  time.Duration
	clock *time.Timer
	since time.Time

	again   bool // the password was sent before the pause
	renewed bool // the user was asked again since
	started bool // the history has a line

	step           int
	sent           bool   // something was filled
	sentPassword   bool   // never a second time
	undo           func() // forgets the password of the last fill, if that had one
	sentCode       bool   // in the last fill
	codeAlone      bool   // and nothing but the user name with it
	rejections     int
	passwordAt     time.Time
	passwordOrigin string
	passwordStep   int
	phoneAttempt   bool
	phoneSent      bool
}

func (f *filling) run(ctx context.Context) *verdict {
	id := f.s.next("op")
	replies, forget := f.b.expect(id)
	defer forget()
	over := false
	defer func() {
		if !over { // a panic
			f.b.send(id, proto.End{})
		}
	}()
	finish := func(v *verdict) *verdict {
		over = true
		if v.err != nil {
			v.mid = f.sent
		}
		return v
	}
	// Waiting for the vault ends when the browser does.
	ctx, leave := context.WithCancelCause(ctx)
	defer leave(nil)
	defer context.AfterFunc(f.b.ctx, func() { leave(errBrowserGone) })()
	f.since, f.clock = time.Now(), time.AfterFunc(f.left, func() { leave(errTimeIsUp) })
	defer f.clock.Stop()

	f.b.send(id, proto.Start{TabID: f.tab, Origin: f.page.Origin(), PrivateOnly: f.s.privateOnly})
	var m proto.Message
	for {
		if m == nil {
			select {
			case m = <-replies:
			case <-ctx.Done():
				select {
				case m = <-replies: // it answered just before
				default:
					return finish(f.end(ctx, id, replies, nil))
				}
			}
		}
		switch msg := m.(type) {
		case proto.Done:
			return finish(f.done(msg))
		case proto.Form:
			fill, v := f.form(ctx, msg, replies)
			if next, ok := v.interrupted(); ok {
				m = next
				continue
			}
			if v != nil {
				return finish(f.end(ctx, id, replies, v))
			}
			// The page may have changed while we asked the vault.
			select {
			case m = <-replies:
				fill.wipe()
				continue
			default:
			}
			if ctx.Err() != nil {
				fill.wipe()
				return finish(f.end(ctx, id, replies, nil))
			}
			send := func() { f.b.send(id, fill.Fill) }
			if g, ok := f.p.entry.from.(*kdbx.Grant); ok {
				if !g.Deliver(send) {
					fill.wipe()
					return finish(f.end(ctx, id, replies, &verdict{err: proto.NewError(proto.VaultLocked)}))
				}
			} else {
				send()
			}
			f.sent = true
			f.undo = nil
			if fill.Values.Password != (vault.Secret{}) {
				again := f.again
				f.undo = func() { f.sentPassword, f.again = false, again }
				f.sentPassword, f.again = true, false
				f.passwordAt = time.Now()
				f.passwordOrigin, f.passwordStep = fill.Origin, f.step
			}
			f.sentCode = fill.Values.Code != vault.Secret{}
			f.codeAlone = f.sentCode && fill.Values.Password == vault.Secret{}
			f.h.CodeUsed = f.h.CodeUsed || f.sentCode
			if f.sentCode {
				f.p.codeUntil = time.UnixMilli(fill.ExpiresAt)
			}
			fill.wipe()
			m = nil
		default: // it sent something invalid
			return finish(f.end(ctx, id, replies, result("failed", "unclear")))
		}
	}
}

// end makes the extension clear the page and returns v once it has. Without
// v, the reason is why ctx ended.
func (f *filling) end(ctx context.Context, id string, replies <-chan proto.Message, v *verdict) *verdict {
	gone := func() *verdict {
		if f.step == 0 {
			return &verdict{err: proto.NewError(proto.NoBrowser)}
		}
		return result("failed", "browser_gone")
	}
	if ctx.Err() != nil {
		switch context.Cause(ctx) {
		case errBrowserGone:
			return gone()
		case errTimeIsUp:
			v = result("failed", "timeout")
		default:
			v = &verdict{err: proto.NewError(proto.Cancelled)}
		}
	}
	f.b.send(id, proto.End{})
	late := time.NewTimer(endTime)
	defer late.Stop()
	for {
		select {
		case m := <-replies:
			if d, ok := m.(proto.Done); ok {
				if !d.Cleared {
					return result("failed", "unclear")
				}
				return v
			}
		case <-f.b.ctx.Done():
			return gone()
		case <-late.C:
			f.b.rw.Close() // the closed port clears the page
			return gone()
		}
	}
}

// pageErrors are the codes the extension may give.
var pageErrors = []string{
	proto.NoForm, proto.AmbiguousForm, proto.CrossSiteForm, proto.NoSubmit, proto.NoSiteAccess, proto.NoTab, proto.NotHTTPS,
	proto.TabNotLoaded, proto.TabHidden, proto.PrivateTabOnly,
}

func (f *filling) done(d proto.Done) *verdict {
	if f.phoneSent && d.Cleared && (d.Reason == "code_rejected" || d.Reason == "rejected") {
		return f.phoneFailure("rejected")
	}
	switch {
	case !d.Cleared || d.Outcome == "ended":
		return result("failed", "unclear")
	case d.Outcome != "error":
		return result(d.Outcome, d.Reason)
	case d.Reason == proto.NoForm && f.resumed && f.step == 0:
		// The user may have finished, or gone back, or closed a dialog.
		return result("failed", "unclear")
	case slices.Contains(pageErrors, d.Reason):
		return &verdict{err: proto.NewError(d.Reason)}
	}
	return &verdict{err: proto.NewError(proto.Internal)}
}

type fill struct {
	proto.Fill
}

func (f *fill) wipe() {
	f.Values.Password.Wipe()
	f.Values.Code.Wipe()
}

// interrupted returns what the page sent instead of waiting for an answer.
func (v *verdict) interrupted() (proto.Message, bool) {
	var i *interrupted
	if v == nil || !errors.As(v.err, &i) {
		return nil, false
	}
	return i.m, true
}

// permit applies the rule for the host of a form. It asks the user if that is
// needed, and then reports asked.
func (f *filling) permit(ctx context.Context, host string, password bool, page <-chan proto.Message) (set *rules.Set, asked bool, err error) {
	if set, err = f.s.rules(); err != nil {
		return nil, false, err
	}
	f.way.Connected = connected(f.digest)
	switch set.DecideFor(f.agent, rules.SignIn, host, f.way) {
	case rules.Never:
		return nil, false, proto.NewError(proto.DeniedByRule)
	case rules.Allow:
		return set, false, nil
	}
	// What the automatic check has allowed counts while it is on and no rule says
	// to ask, and not for a step on another host.
	model := f.p.decision == "model"
	if (!password || !f.again) && !(model && (!f.s.auto.on() || set.AsksFor(f.agent, host, "", f.way))) { // else what was allowed is used up
		if f.p.asked[host] {
			return set, false, nil
		}
		// A step on another host of the site asks only because of a rule that
		// does not cover a host allowed before.
		if host != f.page.Host() && !model {
			// An earlier allow may have been switched off between steps.
			covered := set.DecideFor(f.agent, rules.SignIn, f.page.Host(), f.way) == rules.Allow && !set.AsksFor(f.agent, host, "", f.way)
			for allowed := range f.p.asked {
				covered = covered || !set.AsksFor(f.agent, host, allowed, f.way)
			}
			if covered {
				return set, false, nil
			}
		}
	}
	f.clock.Stop()
	f.left -= time.Since(f.since)
	waited := time.Now()
	_, err = f.s.ask(ctx, f.b, page, newQuestion(set, f.agent, rules.SignIn, host, f.way, []entry{f.p.entry}))
	var i *interrupted
	if !errors.As(err, &i) {
		f.h.Decision, f.h.Check, f.p.check = "asked", "", ""
		f.h.Answer, f.h.Waited = answered(err, waited)
	}
	f.since = time.Now()
	f.clock.Reset(f.left)
	if err != nil {
		return nil, false, err
	}
	f.p.asked[host], f.p.decision, f.h.Decision = true, "asked", "asked"
	f.again, f.renewed = false, true
	return set, true, nil
}

// A vault entry can be edited in place without changing its ID. The account
// that was chosen must still be the one offered for this host.
func (f *filling) checkEntry(ctx context.Context, here site.Site) error {
	chosen := f.p.entry
	es, err := findIn(ctx, chosen.from, here)
	if err != nil {
		return err
	}
	for _, e := range es {
		if e.ID == chosen.ID && e.Username == chosen.Username && (e.Username != "" || e.Name == chosen.Name) {
			return nil
		}
	}
	return proto.NewError(proto.NoEntry)
}

func (p *paused) addHost(host string) {
	if !slices.Contains(p.hosts, host) {
		p.hosts = append(p.hosts, host)
	}
}

// form is checks 6 and 7: may this page have the values, and which.
func (f *filling) form(ctx context.Context, m proto.Form, page <-chan proto.Message) (*fill, *verdict) {
	fail := func(code string) (*fill, *verdict) { return nil, &verdict{err: proto.NewError(code)} }
	pass := func(err error) (*fill, *verdict) { return nil, &verdict{err: err} }
	if m.Step != f.step+1 || m.Step > proto.MaxSteps {
		return nil, result("failed", "unclear")
	}
	f.step = m.Step
	// elsewhere is a later step where nothing may be filled.
	elsewhere := func(code string) (*fill, *verdict) {
		if m.Step > 1 {
			return nil, result("needs_user", "other_site")
		}
		return fail(code)
	}
	here, err := site.Page(m.Origin)
	if err != nil {
		return elsewhere(proto.NotHTTPS)
	}
	if !here.Same(f.page) {
		return elsewhere(proto.NoTab)
	}
	set, err := f.s.rules()
	if err != nil {
		return pass(err)
	}
	if set.DecideFor(f.agent, rules.SignIn, here.Host(), f.way) == rules.Never {
		return fail(proto.DeniedByRule)
	}
	checkedBeforeForm := f.checked[here.Host()]
	if !checkedBeforeForm {
		if err := f.checkEntry(ctx, here); err != nil {
			if errors.Is(err, proto.NewError(proto.NoEntry)) {
				return elsewhere(proto.NoEntry)
			}
			return pass(err)
		}
		f.checked[here.Host()] = true
	}
	to, err := site.Page(m.ActionOrigin)
	if err != nil || !to.Same(here) {
		return fail(proto.CrossSiteForm)
	}

	f.p.addHost(here.Host())
	f.p.addHost(to.Host())
	if set.DecideFor(f.agent, rules.SignIn, to.Host(), f.way) == rules.Never {
		return fail(proto.DeniedByRule)
	}
	password, code := slices.Contains(m.Needs, "password"), slices.Contains(m.Needs, "code")
	// Only the form right after a fill can say that its password never got
	// into the page, and not one that comes because of that password.
	if f.undo != nil && m.Filled != nil && !slices.Contains(m.Filled, "password") && !m.Rejected && !m.Stale {
		f.undo()
	}
	f.undo = nil
	if f.phoneSent && (m.Rejected || code) {
		return nil, f.phoneFailure("rejected")
	}
	if m.Rejected && f.sentCode {
		if f.rejections++; f.rejections > 1 || !f.codeAlone {
			return nil, result("failed", "code_rejected")
		}
	}
	if password && f.sentPassword {
		if m.Stale { // not submitted, but we do not send it twice
			return nil, result("needs_user", "unknown")
		}
		return nil, result("failed", "rejected")
	}
	username := ""
	if slices.Contains(m.Needs, "username") {
		username = f.p.entry.Username
	}
	if !password && !code && username == "" {
		return nil, result("needs_user", "unknown")
	}

	// The rules are read before the vault is asked, and again when the values
	// are there, since the vault and the wait for a code take time.
	var out *fill
	for {
		set, asked, err := f.permit(ctx, here.Host(), password, page)
		if err == nil && out != nil && !asked && !(code && set.DecideFor(f.agent, rules.Code, here.Host(), f.way) == rules.Never) {
			return out, nil
		}
		if out != nil {
			out.wipe()
		}
		if err != nil {
			return pass(err)
		}
		if code && set.DecideFor(f.agent, rules.Code, here.Host(), f.way) == rules.Never {
			return nil, result("needs_code", "forbidden_by_rule")
		}
		if !f.started {
			line := *f.h
			line.Outcome = "started"
			if history.Append(line) != nil {
				return fail(proto.Internal) // no use without a record
			}
			f.started = true
		}
		out = &fill{Fill: proto.Fill{Step: m.Step, Origin: here.Origin(), Values: proto.Values{Username: username}}}
		if password {
			if out.Values.Password, err = f.p.entry.get(ctx, here, vault.Password); err != nil {
				return pass(err)
			}
		}
		if code {
			if err := f.code(ctx, here, out, checkedBeforeForm || asked); err != nil {
				if !errors.Is(err, proto.NewError(proto.NoField)) {
					out.wipe()
					return pass(err)
				}
				if v := f.phoneCode(ctx, here, to, out, page, password || m.Rejected || m.Stale); v != nil {
					out.wipe()
					return nil, v
				}
			}
		}
	}
}

func codeExpiry(t time.Time, period time.Duration) time.Time {
	seconds := int64(period / time.Second)
	return time.Unix((t.Unix()/seconds+1)*seconds, 0)
}

// code fetches a code that has at least codeMinLeft to live and that was not
// sent before.
func (f *filling) code(ctx context.Context, here site.Site, out *fill, recheck bool) error {
	period := vault.DefaultCodePeriod
	for range 3 {
		now := time.Now()
		waitUntil := f.p.codeUntil
		if end := codeExpiry(now, period); end.Sub(now) < codeMinLeft && end.After(waitUntil) {
			waitUntil = end
		}
		if waitUntil.After(now) {
			recheck = true
			t := time.NewTimer(waitUntil.Sub(now))
			select {
			case <-t.C:
			case <-ctx.Done():
				t.Stop()
				return ctx.Err()
			}
		}
		// The account may have changed since a previous form, during an
		// approval, or while waiting for the next code.
		if recheck {
			if err := f.checkEntry(ctx, here); err != nil {
				return err
			}
		}
		// Measure from before the vault call. A slow response may contain
		// the previous code even if it arrived just after a rollover.
		started := time.Now()
		v, err := f.p.entry.get(ctx, here, vault.Code)
		if err != nil {
			return err
		}
		period = v.CodePeriod()
		if period <= codeMinLeft {
			v.Wipe()
			return proto.NewError(proto.VaultError)
		}
		end := codeExpiry(started, period)
		if end.After(f.p.codeUntil) && time.Until(end) >= codeMinLeft {
			out.Values.Code, out.ExpiresAt = v, end.UnixMilli()
			return nil
		}
		v.Wipe()
		recheck = true // a slow vault call can cross a window without a timer
	}
	return proto.NewError(proto.VaultTimeout)
}
