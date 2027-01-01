package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/vault"
	"github.com/mh-anwar/yggdrasil/internal/vault/kdbx"
)

const askAll = `{"version":1,"default":"ask"}`

func TestConnection(t *testing.T) {
	bubble(t, func(h *harness) {
		closed := func(p *peer) {
			h.Helper()
			if f := p.next(); f.Type != "closed" {
				h.Errorf("got %s", f.Type)
			}
		}
		p := h.connect()
		was := time.Now()
		closed(p)
		if d := time.Since(was); d != 5*time.Second {
			h.Error("hello may take", d)
		}
		for in, code := range map[string]string{
			`{"type":"hello","protocol":2,"role":"new"}`:     proto.VersionMismatch,
			`{"type":"hello","protocol":1,"role":"root"}`:    proto.BadRequest,
			`{"type":"status","id":"1"}`:                     proto.BadRequest,
			`{nope`:                                          proto.BadRequest,
			strings.Repeat("a", proto.MaxMessage+1):          proto.BadRequest,
			`{"type":"hello","protocol":1,"role":"browser"}`: proto.BadRequest,
		} {
			p := h.connect()
			go p.raw(in) // the daemon does not read a message that is too long to its end
			_, e := want[*proto.Error](p)
			if e.Code != code {
				h.Errorf("%.50s: %v", in, e)
			}
			closed(p)
		}

		u := h.user()
		u.raw(`{"type":"nope","id":"7"}`)
		u.failsWith("7", proto.BadRequest)
		u.raw(`{"type":"add_code","id":"8"}`)
		u.failsWith("8", proto.BadRequest)
		u.raw(`[]`)
		u.failsWith("", proto.BadRequest)
		closed(u)
	})
}

// Every message of every role, from every other role.
func TestRoles(t *testing.T) {
	r := proto.Rule{Agent: "a", Site: "x.org", Use: "*", Action: "allow"}
	otp := vault.NewSecret([]byte(seed))
	msgs := map[string][]proto.Message{
		proto.RoleAgent:   {signIn(gh), proto.SecretsRequest{Program: "x", Secrets: map[string]proto.SecretRef{"A": {URL: "x"}}}},
		proto.RoleUser:    {proto.StatusRequest{}, proto.Pair{Provider: "x"}, proto.Unlock{Provider: "x", Secret: otp}, proto.AddCode{URL: "x", OTPAuth: otp}, proto.CheckCode{URL: "example.com"}, proto.Stop{}},
		proto.RoleBrowser: {proto.Tabs{Match: "none"}, form(1, "code"), done("signed_in", ""), proto.Answer{Decision: "refuse"}, proto.GetRules{}, proto.PutRule{Rule: r}, proto.DeleteRule{Rule: r}},
	}
	bubble(t, func(h *harness) {
		peers := map[string]*peer{proto.RoleAgent: h.agent("a"), proto.RoleUser: h.user(), proto.RoleBrowser: h.browser("edge")}
		for role, p := range peers {
			for owner, ms := range msgs {
				for _, m := range ms {
					if owner != role && !(role == proto.RoleUser && m.Type() == "answer") {
						p.send("9", m)
						p.failsWith("9", proto.NotAllowed)
					}
				}
			}
			p.send("9", proto.Start{TabID: 1, Origin: gh})
			p.failsWith("9", proto.NotAllowed)
		}
		if h.quit.Load() || h.v.called() != "" {
			h.Error("something was done")
		}
	})
}

func TestOneReplyEach(t *testing.T) {
	bubble(t, func(h *harness) {
		h.v.delay["api-key"] = time.Second
		a := h.agent("claude")
		req := proto.SecretsRequest{Program: "/usr/bin/gh", Secrets: map[string]proto.SecretRef{"K": {URL: "github.com", Field: "api-key"}}}
		a.send("1", req)
		a.send("2", req)
		a.send("1", req) // the id is in use
		a.failsWith("1", proto.BadRequest)
		a.send("2", proto.Cancel{})
		a.failsWith("2", proto.Cancelled)
		a.send("99", proto.Cancel{})
		if id, _ := want[proto.Result](a); id != "1" {
			h.Error(id)
		}
		a.quiet()
	})
}

func TestPing(t *testing.T) {
	bubble(t, func(h *harness) {
		p := h.connect()
		p.send("", proto.Hello{Protocol: 1, Role: proto.RoleBrowser, Browser: "brave"})
		want[proto.Welcome](p)
		want[proto.Approvals](p)
		time.Sleep(25 * time.Second)
		p.send("", proto.Pong{})
		if f := p.next(); f.Type != "closed" {
			h.Error(f)
		}
		// The pings at 40 and 60 s had no pong, the one at 80 s finds that out.
		if d := time.Since(start); d != 80*time.Second {
			h.Error(d)
		}
		q := h.browser("firefox") // answers
		time.Sleep(time.Hour)
		q.quiet()
	})
}

func TestSlowReaderHoldsNobodyUp(t *testing.T) {
	bubble(t, func(h *harness) {
		h.setRules(askAll)
		b := h.browser("firefox")
		stuck := h.connect()
		stuck.send("", proto.Hello{Protocol: 1, Role: proto.RoleBrowser, Browser: "chrome"})
		stuck.rw.r.CloseWithError(fmt.Errorf("x")) // as if it had crashed while we write
		a := h.agent("claude")
		a.send("1", proto.SecretsRequest{Program: "/usr/bin/gh", Secrets: map[string]proto.SecretRef{"K": {URL: "github.com"}}})
		_, m := want[proto.Approvals](b)
		b.send(m.Items[0].ID, proto.Answer{Decision: "refuse"})
		a.failsWith("1", proto.RefusedByUser)
	})
}

func (h *harness) askSignIn(a, b *peer, id, url string, tab int) proto.Approval {
	h.Helper()
	a.send(id, signIn(url))
	b.tabs("exact", at(tab, url))
	_, m := want[proto.Approvals](b)
	return m.Items[len(m.Items)-1]
}

func TestAsk(t *testing.T) {
	bubble(t, func(h *harness) {
		h.setRules(askAll)
		a, b, other := h.agent("claude"), h.browser("firefox"), h.browser("chrome")
		go func() { // the other browser has no such tab
			for f := range other.in {
				if f.Type == "find_tabs" {
					other.send(f.ID, proto.Tabs{Match: "none"})
				}
			}
		}()

		// Several accounts: the user picks, the agent does not hear of them.
		q := h.askSignIn(a, b, "1", "https://example.com", 1)
		if q.Agent != "claude" || q.Use != "sign_in" || q.Site != "example.com" || q.Program != "" || len(q.Accounts) != 2 ||
			q.Accounts[1] != (proto.Account{ID: "keepassxc:ex2", Account: "two", Name: "Example"}) || q.ExpiresAt != time.Now().Add(120*time.Second).UnixMilli() {
			t.Errorf("%+v", q)
		}
		if h.v.called() != "find" {
			t.Error("fetched before the answer: " + h.v.called())
		}
		b.send(q.ID, proto.Answer{Decision: "allow_once"})                              // which one?
		b.send(q.ID, proto.Answer{Decision: "allow_once", AccountID: "keepassxc:gh"})   // not offered
		b.send("a99", proto.Answer{Decision: "allow_once", AccountID: "keepassxc:ex2"}) // no such question
		b.quiet()                                                                       // none of these counts
		b.send(q.ID, proto.Answer{Decision: "allow_once", AccountID: "keepassxc:ex2"})  // this one does
		b.send(q.ID, proto.Answer{Decision: "refuse"})                                  // too late
		if _, m := want[proto.Approvals](b); len(m.Items) != 0 {
			t.Error(m)
		}
		op, _ := want[proto.Start](b)
		m := form(1, "username", "password")
		m.Origin, m.ActionOrigin = "https://example.com", "https://example.com"
		b.send(op, m)
		if _, f := want[proto.Fill](b); values(f) != "two test-second-one" {
			t.Error(values(f))
		}
		b.send(op, done("signed_in", ""))
		a.result("1", "signed_in", "")
		h.logged(`"account":"two","decision":"asked","answer":"yes","outcome":"signed_in"`)

		// Refused.
		q = h.askSignIn(a, b, "2", gh, 2)
		b.send(q.ID, proto.Answer{Decision: "refuse"})
		want[proto.Approvals](b)
		a.failsWith("2", proto.RefusedByUser)
		h.logged(`"decision":"asked","answer":"no","outcome":"refused_by_user"`)

		// Never writes a rule, which is used the next time.
		q = h.askSignIn(a, b, "3", gh, 2)
		b.send(q.ID, proto.Answer{Decision: "never"})
		want[proto.Approvals](b)
		a.failsWith("3", proto.RefusedByUser)
		calls := h.v.called()
		a.send("4", signIn(gh))
		b.tabs("exact", at(2, gh))
		a.failsWith("4", proto.DeniedByRule)
		if h.v.called() != calls {
			t.Error("never must not reach the vault")
		}
		b.send("r", proto.GetRules{})
		if _, r := want[proto.Rules](b); len(r.Rules) != 1 || r.Rules[0] != (proto.Rule{Agent: "claude", Site: "github.com", Use: "sign_in", Action: "never"}) {
			t.Error(r)
		}

		// Always.
		q = h.askSignIn(a, b, "5", "https://pin.org", 3)
		b.send(q.ID, proto.Answer{Decision: "allow_always"})
		want[proto.Approvals](b)
		op, _ = want[proto.Start](b)
		b.send(op, done("signed_in", ""))
		a.result("5", "signed_in", "")
		a.send("6", signIn("https://pin.org"))
		b.tabs("exact", at(3, "https://pin.org"))
		op, _ = want[proto.Start](b)
		b.send(op, done("signed_in", ""))
		a.result("6", "signed_in", "")

		// Nobody answers.
		h.askSignIn(a, b, "7", "https://example.com", 4)
		was := time.Now()
		a.failsWith("7", proto.NoAnswer)
		if d := time.Since(was); d != 120*time.Second {
			t.Error(d)
		}
		want[proto.Approvals](b)

		// Cancelled: the question goes away.
		h.askSignIn(a, b, "8", "https://example.com", 4)
		a.send("8", proto.Cancel{})
		a.failsWith("8", proto.Cancelled)
		if _, m := want[proto.Approvals](b); len(m.Items) != 0 {
			t.Error(m)
		}

		// The browser with the tab goes away.
		h.askSignIn(a, b, "9", "https://example.com", 4)
		b.close()
		a.result("9", "failed", "browser_gone")
	})
}

