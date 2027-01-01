package daemon

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/ipc"
	"github.com/mh-anwar/yggdrasil/internal/judge"
	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/redact"
	"github.com/mh-anwar/yggdrasil/internal/site"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

// All tests of the daemon run in a synctest bubble: time is fake, and a
// goroutine that is left over or stuck fails the test.

const (
	password = `test-Passw0rd "é"`
	apiKey   = "test-value-0123456789"
	seed     = "otpauth://totp/GitHub:mo?secret=JBSWY3DPEHPK3PXP"
	master   = "test-master-password"
	code1    = "492039" // until start + 30 s, as in the fixtures
	code2    = "118204"
	code3    = "555071"
)

var start = time.UnixMilli(1767225630000 - 30000)

type fakeVault struct {
	name    string
	entries []vault.Entry
	fields  map[string]map[vault.Field]string // by entry id; code is computed
	period  int                               // optional authenticator time step in seconds

	mu     sync.Mutex
	calls  []string
	failAt map[string]error // by "find" or a field
	delay  map[string]time.Duration
	before func(call string)
	key    bool
	stored string
}

func (v *fakeVault) Name() string { return v.name }

func (v *fakeVault) call(ctx context.Context, what string) error {
	v.mu.Lock()
	v.calls = append(v.calls, what)
	err, delay, before := v.failAt[what], v.delay[what], v.before
	v.mu.Unlock()
	if before != nil {
		before(what)
	}
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}

func (v *fakeVault) fail(what string, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.failAt[what] = err
}

func (v *fakeVault) State(context.Context) vault.State { return vault.Ready }

func (v *fakeVault) Find(ctx context.Context, s site.Site) ([]vault.Entry, error) {
	if err := v.call(ctx, "find"); err != nil {
		return nil, err
	}
	return vault.Best(v.entries, s), nil
}

func (v *fakeVault) Get(ctx context.Context, s site.Site, id string, f vault.Field) (vault.Secret, error) {
	if err := v.call(ctx, string(f)); err != nil {
		return vault.Secret{}, err
	}
	val := v.fields[id][f]
	period := v.period
	if period == 0 {
		period = 30
	}
	if f == vault.Code && val == "yes" {
		val = map[int64]string{0: code1, 1: code2, 2: code3}[int64(time.Since(start)/(time.Duration(period)*time.Second))]
		if val == "" {
			val = "999111"
		}
	}
	if val == "" {
		return vault.Secret{}, vault.ErrNoField
	}
	if f == vault.Code {
		return vault.NewAuthenticator([]byte(val), "otpauth://totp/test?period="+strconv.Itoa(period))
	}
	return vault.NewSecret([]byte(val)), nil
}

func (v *fakeVault) called() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return strings.Join(v.calls, " ")
}

// fullVault can do everything a provider can.
type fullVault struct{ *fakeVault }

func (v fullVault) Pair(ctx context.Context) error { return v.call(ctx, "pair") }
func (v fullVault) Unlock(ctx context.Context, s vault.Secret) error {
	v.key = string(s.Reveal()) == master
	return v.call(ctx, "unlock")
}
func (v fullVault) HoldsKey() bool { return v.key }
func (v fullVault) StoreCode(ctx context.Context, _ site.Site, _ string, s vault.Secret) error {
	v.stored = string(s.Reveal())
	return v.call(ctx, "store")
}

func newVault() *fakeVault {
	return &fakeVault{
		name: "keepassxc",
		entries: []vault.Entry{
			{ID: "gh", Name: "GitHub", Username: "mo@example.com", URLs: []string{"https://github.com"}},
			{ID: "ex1", Name: "Example", Username: "one", URLs: []string{"https://example.com", "https://hidden.org"}},
			{ID: "ex2", Name: "Example", Username: "two", URLs: []string{"https://example.com"}},
			{ID: "pin", Name: "Pin", Username: "p", URLs: []string{"https://pin.org"}},
		},
		fields: map[string]map[vault.Field]string{
			"gh":  {vault.Password: password, vault.Code: "yes", "api-key": apiKey, vault.Username: "mo@example.com"},
			"ex1": {vault.Password: "test-first-one"}, "ex2": {vault.Password: "test-second-one"},
			"pin": {vault.Password: "123"},
		},
		failAt: map[string]error{}, delay: map[string]time.Duration{},
	}
}

type harness struct {
	*testing.T
	s       *server
	v       *fakeVault
	home    string
	quit    atomic.Bool
	refusal string // of browsers that connect from now on
	peers   []*peer

	notByHand, far, noClaude bool
	told                     []string // titles of notifications
	facts                    []judge.Facts
	judge                    func(context.Context, judge.Facts) (judge.Verdict, error)
}

const allowAll = `{"version":1,"default":"ask","rules":[{"agent":"*","site":"*","use":"sign_in","action":"allow"},{"agent":"*","site":"*","use":"command","program":"/usr/bin/gh","action":"allow"}]}`