func command(refs map[string]proto.SecretRef) proto.SecretsRequest {
	return proto.SecretsRequest{Program: "/usr/bin/gh", Secrets: refs}
}

func TestSecrets(t *testing.T) {
	bubble(t, func(h *harness) {
		a := h.agent("codex")
		a.send("1", command(map[string]proto.SecretRef{
			"GH_TOKEN": {URL: "github.com", Account: "MO@example.com", Field: "api-key"}, "PW": {URL: gh}, "OTHER": {URL: "example.com", Account: "keepassxc:ex2"},
		}))
		_, r := want[proto.Result](a)
		var got proto.SecretsResult
		if err := r.Into(&got); err != nil || len(got.Values) != 3 || string(got.Values["GH_TOKEN"].Reveal()) != apiKey ||
			string(got.Values["PW"].Reveal()) != password || string(got.Values["OTHER"].Reveal()) != "test-second-one" {
			t.Errorf("%v", err)
		}
		ls := h.history()
		if len(ls) != 2 || !strings.HasSuffix(ls[0], `"agent":"codex","use":"command","site":"github.com","vault":"keepassxc","entry":"GitHub","account":"mo@example.com","decision":"rule","outcome":"released","program":"/usr/bin/gh","names":["GH_TOKEN","PW"]}`) {
			t.Error(strings.Join(ls, "\n"))
		}
	})
	for name, c := range map[string]struct {
		rules string
		refs  map[string]proto.SecretRef
		code  string
		calls string
	}{
		"never":                     {rule("*", "github.com", "command", "never"), map[string]proto.SecretRef{"A": {URL: "example.com"}, "B": {URL: "github.com"}}, proto.DeniedByRule, ""},
		"never beats a bad field":   {rule("*", "github.com", "command", "never"), map[string]proto.SecretRef{"B": {URL: "github.com", Field: "code"}}, proto.DeniedByRule, ""},
		"rules broken":              {"{", map[string]proto.SecretRef{"A": {URL: "github.com"}}, proto.RulesInvalid, ""},
		"no codes":                  {allowAll, map[string]proto.SecretRef{"A": {URL: "github.com", Field: "code"}}, proto.NoField, ""},
		"http":                      {allowAll, map[string]proto.SecretRef{"A": {URL: "http://github.com"}}, proto.NotHTTPS, ""},
		"no address":                {allowAll, map[string]proto.SecretRef{"A": {URL: "a b"}}, proto.BadRequest, ""},
		"never for another address": {strings.Replace(allowAll, `[{`, `[{"agent":"*","site":"hidden.org","use":"command","action":"never"},{`, 1), map[string]proto.SecretRef{"A": {URL: "example.com", Account: "one"}}, proto.DeniedByRule, "find"},
		"several":                   {allowAll, map[string]proto.SecretRef{"A": {URL: "example.com"}}, proto.AmbiguousAccount, "find"},
		"no entry":                  {allowAll, map[string]proto.SecretRef{"A": {URL: "none.org"}}, proto.NoEntry, "find"},
		"no field":                  {allowAll, map[string]proto.SecretRef{"A": {URL: "github.com", Field: "nope"}}, proto.NoField, "find nope"},
		"too short":                 {allowAll, map[string]proto.SecretRef{"A": {URL: "pin.org"}}, proto.SecretTooShort, "find password"},
		"asks, but no browser":      {askAll, map[string]proto.SecretRef{"A": {URL: "github.com"}}, proto.NoAnswer, "find"},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(h *harness) {
				h.setRules(c.rules)
				a := h.agent("codex")
				a.send("1", command(c.refs))
				a.failsWith("1", c.code)
				if h.v.called() != c.calls {
					t.Errorf("the vault saw %q", h.v.called())
				}
			})
		})
	}
	// A key typed where the site belongs must not end up in the history.
	bubble(t, func(h *harness) {
		a, u := h.agent("codex"), h.user()
		for i, key := range []string{"sk_live_0123456789", "ghp0123456789", "https://ghp0123456789/", "com"} {
			id := strconv.Itoa(i)
			a.send(id, command(map[string]proto.SecretRef{"A": {URL: key}}))
			a.failsWith(id, proto.BadRequest)
			u.send(id, proto.AddCode{URL: key, OTPAuth: vault.NewSecret([]byte("otpauth://totp/x?secret=JBSWY3DPEHPK3PXP"))})
			u.failsWith(id, proto.BadRequest)
		}
		if ls := h.history(); strings.Join(ls, "") != "" {
			t.Error(ls)
		}
	})
	// Without a record nothing is released.
	bubble(t, func(h *harness) {
		h.v.before = func(what string) {
			if what == "api-key" {
				h.blockHistory()
			}
		}
		a := h.agent("codex")
		a.send("1", command(map[string]proto.SecretRef{"A": {URL: "github.com", Field: "api-key"}}))
		a.failsWith("1", proto.Internal)
	})
}