// bubble runs f with a server whose rules allow everything.
func bubble(t *testing.T, f func(h *harness), providers ...vault.Provider) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("YGG_HOME", home)
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Until(start))
		h := &harness{T: t, home: home, v: newVault()}
		h.setRules(allowAll)
		if providers == nil {
			providers = []vault.Provider{h.v}
		}
		h.s = newServer("0.1.0", providers, false, func() { h.quit.Store(true) })
		h.s.refusal = func(io.ReadWriteCloser) string { return h.refusal }
		h.s.byHand = func(_ io.ReadWriteCloser, far bool) bool { return !h.notByHand && (far || !h.far) }
		h.s.tell = func(ctx context.Context, title, _ string) { h.told = append(h.told, title); <-ctx.Done() }
		h.s.auto.ready = func(context.Context, string) bool { return !h.noClaude }
		h.s.auto.ask = func(ctx context.Context, _ string, f judge.Facts) (judge.Verdict, error) {
			h.facts = append(h.facts, f)
			if h.judge == nil {
				return judge.Verdict{Allow: true, Kind: "ordinary", Reason: "looks fine"}, nil
			}
			return h.judge(ctx, f)
		}
		defer func() {
			h.s.shutdown()
			for _, p := range h.peers {
				p.close()
			}
			synctest.Wait()
			h.searchSecrets()
			if len(h.s.busy) > 0 || len(h.s.questions) > 0 || len(h.s.browsers) > 0 || len(h.s.open) > 0 {
				h.Errorf("left over: %v %v", h.s.busy, h.s.questions)
			}
		}()
		f(h)
	})
}

func (h *harness) setRules(s string) {
	h.Helper()
	if err := os.WriteFile(paths.Rules(), []byte(s), 0o600); err != nil {
		h.Fatal(err)
	}
}

func rule(agent, host, use, action string) string {
	return `{"version":1,"default":"ask","rules":[{"agent":"` + agent + `","site":"` + host + `","use":"` + use + `","action":"` + action + `"}]}`
}

// searchSecrets looks at everything that was written, except the messages
// that are meant to carry a secret.
func (h *harness) searchSecrets() {
	h.Helper()
	var secrets []vault.Secret
	for _, s := range []string{password, apiKey, seed, "JBSWY3DPEHPK3PXP", master, code1, code2, code3, "test-first-one", "test-second-one"} {
		secrets = append(secrets, vault.NewSecret([]byte(s)))
	}
	search := func(where string, b []byte) {
		var out bytes.Buffer
		w := redact.NewWriter(&out, secrets...)
		w.Write(b)
		w.Close()
		if strings.Contains(out.String(), redact.Mark) {
			h.Errorf("a secret in %s: %s", where, out.String())
		}
	}
	for _, p := range h.peers {
		for _, l := range p.seen {
			f, err := proto.Decode([]byte(l))
			if err != nil {
				h.Errorf("the daemon sent %s", l)
			}
			if r, ok := f.Message.(proto.Result); f.Type == "fill" && p.role == proto.RoleBrowser ||
				ok && p.role == proto.RoleAgent && bytes.HasPrefix(r.Body, []byte(`{"values":`)) {
				continue
			}
			search("a message", []byte(l))
		}
	}
	filepath.WalkDir(h.home, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := os.ReadFile(path)
			search(path, b)
		}
		return nil
	})
}