func TestAskForSecrets(t *testing.T) {
	refs := map[string]proto.SecretRef{"A": {URL: "github.com", Field: "api-key"}, "B": {URL: "example.com"}}
	bubble(t, func(h *harness) {
		h.setRules(askAll)
		a, b := h.agent("codex"), h.browser("firefox")
		a.send("1", command(refs))
		_, m := want[proto.Approvals](b)
		if len(m.Items) != 2 || m.Items[0].Use != "command" || m.Items[0].Program != "/usr/bin/gh" || m.Items[1].Site != "example.com" {
			t.Fatalf("%+v", m)
		}
		// One refusal is enough and takes the other question away.
		b.send(m.Items[1].ID, proto.Answer{Decision: "refuse"})
		a.failsWith("1", proto.RefusedByUser)
		want[proto.Approvals](b)
		if _, m := want[proto.Approvals](b); len(m.Items) != 0 {
			t.Error(m)
		}
		if strings.Contains(h.v.called(), "api-key") {
			t.Error("fetched although refused")
		}

		a.send("2", command(refs))
		_, m = want[proto.Approvals](b)
		b.send(m.Items[1].ID, proto.Answer{Decision: "allow_once", AccountID: "keepassxc:ex1"})
		want[proto.Approvals](b)
		b.send(m.Items[0].ID, proto.Answer{Decision: "allow_once"})
		want[proto.Approvals](b)
		_, r := want[proto.Result](a)
		var got proto.SecretsResult
		r.Into(&got)
		if string(got.Values["A"].Reveal()) != apiKey || string(got.Values["B"].Reveal()) != "test-first-one" {
			t.Error("wrong values")
		}

		// The question stays when the last browser goes away.
		a.send("3", command(refs))
		want[proto.Approvals](b)
		b.close()
		synctest.Wait()
		u := h.user()
		u.send("1", proto.Questions{})
		_, r = want[proto.Result](u)
		var open proto.Approvals
		if r.Into(&open); len(open.Items) != 2 {
			t.Error(open)
		}
		a.send("3", proto.Cancel{})
		a.failsWith("3", proto.Cancelled)
	})
	bubble(t, func(h *harness) {
		h.setRules(askAll)
		a, b := h.agent("codex"), h.browser("firefox")
		one := map[string]proto.SecretRef{"A": {URL: "github.com"}}
		for i := range 5 {
			a.send(fmt.Sprint(i), command(one))
			want[proto.Approvals](b)
		}
		a.send("x", command(one))
		a.failsWith("x", proto.NoAnswer)
		b.quiet()
		for n := range 3 { // others still can, up to 20
			o := h.agent(fmt.Sprint("other", n))
			for i := range 5 {
				o.send(fmt.Sprint(i), command(one))
				want[proto.Approvals](b)
			}
		}
		o := h.agent("last")
		o.send("x", command(one))
		o.failsWith("x", proto.NoAnswer)
		b.quiet()
	})
}

// Keys of the same site and entry are one question that names them all.
func TestKeysOfOneSite(t *testing.T) {
	bubble(t, func(h *harness) {
		h.setRules(askAll)
		a, b := h.agent("codex"), h.browser("firefox")
		a.send("1", command(map[string]proto.SecretRef{
			"TOKEN": {URL: "github.com", Field: "api-key"}, "PW": {URL: gh + "/x"}, "C": {URL: "example.com", Account: "two"}, "D": {URL: "example.com"},
		}))
		_, m := want[proto.Approvals](b)
		if len(m.Items) != 3 || len(m.Items[0].Accounts) != 1 || len(m.Items[1].Accounts) != 2 {
			t.Fatalf("%+v", m)
		}
		if got := fmt.Sprint(m.Items[2].Keys); got != "[{PW password} {TOKEN api-key}]" {
			t.Error(got)
		}
		for i := range 3 {
			b.send(m.Items[i].ID, proto.Answer{Decision: "allow_once", AccountID: m.Items[i].Accounts[0].ID})
			want[proto.Approvals](b)
		}
		want[proto.Result](a)
		if n := len(h.history()); n != 1+3 { // and that the rules changed
			t.Error(h.history())
		}
	})
}

// A never that comes while the command waits for anything still counts.
func TestNeverWhileACommandWaits(t *testing.T) {
	const both = `{"version":1,"default":"ask","rules":[{"agent":"*","site":"github.com","use":"command",%s}]}`
	const allow, never, ask = `"program":"/usr/bin/gh","action":"allow"`, `"action":"never"`, `"action":"ask"`
	refs := map[string]proto.SecretRef{"A": {URL: "github.com", Field: "api-key"}, "B": {URL: "example.com", Account: "one"}}
	bubble(t, func(h *harness) {
		h.setRules(fmt.Sprintf(both, allow))
		a, b := h.agent("codex"), h.browser("firefox")
		a.send("1", command(refs))
		_, m := want[proto.Approvals](b)
		h.setRules(fmt.Sprintf(both, never))
		b.send(m.Items[0].ID, proto.Answer{Decision: "allow_once"})
		want[proto.Approvals](b)
		a.failsWith("1", proto.DeniedByRule)

		// Another address of the chosen entry.
		h.setRules(fmt.Sprintf(both, allow))
		a.send("2", command(refs))
		_, m = want[proto.Approvals](b)
		h.setRules(strings.Replace(fmt.Sprintf(both, allow), `[{`, `[{"agent":"*","site":"hidden.org","use":"command","action":"never"},{`, 1))
		b.send(m.Items[0].ID, proto.Answer{Decision: "allow_once"})
		want[proto.Approvals](b)
		a.failsWith("2", proto.DeniedByRule)

		// It comes while the vault works.
		h.setRules(allowAll)
		h.v.delay["api-key"] = 2 * time.Second
		a.send("3", command(refs))
		time.Sleep(time.Second)
		h.setRules(fmt.Sprintf(both, never))
		a.failsWith("3", proto.DeniedByRule)

		// Allow turned into ask: the user is asked before anything goes out.
		h.setRules(fmt.Sprintf(both, allow))
		a.send("4", command(map[string]proto.SecretRef{"A": {URL: "github.com", Field: "api-key"}}))
		time.Sleep(time.Second)
		h.setRules(fmt.Sprintf(both, ask))
		_, m = want[proto.Approvals](b)
		b.send(m.Items[0].ID, proto.Answer{Decision: "refuse"})
		want[proto.Approvals](b)
		a.failsWith("4", proto.RefusedByUser)
	})
}

func TestAddressesOfAnEntry(t *testing.T) {
	never := strings.Replace(allowAll, `[{`, `[{"agent":"*","site":"hidden.org","use":"command","action":"never"},{`, 1)
	for name, c := range map[string]struct {
		url, rules string
		denied     bool
	}{
		"trailing dot":               {"https://hidden.org./x", never, true},
		"other scheme":               {"ssh://git@hidden.org", never, true},
		"unreadable":                 {`^https://.*\.example$`, never, true},
		"unreadable, but no never":   {`^https://.*\.example$`, allowAll, false},
		"empty":                      {"", never, false},
		"harmless":                   {"https://fine.org", never, false},
		"harmless and default never": {"https://fine.org", strings.Replace(never, `"ask"`, `"never"`, 1), false},
	} {
		bubble(t, func(h *harness) {
			h.v.entries[0].URLs = append(h.v.entries[0].URLs, c.url)
			h.setRules(c.rules)
			a := h.agent("codex")
			a.send("1", command(map[string]proto.SecretRef{"A": {URL: "github.com", Field: "api-key"}}))
			if c.denied {
				a.failsWith("1", proto.DeniedByRule)
				if h.v.called() != "find" {
					t.Error(name, h.v.called())
				}
			} else if f := a.next(); f.Type != "result" {
				t.Errorf("%s: %+v", name, f.Message)
			}
		})
	}
}

// The sign-in and the reply about the unsaved rule come from different
// goroutines. Both must arrive, but either can reach the browser first.
func startWithRuleError(t *testing.T, b *peer, id string) string {
	t.Helper()
	start, failure := b.next(), b.next()
	if _, ok := start.Message.(*proto.Error); ok {
		start, failure = failure, start
	}
	if _, ok := start.Message.(proto.Start); !ok {
		t.Fatalf("got %s, want start", start.Type)
	}
	e, ok := failure.Message.(*proto.Error)
	if !ok || failure.ID != id || e.Code != proto.BadRequest || e.Message != proto.NewError(proto.BadRequest).Message {
		t.Fatalf("got %s %v, want %s bad request", failure.ID, failure.Message, id)
	}
	return start.ID
}