func (h *harness) history() []string {
	b, _ := os.ReadFile(filepath.Join(h.home, "history.jsonl"))
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

// logged checks the last line of the history.
func (h *harness) logged(parts ...string) {
	h.Helper()
	ls := h.history()
	for _, p := range parts {
		if !strings.Contains(ls[len(ls)-1], p) {
			h.Errorf("%s is not in %s", p, ls[len(ls)-1])
		}
	}
}

type duplex struct {
	io.Reader
	io.Writer
	r *io.PipeReader
	w *io.PipeWriter
}

func (d duplex) Close() error { d.r.Close(); return d.w.Close() }

// peer is the other end of a connection. It reads all the time.
type peer struct {
	h    *harness
	role string
	rw   duplex
	in   chan proto.Frame
	seen []string
	stop chan struct{}
	once sync.Once
}

func (h *harness) connect() *peer {
	r1, w1 := io.Pipe()
	r2, w2 := io.Pipe()
	h.s.serve(duplex{r1, w2, r1, w2})
	p := &peer{h: h, rw: duplex{r2, w1, r2, w1}, in: make(chan proto.Frame, 10000), stop: make(chan struct{})}
	h.peers = append(h.peers, p)
	go func() {
		defer close(p.in)
		r := bufio.NewReader(p.rw)
		for {
			l, err := ipc.ReadLine(r)
			if err != nil {
				return
			}
			p.seen = append(p.seen, string(l))
			f, _ := proto.Decode(l)
			if f.Type != "ping" {
				p.in <- f
			}
		}
	}()
	return p
}

func (p *peer) close() {
	p.once.Do(func() { close(p.stop) })
	p.rw.Close()
}

func (p *peer) raw(line string) { ipc.WriteLine(p.rw, []byte(line)) }

func (p *peer) send(id string, m proto.Message) {
	p.h.Helper()
	b, err := proto.Encode(id, m)
	if err != nil {
		p.h.Fatal(err)
	}
	ipc.WriteLine(p.rw, b)
}

// next returns the next message that is not a ping.
func (p *peer) next() proto.Frame {
	p.h.Helper()
	select {
	case f, ok := <-p.in:
		if !ok {
			return proto.Frame{Type: "closed"}
		}
		return f
	case <-time.After(time.Hour):
		p.h.Fatal("nothing came for an hour")
	}
	panic("")
}

// quiet makes sure that nothing is waiting or on its way.
func (p *peer) quiet() {
	p.h.Helper()
	synctest.Wait()
	select {
	case f, ok := <-p.in:
		if ok {
			p.h.Errorf("unexpected %s %+v", f.Type, f.Message)
		}
	default:
	}
}

func want[T proto.Message](p *peer) (string, T) {
	p.h.Helper()
	f := p.next()
	m, ok := f.Message.(T)
	if !ok {
		var t T
		p.h.Fatalf("got %s %+v, want %T", f.Type, f.Message, t)
	}
	return f.ID, m
}

func (h *harness) agent(name string) *peer {
	h.Helper()
	p := h.connect()
	p.role = proto.RoleAgent
	p.send("", proto.Hello{Protocol: 1, Role: proto.RoleAgent, Agent: name, Version: "0.1.0"})
	want[proto.Welcome](p)
	return p
}

func (h *harness) user() *peer {
	h.Helper()
	p := h.connect()
	p.role = proto.RoleUser
	p.send("", proto.Hello{Protocol: 1, Role: proto.RoleUser, Version: "0.1.0"})
	want[proto.Welcome](p)
	return p
}

func (h *harness) browser(kind string) *peer {
	h.Helper()
	p := h.connect()
	p.role = proto.RoleBrowser
	p.send("", proto.Hello{Protocol: 1, Role: proto.RoleBrowser, Browser: kind, Version: "0.1.0"})
	want[proto.Welcome](p)
	want[proto.Approvals](p)
	go func() { // answers pings, as every test but one needs it
		for {
			select {
			case <-time.After(pingTime):
			case <-p.stop:
				return
			}
			if ipc.WriteLine(p.rw, []byte(`{"type":"pong"}`)) != nil {
				return
			}
		}
	}()
	return p
}

const gh = "https://github.com"

// tabs answers one find_tabs.
func (p *peer) tabs(match string, tabs ...proto.FoundTab) proto.FindTabs {
	p.h.Helper()
	id, m := want[proto.FindTabs](p)
	p.send(id, proto.Tabs{Match: match, Tabs: tabs})
	return m
}

func at(tab int, origin string) proto.FoundTab {
	return proto.FoundTab{TabID: tab, Origin: origin, Access: true}
}

func form(step int, needs ...string) proto.Form {
	return proto.Form{Step: step, Origin: gh, ActionOrigin: gh, Needs: needs}
}

func done(outcome, reason string) proto.Done {
	return proto.Done{Outcome: outcome, Reason: reason, Cleared: true}
}

// failsWith reads an error with this code.
func (p *peer) failsWith(id, code string) *proto.Error {
	p.h.Helper()
	got, e := want[*proto.Error](p)
	if got != id || e.Code != code || e.Message != proto.NewError(code).Message {
		p.h.Errorf("got %s %v, want %s %s", got, e, id, code)
	}
	return e
}

func (p *peer) result(id, status, reason string) proto.SignInResult {
	p.h.Helper()
	got, r := want[proto.Result](p)
	var s proto.SignInResult
	if err := r.Into(&s); err != nil {
		p.h.Fatal(err)
	}
	if got != id || s.Status != status || s.Reason != reason || s.Message != proto.NewSignInResult(status, reason).Message {
		p.h.Errorf("got %s %+v, want %s %s/%s", got, s, id, status, reason)
	}
	return s
}

func signIn(url string) proto.SignIn { return proto.SignIn{URL: url} }

// begin takes a sign-in on github.com up to the start message.
func (h *harness) begin(a, b *peer, id string) (op string) {
	h.Helper()
	a.send(id, signIn(gh+"/login"))
	b.tabs("exact", at(42, gh))
	op, s := want[proto.Start](b)
	if s != (proto.Start{TabID: 42, Origin: gh}) {
		h.Errorf("%+v", s)
	}
	return op
}

func values(f proto.Fill) string {
	return strings.Join(slices.DeleteFunc([]string{f.Values.Username, string(f.Values.Password.Reveal()), string(f.Values.Code.Reveal())},
		func(s string) bool { return s == "" }), " ")
}

// blockHistory makes every later write fail.
func (h *harness) blockHistory() {
	name := filepath.Join(h.home, "history.jsonl")
	os.Remove(name)
	os.Mkdir(name, 0o700)
}