// Always and Never either write a rule that works, or the browser hears of it.
func TestAnswersWithRules(t *testing.T) {
	bubble(t, func(h *harness) {
		const site = "https://netlify.app" // anybody can own a site below it
		h.v.entries = append(h.v.entries, vault.Entry{ID: "nl", Name: "N", URLs: []string{site}})
		h.setRules(askAll)
		a, b := h.agent("claude"), h.browser("firefox")
		q := h.askSignIn(a, b, "1", site, 1)
		if q.Always {
			t.Error("offers a rule that cannot be")
		}
		b.send(q.ID, proto.Answer{Decision: "allow_always"})
		want[proto.Approvals](b)
		op := startWithRuleError(t, b, q.ID) // it counts this once
		b.send(op, done("signed_in", ""))
		a.result("1", "signed_in", "")

		q = h.askSignIn(a, b, "2", site, 1)
		b.send(q.ID, proto.Answer{Decision: "never"})
		want[proto.Approvals](b)
		a.failsWith("2", proto.RefusedByUser)
		a.send("3", signIn(site))
		b.tabs("exact", at(1, site))
		a.failsWith("3", proto.DeniedByRule)

		// A wider ask is in the way.
		h.setRules(strings.Replace(rule("*", "github.com", "*", "ask"), `[{`, `[{"agent":"claude","site":"example.com","use":"sign_in","action":"ask"},{`, 1))
		if q = h.askSignIn(a, b, "4", gh, 2); q.Always {
			t.Error("offers a rule that would not help")
		}
		b.send(q.ID, proto.Answer{Decision: "allow_always"})
		want[proto.Approvals](b)
		op = startWithRuleError(t, b, q.ID)
		b.send(op, done("signed_in", ""))
		a.result("4", "signed_in", "")
		if set, err := h.s.rules(); err != nil || len(set.Rules) != 2 {
			t.Error("wrote a rule that does nothing", err)
		}
		if q = h.askSignIn(a, b, "5", "https://example.com", 2); !q.Always { // it would replace its own ask
			t.Error("does not offer a rule that helps")
		}

		// The rule cannot be written.
		os.Remove(paths.Rules())
		os.Symlink(filepath.Join(h.home, "no such folder", "rules.json"), paths.Rules())
		b.send(q.ID, proto.Answer{Decision: "never"})
		want[proto.Approvals](b)
		b.failsWith(q.ID, proto.Internal)
		a.failsWith("5", proto.RefusedByUser)
	})
}

// Nothing that a vault or an agent names can make the list of questions too
// long to be sent.
func TestLongNames(t *testing.T) {
	bubble(t, func(h *harness) {
		long := strings.Repeat("ä", 700_000)
		h.v.entries[0].Name = long
		h.setRules(askAll)
		a, b := h.agent("codex"), h.browser("firefox")
		a.send("1", command(map[string]proto.SecretRef{"A": {URL: "github.com"}}))
		_, m := want[proto.Approvals](b)
		if n := len([]rune(m.Items[0].Accounts[0].Name)); n != 256 {
			t.Error(n)
		}
		b.send(m.Items[0].ID, proto.Answer{Decision: "refuse"})
		want[proto.Approvals](b)
		a.failsWith("1", proto.RefusedByUser)
		if n := len(h.history()[0]); n > 2000 {
			t.Error("history line of", n)
		}
		// Even so it can be too long: then this request fails, not the others.
		h.v.entries[0].ID = long
		a.send("2", command(map[string]proto.SecretRef{"A": {URL: "github.com"}}))
		a.failsWith("2", proto.Internal)
		b.quiet()
		h.setRules(allowAll)
		h.v.entries = append(h.v.entries, vault.Entry{ID: "2", URLs: []string{gh}})
		a.send("3", command(map[string]proto.SecretRef{"A": {URL: "github.com"}}))
		a.failsWith("3", proto.Internal) // the list of accounts
	})
}

func TestRules(t *testing.T) {
	bubble(t, func(h *harness) {
		h.setRules(askAll)
		b := h.browser("firefox")
		r := proto.Rule{Agent: "claude", Site: "github.com", Use: "sign_in", Action: "allow"}
		b.send("1", proto.PutRule{Rule: r})
		if id, got := want[proto.Rules](b); id != "1" || got.Default != "ask" || len(got.Rules) != 1 || got.Rules[0] != r {
			t.Error(got)
		}
		h.logged(`"use":"rules","outcome":"changed","via":"browser","rule":{"agent":"claude","site":"github.com","use":"sign_in","action":"allow"}`)
		bad := r
		bad.Site = "co.uk"
		b.send("2", proto.PutRule{Rule: bad})
		b.failsWith("2", proto.BadRequest)
		n := len(h.history())
		b.send("3", proto.DeleteRule{Rule: bad}) // is not there
		want[proto.Rules](b)
		if len(h.history()) != n {
			t.Error("recorded a change that was none")
		}
		b.send("4", proto.DeleteRule{Rule: r})
		if _, got := want[proto.Rules](b); len(got.Rules) != 0 {
			t.Error(got)
		}
		h.logged(`"removed":true`)

		// The user edits the file: noticed at the next use.
		h.setRules("{")
		b.send("5", proto.GetRules{})
		b.failsWith("5", proto.RulesInvalid)
		h.logged(`"use":"rules","outcome":"changed","via":"file"}`)
		n = len(h.history())
		b.send("6", proto.PutRule{Rule: r})
		b.failsWith("6", proto.RulesInvalid)
		if len(h.history()) != n {
			t.Error("noticed twice")
		}
	})
}

func TestCheckCode(t *testing.T) {
	bubble(t, func(h *harness) {
		u := h.user()
		req := proto.CheckCode{URL: gh}
		h.notByHand = true
		u.send("1", req)
		u.failsWith("1", proto.NotByHand)
		h.notByHand, h.far = false, true
		u.send("2", req)
		u.failsWith("2", proto.NotByHand)
		h.far = false
		u.send("3", proto.CheckCode{URL: "http://example.com"})
		u.failsWith("3", proto.BadRequest)
		if h.v.called() != "" {
			t.Fatal("invalid checks reached the vault")
		}
		u.send("4", req)
		_, reply := want[proto.Result](u)
		if string(reply.Body) != "{}" || h.v.called() != "find code" {
			t.Fatal("the check must only request the code and return an empty result")
		}
		h.logged(`"use":"check_code","site":"github.com","vault":"keepassxc","outcome":"ready"`)
		u.send("5", proto.CheckCode{URL: "example.com"})
		u.failsWith("5", proto.AmbiguousAccount)
		u.send("6", proto.CheckCode{URL: "example.com", Account: "one"})
		u.failsWith("6", proto.NoField)
		h.v.fail("code", vault.ErrLocked)
		u.send("7", req)
		u.failsWith("7", proto.VaultLocked)
	})
}

func TestAddCodeRequiresAnEmptyField(t *testing.T) {
	v := newVault()
	bubble(t, func(h *harness) {
		u := h.user()
		add := func(id, text string) {
			u.send(id, proto.AddCode{URL: "example.com", Account: "one", OTPAuth: vault.NewSecret([]byte(text))})
		}
		add("1", seed+"&period=broken")
		u.failsWith("1", proto.BadRequest)
		v.fail("code", vault.ErrLocked)
		add("2", seed)
		u.failsWith("2", proto.VaultLocked)
		if v.stored != "" || v.called() != "find code" {
			t.Error("write attempted without confirming an empty code field")
		}
	}, fullVault{v})
}

func TestUserCommands(t *testing.T) {
	v := newVault()
	full, plain := fullVault{v}, newVault()
	plain.name = "plain"
	plain.entries = []vault.Entry{{ID: "x", Name: "X", URLs: []string{"https://x.org"}}, {ID: "gh", Name: "Second", Username: "second", URLs: []string{gh}}}
	v.fields["ex1"][vault.Code] = ""
	bubble(t, func(h *harness) {
		u := h.user()
		h.browser("firefox")
		u.send("1", proto.StatusRequest{})
		_, r := want[proto.Result](u)
		var st proto.Status
		if r.Into(&st); st.Version != "0.1.0" || len(st.Browsers) != 1 || st.Browsers[0].Browser != "firefox" || !st.Rules.OK || st.Rules.Count != 2 ||
			len(st.Providers) != 2 || st.Providers[1] != (proto.ProviderState{Name: "plain", State: "ready"}) {
			t.Errorf("%+v", st)
		}
		ok := func(id string, parts ...string) {
			h.Helper()
			if got, _ := want[proto.Result](u); got != id {
				h.Error(got)
			}
			h.logged(parts...)
		}
		u.send("2", proto.Pair{Provider: "keepassxc"})
		ok("2", `"use":"pair","vault":"keepassxc","outcome":"paired"`)
		u.send("3", proto.Pair{Provider: "plain"})
		u.failsWith("3", proto.BadRequest)
		u.send("4", proto.Unlock{Provider: "keepassxc", Secret: vault.NewSecret([]byte(master))})
		ok("4", `"use":"unlock","vault":"keepassxc","outcome":"unlocked"`)
		u.send("5", proto.Unlock{Provider: "nobody", Secret: vault.NewSecret([]byte(master))})
		u.failsWith("5", proto.BadRequest)

		add := func(id, url, account, otp string) {
			u.send(id, proto.AddCode{URL: url, Account: account, OTPAuth: vault.NewSecret([]byte(otp))})
		}
		add("6", "example.com", "one", seed)
		ok("6", `"use":"add_code","site":"example.com","vault":"keepassxc","entry":"Example","outcome":"stored"`)
		if v.stored != seed {
			t.Error("not stored")
		}
		add("7", "example.com", "", seed)
		u.failsWith("7", proto.AmbiguousAccount)
		add("8", "github.com", "mo@example.com", seed)
		u.failsWith("8", proto.CodeExists)
		add("9", "x.org", "", seed)
		if e := u.failsWith("9", proto.ManualStep); e.Vault != "plain" || e.Name != "X" {
			t.Error(e)
		}
		add("10", "x.org", "", "otpauth://hotp/x?secret=JBSWY3DPEHPK3PXP")
		u.failsWith("10", proto.BadRequest)
		add("11", "none.org", "", seed)
		u.failsWith("11", proto.NoEntry)

		// Both providers were asked, one is locked: that does not hide the
		// entry of the other.
		v.fail("find", vault.ErrLocked)
		add("12", "x.org", "", seed)
		u.failsWith("12", proto.ManualStep)
		add("13", "none.org", "", seed)
		u.failsWith("13", proto.VaultLocked)

		u.send("14", proto.Stop{})
		want[proto.Result](u)
		synctest.Wait()
		if !h.quit.Load() {
			t.Error("not stopped")
		}
	}, full, plain)
}

func TestIdle(t *testing.T) {
	bubble(t, func(h *harness) {
		u := h.user()
		time.Sleep(time.Hour)
		if h.quit.Load() {
			t.Fatal("ended with a connection open")
		}
		u.close()
		time.Sleep(5*time.Minute - time.Second)
		if h.quit.Load() {
			t.Fatal("too early")
		}
		time.Sleep(2 * time.Second)
		if !h.quit.Load() {
			t.Error("did not end")
		}
	})
	v := newVault()
	v.key = true
	bubble(t, func(h *harness) {
		time.Sleep(24 * time.Hour)
		if h.quit.Load() {
			t.Error("ended with a key in memory")
		}
	}, fullVault{v})
}

func TestConfig(t *testing.T) {
	good := `{"version":1,"providers":[{"name":"keepassxc"},{"name":"1password","command":"/usr/bin/op","vaults":["Agents"]},{"name":"bitwarden","command":"/usr/local/bin/bw"}]}`
	if ps, policy, err := parseConfig([]byte(good)); err != nil || policy != (browserPolicy{}) || len(ps) != 3 || ps[1].Name() != "1password" {
		t.Error(ps, err)
	}
	for c, want := range map[string]bool{`{"version":1,"answers":"terminal"}`: true, `{"version":1,"answers":"browser"}`: false, `{"version":1}`: false} {
		if ps, policy, err := parseConfig([]byte(c)); err != nil || policy != (browserPolicy{terminal: want}) || len(ps) != 1 || ps[0].Name() != "keepassxc" {
			t.Error(c, ps, policy, err)
		}
	}
	for c, want := range map[string]browserPolicy{
		`{"version":1,"sign_in_tabs":"private","answers":"terminal"}`: {terminal: true, privateOnly: true},
		`{"version":1,"sign_in_tabs":"any"}`:                          {},
	} {
		if _, policy, err := parseConfig([]byte(c)); err != nil || policy != want {
			t.Error(c, policy, err)
		}
	}
	t.Setenv("YGG_HOME", t.TempDir())
	os.WriteFile(filepath.Join(paths.Config(), "config.json"), []byte(`{"version":1,"answers":"termial"}`), 0o600)
	if ps, policy := configured(); !policy.terminal || ps[0].Name() != "config.json" {
		t.Error("a mistake lets browsers answer")
	}
	for _, bad := range []string{
		`{"version":1,"sign_in_tabs":"privte"}`, `{"version":1,"sign_in_tabs":null}`, `{"version":1,"sign_in_tabs":""}`, `{"version":1,"sign_in_tabs":true}`,
		``, `{}`, `{"version":1,"answers":"yes"}`, `{"version":2,"providers":[]}`, `{"version":1,"x":1}`, good + "x",
		`{"version":1,"providers":[{"name":"bitwarden","command":"bw"}]}`, `{"version":1,"providers":[{"name":"bitwarden"}]}`,
		`{"version":1,"providers":[{"name":"1password","command":"/op"}]}`, `{"version":1,"providers":[{"name":"1password","command":"/op","vaults":["-x"]}]}`,
		`{"version":1,"providers":[{"name":"keepassxc"},{"name":"keepassxc"}]}`, `{"version":1,"providers":[{"name":"other","command":"/x"}]}`,
	} {
		if _, _, err := parseConfig([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

// Only the named program gets a key without a question, and nothing that runs
// what it is given ever does.
func TestPrograms(t *testing.T) {
	refs := map[string]proto.SecretRef{"A": {URL: "github.com", Field: "api-key"}}
	bubble(t, func(h *harness) {
		// Model a system-owned folder. A real /opt can belong to the runner,
		// and even a read-only temporary folder belongs to the test user.
		const tool, other = "/system-tools/tool", "/system-tools/other"
		replaceable := h.s.replaceable
		h.s.replaceable = func(path string) bool {
			return filepath.Dir(path) != "/system-tools" && replaceable(path)
		}
		a, b := h.agent("claude"), h.browser("firefox")
		ask := func(id, path string, inline bool) proto.Approval {
			h.Helper()
			a.send(id, proto.SecretsRequest{Program: path, Inline: inline, Secrets: refs})
			_, m := want[proto.Approvals](b)
			return m.Items[0]
		}
		refuse := func(id string, q proto.Approval) {
			h.Helper()
			b.send(q.ID, proto.Answer{Decision: "refuse"})
			want[proto.Approvals](b)
			a.failsWith(id, proto.RefusedByUser)
		}
		a.send("1", proto.SecretsRequest{Program: "/usr/bin/gh", Secrets: refs})
		want[proto.Result](a)
		refuse("2", ask("2", "/tmp/gh", false))
		a.send("3", proto.SecretsRequest{Program: "gh", Secrets: refs})
		a.failsWith("3", proto.BadRequest)

		// Said by the client, and noticed by us although it was not said.
		for i, path := range []string{"/usr/bin/gh", "/usr/bin/python3"} {
			q := ask("4", path, i == 0)
			if !q.Inline || q.Always || q.Program != path {
				t.Errorf("%+v", q)
			}
			refuse("4", q)
			h.logged(`"program":"` + path + `","inline":true`)
		}
		// Always for it counts once, and writes nothing.
		q := ask("5", "/usr/bin/bash", true)
		before, _ := os.ReadFile(paths.Rules())
		b.send(q.ID, proto.Answer{Decision: "allow_always"})
		want[proto.Approvals](b)
		b.failsWith(q.ID, proto.BadRequest)
		want[proto.Result](a)
		if after, _ := os.ReadFile(paths.Rules()); string(after) != string(before) {
			t.Error("a rule for a shell")
		}

		// Always names the program, Never does not.
		q = ask("6", tool, false)
		if !q.Always || q.Inline {
			t.Errorf("%+v", q)
		}
		b.send(q.ID, proto.Answer{Decision: "allow_always"})
		want[proto.Approvals](b)
		want[proto.Result](a)
		h.logged(`"decision":"asked","answer":"yes","outcome":"released","program":"` + tool + `"`)
		a.send("7", proto.SecretsRequest{Program: tool, Secrets: refs})
		want[proto.Result](a)
		q = ask("8", other, false)
		b.send(q.ID, proto.Answer{Decision: "never"})
		want[proto.Approvals](b)
		a.failsWith("8", proto.RefusedByUser)
		calls := h.v.called()
		for _, path := range []string{tool, other, "/usr/bin/gh"} {
			a.send("9", proto.SecretsRequest{Program: path, Secrets: refs})
			a.failsWith("9", proto.DeniedByRule)
		}
		if h.v.called() != calls {
			t.Error("never must not reach the vault")
		}
	})
}

// A browser that a program controls, or any if the settings say so, can sign
// in but not decide.
func TestBrowserThatMayNotAnswer(t *testing.T) {
	for _, why := range []string{proto.RemoteControlled, proto.TerminalOnly} {
		bubble(t, func(h *harness) {
			h.setRules(askAll)
			h.refusal = why
			c := h.connect()
			c.role = proto.RoleBrowser
			c.send("", proto.Hello{Protocol: 1, Role: proto.RoleBrowser, Browser: "chromium"})
			if _, w := want[proto.Welcome](c); w.MayAnswer == nil || *w.MayAnswer || w.Reason != why {
				t.Errorf("%+v", w)
			}
			want[proto.Approvals](c)
			h.refusal = ""
			free := h.connect()
			free.role = proto.RoleBrowser
			free.send("", proto.Hello{Protocol: 1, Role: proto.RoleBrowser, Browser: "firefox"})
			if _, w := want[proto.Welcome](free); w.MayAnswer == nil || !*w.MayAnswer || w.Reason != "" {
				t.Errorf("%+v", w)
			}
			want[proto.Approvals](free)

			u, a := h.user(), h.agent("claude")
			u.send("1", proto.StatusRequest{})
			_, r := want[proto.Result](u)
			var st proto.Status
			if r.Into(&st); st.Browsers[0].MayAnswer || !st.Browsers[1].MayAnswer {
				t.Errorf("%+v", st.Browsers)
			}

			a.send("1", signIn(gh))
			c.tabs("exact", at(42, gh))
			free.tabs("none")
			_, m := want[proto.Approvals](c) // it may show the question
			want[proto.Approvals](free)
			id := m.Items[0].ID
			before, _ := os.ReadFile(paths.Rules())
			for _, d := range []string{"allow_once", "allow_always", "refuse", "never"} {
				c.send(id, proto.Answer{Decision: d})
				c.failsWith(id, why)
			}
			rule := proto.Rule{Agent: "claude", Site: "github.com", Use: "sign_in", Action: "allow"}
			c.send("r1", proto.PutRule{Rule: rule})
			c.failsWith("r1", why)
			c.send("r2", proto.DeleteRule{Rule: rule})
			c.failsWith("r2", why)
			c.send("mode", proto.SignIns{Mode: "allow"})
			c.failsWith("mode", why)
			if after, _ := os.ReadFile(paths.Rules()); string(after) != string(before) {
				t.Error("the rules changed")
			}
			c.send("r3", proto.GetRules{})
			want[proto.Rules](c)
			a.quiet()

			// The user answers elsewhere, and the sign-in goes on in it.
			free.send(id, proto.Answer{Decision: "allow_once"})
			want[proto.Approvals](free)
			want[proto.Approvals](c)
			op, _ := want[proto.Start](c)
			c.send(op, form(1, "password"))
			want[proto.Fill](c)
			c.send(op, done("signed_in", ""))
			a.result("1", "signed_in", "")
		})
	}
}

// ygg approve.
func TestAnswersOfAUser(t *testing.T) {
	bubble(t, func(h *harness) {
		h.setRules(askAll)
		u, a := h.user(), h.agent("claude")
		ask := func() proto.Approval {
			h.Helper()
			synctest.Wait()
			u.send("1", proto.Questions{})
			id, r := want[proto.Result](u)
			var m proto.Approvals
			if r.Into(&m); id != "1" || len(m.Items) != 1 {
				h.Fatalf("%s %+v", id, m)
			}
			return m.Items[0]
		}
		reply := func(q string) (out proto.AnswerResult) {
			h.Helper()
			id, r := want[proto.Result](u)
			if r.Into(&out); id != q {
				h.Error(id)
			}
			return out
		}
		refs := map[string]proto.SecretRef{"A": {URL: "example.com"}}
		req := proto.SecretsRequest{Program: "/usr/bin/gh", Secrets: refs}
		a.send("1", req) // no browser is there
		q := ask()
		u.send(q.ID, proto.Answer{Decision: "allow_once"}) // which account?
		u.failsWith(q.ID, proto.QuestionClosed)
		u.send(q.ID, proto.Answer{Decision: "allow_always", AccountID: q.Accounts[0].ID})
		if out := reply(q.ID); out.RuleError != "" {
			t.Error(out)
		}
		want[proto.Result](a)
		u.send(q.ID, proto.Answer{Decision: "refuse"})
		u.failsWith(q.ID, proto.QuestionClosed)
		if set, _ := h.s.rules(); len(set.Rules) != 1 || set.Rules[0].Program != "/usr/bin/gh" {
			t.Error(set)
		}

		// Always where it cannot be.
		req.Program, req.Inline = "/usr/bin/sh", true
		a.send("2", req)
		q = ask()
		u.send(q.ID, proto.Answer{Decision: "allow_always", AccountID: q.Accounts[0].ID})
		if out := reply(q.ID); out.RuleError != proto.BadRequest {
			t.Error(out)
		}
		want[proto.Result](a)

		// Not open to an agent.
		a.send("3", proto.Questions{})
		a.failsWith("3", proto.NotAllowed)
		a.send("a9", proto.Answer{Decision: "allow_once"})
		a.failsWith("a9", proto.NotAllowed)
	})
}

func TestReplaceableAndUnreadablePrograms(t *testing.T) {
	refs := map[string]proto.SecretRef{"A": {URL: "github.com", Field: "api-key"}}
	bubble(t, func(h *harness) {
		h.setRules(askAll)
		mine := filepath.Join(h.home, "deploy")
		os.WriteFile(mine, []byte("#!/bin/sh\n"), 0o700)
		a, b := h.agent("claude"), h.browser("firefox")
		for i, req := range []proto.SecretsRequest{{Program: "/opt/tool", Replaceable: true, Secrets: refs}, {Program: mine, Secrets: refs}} {
			id := fmt.Sprint(i)
			a.send(id, req)
			_, m := want[proto.Approvals](b)
			q := m.Items[0]
			if !q.Replaceable || q.Always || q.Inline {
				t.Errorf("%+v", q)
			}
			b.send(q.ID, proto.Answer{Decision: "allow_always"})
			want[proto.Approvals](b)
			b.failsWith(q.ID, proto.BadRequest)
			want[proto.Result](a)
		}
		// A rule by hand counts.
		h.setRules(strings.Replace(rule("claude", "github.com", "command", "allow"), `"action"`, `"program":"`+mine+`","action"`, 1))
		a.send("5", proto.SecretsRequest{Program: mine, Secrets: refs})
		want[proto.Result](a)

		for _, path := range []string{"/usr/bin/g\u202eh", "/usr/bin/gh\nx", "/usr/bin/a  b", "/usr/bin/\u3164gh"} {
			a.send("6", proto.SecretsRequest{Program: path, Secrets: refs})
			a.failsWith("6", proto.BadRequest)
		}
	})
}

// A surface signs in on its own tabs only. It hears of no question, cannot
// answer or touch the rules, and what an agent may do in a browser it may not
// do through a surface before the user has said so.
func TestSurface(t *testing.T) {
	bubble(t, func(h *harness) { // the rules allow every agent
		connect := func(agent, name string) *peer {
			p := h.connect()
			p.role = proto.RoleBrowser // it gets fill
			p.send("", proto.Hello{Protocol: 1, Role: proto.RoleSurface, Agent: agent, Browser: name, Version: "0.1.0"})
			if _, w := want[proto.Welcome](p); w.MayAnswer != nil {
				t.Error("may answer?")
			}
			go func() {
				for {
					select {
					case <-time.After(pingTime):
						p.raw(`{"type":"pong"}`)
					case <-p.stop:
						return
					}
				}
			}()
			return p
		}
		surf := connect("claude", "agentsurf")
		r := proto.Rule{Agent: "claude", Through: "agentsurf", Site: "github.com", Use: "sign_in", Action: "allow"}
		for _, m := range []proto.Message{proto.Answer{Decision: "allow_once"}, proto.GetRules{}, proto.PutRule{Rule: r}, proto.DeleteRule{Rule: r}, proto.StatusRequest{},
			proto.Questions{}, proto.Stop{}, proto.SecretsRequest{Program: "/usr/bin/gh", Secrets: map[string]proto.SecretRef{"A": {URL: "github.com"}}}} {
			surf.send("9", m)
			surf.failsWith("9", proto.NotAllowed)
		}
		a := h.agent("claude")
		a.send("1", signIn(gh))
		a.failsWith("1", proto.NoBrowser)

		// Although claude is allowed in browsers.
		b := h.browser("firefox")
		ask := func(id string) proto.Approval {
			h.Helper()
			surf.send(id, signIn(gh))
			surf.tabs("exact", at(7, gh))
			_, m := want[proto.Approvals](b)
			return m.Items[0]
		}
		q := ask("1")
		if q.Agent != "claude" || q.Through != "agentsurf" || !q.Always {
			t.Errorf("%+v", q)
		}
		if h.v.called() != "find" {
			t.Error(h.v.called())
		}
		b.send(q.ID, proto.Answer{Decision: "allow_once"})
		want[proto.Approvals](b)
		op, _ := want[proto.Start](surf)
		surf.send(op, form(1, "username", "password"))
		if _, f := want[proto.Fill](surf); string(f.Values.Password.Reveal()) != password {
			t.Error("wrong password")
		}
		surf.send(op, done("needs_user", "text_message"))
		surf.result("1", "needs_user", "text_message")
		h.logged(`"agent":"claude","use":"sign_in","site":"github.com","browser":"agentsurf"`)

		// Going on after a pause works as in a browser.
		surf.send("2", signIn(gh))
		surf.tabs("exact", at(7, gh))
		op, _ = want[proto.Start](surf)
		surf.send(op, form(1, "code"))
		want[proto.Fill](surf)
		surf.send(op, done("signed_in", ""))
		surf.result("2", "signed_in", "")

		// Always writes both names, and is good for this surface alone.
		q = ask("3")
		b.send(q.ID, proto.Answer{Decision: "allow_always"})
		want[proto.Approvals](b)
		op, _ = want[proto.Start](surf)
		surf.send(op, done("signed_in", ""))
		surf.result("3", "signed_in", "")
		if set, _ := h.s.rules(); set.Rules[len(set.Rules)-1] != r {
			t.Error(set.Rules)
		}
		h.logged(`"browser":"agentsurf"`)
		surf.send("4", signIn(gh))
		surf.tabs("exact", at(7, gh))
		op, _ = want[proto.Start](surf)
		surf.send(op, done("signed_in", ""))
		surf.result("4", "signed_in", "")
		other := connect("claude", "othersurf")
		other.send("1", signIn(gh))
		other.tabs("exact", at(7, gh))
		if _, m := want[proto.Approvals](b); m.Items[0].Through != "othersurf" {
			t.Errorf("%+v", m)
		}
		other.send("1", proto.Cancel{})
		other.failsWith("1", proto.Cancelled)
		want[proto.Approvals](b)
		surf.quiet()

		// A choice of its own tabs, and nobody else can use it.
		surf.send("5", signIn(gh))
		surf.tabs("exact", at(7, gh), at(8, gh))
		e := surf.failsWith("5", proto.AmbiguousTab)
		if e.Tabs[0].Browser != "agentsurf" || strings.HasPrefix(e.Tabs[0].Choice, "-") {
			t.Error(e.Tabs)
		}
		a.send("5", proto.SignIn{URL: gh, Choice: e.Tabs[1].Choice})
		a.failsWith("5", proto.NoTab)
		surf.send("6", proto.SignIn{URL: gh, Choice: e.Tabs[1].Choice})
		surf.tabs("origin", at(8, gh))
		op, s := want[proto.Start](surf)
		if s.TabID != 8 {
			t.Error(s)
		}
		surf.send(op, done("signed_in", ""))
		surf.result("6", "signed_in", "")

		// Never for the agent holds here, too, before the vault.
		h.setRules(strings.Replace(allowAll, `[{`, `[{"agent":"claude","site":"github.com","use":"*","action":"never"},{"agent":"claude","through":"agentsurf","site":"github.com","use":"sign_in","action":"allow"},{`, 1))
		calls := h.v.called()
		surf.send("7", signIn(gh))
		surf.tabs("exact", at(7, gh))
		surf.failsWith("7", proto.DeniedByRule)
		if h.v.called() != calls {
			t.Error("the vault was asked")
		}

		// A name alone must not inherit the browser default. Only a protected
		// terminal or the desktop may connect an installation, and revocation reaches a live tab.
		h.setRules(`{"version":1,"default":"ask","allow_browser_sign_ins":true}`)
		u := h.user()
		keyed := signIn(gh)
		keyed.SurfaceKey = strings.Repeat("ab", 32)
		keyed.ReportWait = true
		surf.send("pair", keyed)
		keyed.ReportWait = false
		surf.tabs("exact", at(7, gh))
		if id, wait := want[proto.OwnerWait](surf); id != "pair" || wait.MS != 120000 {
			t.Fatal("missing approval deadline")
		}
		if _, a := want[proto.Approvals](b); len(a.Items) != 0 {
			t.Fatal("connection exposed to browser")
		}
		u.send("q", proto.Questions{Connections: true})
		_, result := want[proto.Result](u)
		var open proto.Approvals
		if result.Into(&open) != nil || len(open.Items) != 1 || open.Items[0].Use != "connect" {
			t.Fatal(open)
		}
		id := open.Items[0].ID
		d := h.s.window.Controls
		if qs := d.Pending(); len(qs) != 1 || qs[0].ID != id || !h.s.window.Alert.Load() {
			t.Fatal("window missed connection")
		}
		restricted := desktop{h.s, true}
		if len(restricted.Pending()) != 0 || restricted.Answer(id, proto.Answer{Decision: "connect"}) == nil {
			t.Fatal("terminal-only setting ignored")
		}
		h.notByHand = true
		u.send(id, proto.Answer{Decision: "connect"})
		u.failsWith(id, proto.NotByHand)
		h.notByHand = false
		u.send(id, proto.Answer{Decision: "connect"})
		want[proto.Result](u)
		want[proto.Approvals](b)
		if id, wait := want[proto.OwnerWait](surf); id != "pair" || wait.MS != 0 {
			t.Fatal("approval wait did not end")
		}
		op, _ = want[proto.Start](surf)
		surf.send(op, done("signed_in", ""))
		paired := surf.result("pair", "signed_in", "")
		if paired.Profile == nil {
			t.Fatal("missing profile")
		}
		check := proto.SurfaceAccess{SurfaceKey: keyed.SurfaceKey, URL: gh, Revision: paired.Profile.Revision}
		surf.send("read", check)
		want[proto.Result](surf)
		h.setRules(`{"version":1,"default":"ask","allow_browser_sign_ins":true,"rules":[{"agent":"claude","site":"example.org","use":"sign_in","through":"agentsurf","action":"allow"}]}`)
		surf.send("unrelated", check)
		want[proto.Result](surf)
		h.setRules(`{"version":1,"default":"ask","allow_browser_sign_ins":true,"rules":[{"agent":"claude","site":"github.com","use":"sign_in","action":"never"}]}`)
		surf.send("blocked", check)
		surf.failsWith("blocked", proto.DeniedByRule)
		h.setRules(`{"version":1,"default":"ask","allow_browser_sign_ins":true}`)
		// Removing an explicit redirect-host allow invalidates the profile
		// even when the fallback would still allow the initial host.
		h.setRules(`{"version":1,"default":"ask","allow_browser_sign_ins":true,"rules":[{"agent":"claude","site":"auth.github.com","use":"sign_in","through":"agentsurf","action":"allow"}]}`)
		digest, err := os.ReadFile(paths.AgentSurf())
		if err != nil {
			h.Fatal(err)
		}
		c := &conn{hello: proto.Hello{Agent: "claude", Browser: "agentsurf"}}
		multi, err := h.s.profile(c, string(digest), []string{"github.com", "auth.github.com"}, "")
		if err != nil {
			h.Fatal(err)
		}
		redirected := check
		redirected.Revision = multi.Revision
		surf.send("redirect", redirected)
		want[proto.Result](surf)
		h.setRules(`{"version":1,"default":"ask","allow_browser_sign_ins":true}`)
		surf.send("removed-host", redirected)
		surf.failsWith("removed-host", proto.DeniedByRule)
		// Browser-wide sign-in permission cannot approve an action. Only
		// an owner client that can display the details gets the question.
		action := proto.SurfaceAction{SurfaceAccess: check, Detail: "Delete invoice 123?"}
		surf.send("delete", action)
		if _, a := want[proto.Approvals](b); len(a.Items) != 0 {
			t.Fatal("action sent to browser")
		}
		u.send("actions", proto.Questions{Actions: true})
		_, result = want[proto.Result](u)
		if result.Into(&open) != nil || len(open.Items) != 1 || open.Items[0].Detail != action.Detail {
			t.Fatal(open)
		}
		id = open.Items[0].ID
		surf.send(id, proto.Answer{Decision: "allow_once"})
		surf.failsWith(id, proto.NotAllowed)
		u.send(id, proto.Answer{Decision: "allow_always"})
		u.failsWith(id, proto.QuestionClosed)
		u.send(id, proto.Answer{Decision: "allow_once"})
		want[proto.Result](u)
		want[proto.Approvals](b)
		want[proto.Result](surf)
		// An action never inherits a prior answer. The desktop must show
		// the full detail, and only an individual decision may count.
		for _, decision := range []string{"allow_once", "refuse"} {
			surf.send("again-action", action)
			want[proto.Approvals](b)
			qs := d.Pending()
			if len(qs) != 1 || qs[0].Detail != action.Detail || qs[0].Always || qs[0].ID == id {
				t.Fatal("missing or reused action")
			}
			id = qs[0].ID
			if len(restricted.Pending()) != 0 || restricted.Answer(id, proto.Answer{Decision: decision}) == nil {
				t.Fatal("terminal-only action exposed")
			}
			for _, bad := range []string{"allow_always", "never"} {
				if d.Answer(id, proto.Answer{Decision: bad}) == nil {
					t.Fatal("action saved a rule")
				}
			}
			if err := d.Answer(id, proto.Answer{Decision: decision}); err != nil {
				t.Fatal(err)
			}
			want[proto.Approvals](b)
			if decision == "refuse" {
				surf.failsWith("again-action", proto.RefusedByUser)
			} else {
				want[proto.Result](surf)
			}
		}
		stranger := connect("other", "agentsurf")
		stranger.send("read", check)
		stranger.failsWith("read", proto.DeniedByRule)
		h.setRules(askAll)
		surf.send("removed", check)
		surf.failsWith("removed", proto.DeniedByRule)
		h.setRules(`{"version":1,"default":"ask","allow_browser_sign_ins":true}`)
		wrong := keyed
		wrong.SurfaceKey = strings.Repeat("cd", 32)
		surf.send("wrong", wrong)
		surf.tabs("exact", at(7, gh))
		_, questions := want[proto.Approvals](b)
		if err := d.Answer(questions.Items[0].ID, proto.Answer{Decision: "refuse"}); err != nil {
			t.Fatal(err)
		}
		want[proto.Approvals](b)
		surf.failsWith("wrong", proto.RefusedByUser)
		surf.send("again", keyed)
		surf.tabs("exact", at(7, gh))
		op, _ = want[proto.Start](surf)
		surf.send(op, form(1, "username"))
		want[proto.Fill](surf)
		if err := os.Remove(paths.AgentSurf()); err != nil {
			t.Fatal(err)
		}
		surf.send(op, form(2, "password"))
		_, questions = want[proto.Approvals](b)
		b.allowed(questions)
		want[proto.Fill](surf)
		surf.send(op, done("signed_in", ""))
		surf.result("again", "signed_in", "")

		// It goes away in the middle; nothing is left of it.
		h.setRules(strings.Replace(allowAll, `[{`, `[{"agent":"claude","through":"agentsurf","site":"github.com","use":"sign_in","action":"allow"},{`, 1))
		surf.send("8", signIn(gh))
		surf.tabs("exact", at(7, gh))
		op, _ = want[proto.Start](surf)
		surf.send(op, form(1, "password"))
		want[proto.Fill](surf)
		surf.send(op, done("needs_user", "push"))
		surf.result("8", "needs_user", "push")
		h.s.mu.Lock()
		if len(h.s.paused) != 1 {
			t.Error(h.s.paused)
		}
		h.s.mu.Unlock()
		surf.close()
		synctest.Wait()
		h.s.mu.Lock()
		if len(h.s.paused) != 0 {
			t.Error("a paused sign-in of nobody")
		}
		h.s.mu.Unlock()
	})
	// A code kept to the user stays with the user.
	bubble(t, func(h *harness) {
		h.setRules(strings.Replace(rule("claude", "github.com", "code", "never"), `[{`, `[{"agent":"claude","through":"agentsurf","site":"github.com","use":"sign_in","action":"allow"},{`, 1))
		surf := h.connect()
		surf.role = proto.RoleBrowser
		surf.send("", proto.Hello{Protocol: 1, Role: proto.RoleSurface, Agent: "claude", Browser: "agentsurf"})
		want[proto.Welcome](surf)
		op := h.begin(surf, surf, "1")
		surf.send(op, form(1, "code"))
		want[proto.End](surf)
		surf.send(op, done("ended", ""))
		surf.result("1", "needs_code", "forbidden_by_rule")
	})
}

// Ordinary daemon shutdown restarts on demand. An explicit agent stop must
// instead cancel a pending request and survive a new server instance.
func TestAgentStop(t *testing.T) {
	bubble(t, func(h *harness) {
		a, u, b := h.agent("reader"), h.user(), h.browser("firefox")
		a.send("deny", proto.AgentAccess{Mode: "allow"})
		a.failsWith("deny", proto.NotAllowed)
		a.send("pending", signIn(gh))
		want[proto.FindTabs](b)
		h.setRules(askAll)
		keys := command(map[string]proto.SecretRef{"KEY": {URL: gh}})
		a.send("keys", keys)
		want[proto.Approvals](b)
		if err := paths.MakePrivate(filepath.Join(profilesPath(), "initial")); err != nil {
			t.Fatal(err)
		}
		u.send("stop", proto.AgentAccess{Mode: "stop"})
		want[proto.Result](u)
		seen := map[string]bool{}
		for range 2 {
			id, e := want[*proto.Error](a)
			if e.Code != proto.Cancelled {
				h.Fatal(e)
			}
			seen[id] = true
		}
		if !seen["pending"] || !seen["keys"] {
			h.Fatal(seen)
		}
		a.send("later", keys)
		a.failsWith("later", proto.DeniedByRule)
		if _, err := os.Stat(profilesPath()); !os.IsNotExist(err) {
			t.Fatal("saved profiles remain")
		}
		if state, err := new(server).setAccess("status"); err != nil || !state.Stopped {
			t.Fatal("restart lost stop")
		}
		a.send("next", signIn(gh))
		a.failsWith("next", proto.DeniedByRule)
		h.notByHand = true
		u.send("script", proto.AgentAccess{Mode: "allow"})
		u.failsWith("script", proto.NotByHand)
		h.notByHand = false
		window := h.s.window.Controls
		file := &h.s.window.File
		path := filepath.Join(h.home, "stop.kdbx")
		if err := file.Open(path, master, true, kdbx.UntilLock); err != nil {
			t.Fatal(err)
		}
		defer file.Lock()
		if stopped, err := window.Agents("status"); err != nil || !stopped {
			t.Fatal("window missed the terminal stop")
		}
		restricted := desktop{h.s, true}
		if _, err := restricted.Agents("allow"); err == nil {
			t.Fatal("desktop resumed agents in terminal-only mode")
		}
		if stopped, err := window.Agents("allow"); err != nil || stopped {
			t.Fatal("could not resume from the window")
		}
		h.s.window.CloseView()
		if restricted.CanStopAgents() || !window.CanStopAgents() {
			t.Fatal("wrong locked window controls")
		}
		if _, err := restricted.Agents("stop"); err == nil {
			t.Fatal("desktop changed terminal-only setting")
		}
		if stopped, err := window.Agents("stop"); err != nil || !stopped {
			t.Fatal("could not stop from the window")
		}
		if _, err := window.Agents("allow"); err == nil {
			t.Fatal("locked window resumed agents")
		}
		file.Lock()
		if _, err := window.Agents("allow"); err == nil {
			t.Fatal("revoking the file grant bypassed the unlock requirement")
		}
		u.send("owner", proto.AgentAccess{Mode: "allow"})
		want[proto.Result](u)
		if gen, err := generation(); err != nil || gen == "" || gen == "initial" {
			t.Fatal("old generation restored")
		}
	})
}
