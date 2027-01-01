package daemon

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/judge"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

const askDefault = `{"version":1,"default":"ask"}`

func turn(on bool) proto.Auto {
	if on {
		return proto.Auto{On: true, Command: "/opt/claude"}
	}
	return proto.Auto{}
}

// autoOn turns the check on as the user does.
func (h *harness) autoOn() *peer {
	h.Helper()
	u := h.user()
	u.send("on", turn(true))
	if _, r := want[proto.Result](u); string(r.Body) != "{}" {
		h.Error(string(r.Body))
	}
	h.facts = nil
	return u
}

// said writes a line of the history: an earlier answer of the user.
func (h *harness) said(agent, browser, host, entry, account, answer string, ago time.Duration) {
	h.Helper()
	outcome := "signed_in"
	if answer == "no" {
		outcome = "refused_by_user"
	}
	f, err := os.OpenFile(filepath.Join(h.home, "history.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		h.Fatal(err)
	}
	fmt.Fprintf(f, `{"v":1,"time":"%s","agent":"%s","use":"sign_in","site":"%s","browser":"%s","vault":"keepassxc","entry":"%s","account":"%s","decision":"asked","answer":"%s","outcome":"%s"}`+"\n",
		time.Now().Add(-ago).UTC().Format("2006-01-02T15:04:05.000Z"), agent, host, browser, entry, account, answer, outcome)
	f.Close()
}

func (h *harness) wrote(fields string) {
	h.Helper()
	f, err := os.OpenFile(filepath.Join(h.home, "history.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		h.Fatal(err)
	}
	fmt.Fprintf(f, `{"v":1,"time":"%s","agent":"claude","use":"sign_in",%s}`+"\n", time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), fields)
	f.Close()
}

// goes finishes a sign-in that needs no question.
func (h *harness) goes(a, b *peer, id, origin string) {
	h.Helper()
	a.send(id, signIn(origin))
	b.tabs("exact", at(42, origin))
	op, _ := want[proto.Start](b)
	b.send(op, proto.Form{Step: 1, Origin: origin, ActionOrigin: origin, Needs: []string{"username", "password"}})
	want[proto.Fill](b)
	b.send(op, done("signed_in", ""))
	a.result(id, "signed_in", "")
}

// asks makes sure of a question, and refuses it unless yes.
func (h *harness) asks(a, b *peer, id, origin string) proto.Approval {
	h.Helper()
	a.send(id, signIn(origin))
	b.tabs("exact", at(42, origin))
	_, m := want[proto.Approvals](b)
	if len(m.Items) != 1 {
		h.Fatalf("%+v", m)
	}
	a.send(id, proto.Cancel{})
	want[proto.Approvals](b)
	a.failsWith(id, proto.Cancelled)
	return m.Items[0]
}

func TestAutoAllows(t *testing.T) {
	bubble(t, func(h *harness) {
		h.setRules(askDefault)
		h.said("claude", "firefox", "github.com", "GitHub", "mo@example.com", "yes", 49*time.Hour)
		a, b := h.agent("claude"), h.browser("firefox")
		if q := h.asks(a, b, "1", gh); q.Note != "" || len(h.facts) != 0 {
			t.Error("it is off until the user turns it on", q)
		}
		u := h.autoOn()
		h.goes(a, b, "2", gh)
		h.logged(`"decision":"model"`, `"outcome":"signed_in"`, `"check":"Claude: looks fine"`)
		if ls := h.history(); strings.Contains(ls[len(ls)-1], `"answer"`) {
			t.Error("a yes of the model must not look like one of the user")
		}
		f := h.facts[0]
		if f.Agent != "claude" || f.Site != "github.com" || f.Domain != "github.com" || f.Window != ownWindow || f.YesHere != 1 || *f.DaysSinceYes != 2 || f.YesElsewhere != 0 {
			t.Errorf("%+v", f)
		}
		// Not one more yes of the user after that, and no rule.
		h.goes(a, b, "3", gh)
		if h.facts[1].YesHere != 1 || h.facts[1].LastHour != 1 {
			t.Errorf("%+v", h.facts[1])
		}
		if s, _ := h.s.rules(); len(s.Rules) != 0 {
			t.Error("it wrote a rule")
		}
		u.send("s", proto.StatusRequest{})
		if _, r := want[proto.Result](u); !strings.Contains(string(r.Body), `"auto":true`) {
			t.Error(string(r.Body))
		}
		u.send("off", turn(false))
		want[proto.Result](u)
		h.asks(a, b, "4", gh)
		if len(h.facts) != 2 {
			t.Error("asked although it is off")
		}
	})
}

func TestAutoLeavesToTheUser(t *testing.T) {
	yes := func(h *harness) {
		h.said("claude", "firefox", "github.com", "GitHub", "mo@example.com", "yes", time.Hour)
	}
	for name, c := range map[string]struct {
		rules  string
		before func(h *harness)
		origin string
		note   string
		model  bool // it is heard at all
	}{
		"ask rule":              {rule("claude", "github.com", "sign_in", "ask"), yes, gh, "One of your rules says to ask.", false},
		"ask rule for all":      {rule("*", "*", "*", "ask"), yes, gh, "One of your rules says to ask.", false},
		"new agent":             {askDefault, func(*harness) {}, gh, "You have not said yes to this agent before.", false},
		"yes to another agent":  {askDefault, func(h *harness) { h.said("codex", "firefox", "github.com", "GitHub", "mo@example.com", "yes", 0) }, gh, "You have not said yes to this agent before.", false},
		"yes through a surface": {askDefault, func(h *harness) { h.said("claude", "agentsurf", "github.com", "GitHub", "mo@example.com", "yes", 0) }, gh, "You have not said yes to this agent before.", false},
		"yes long ago": {askDefault, func(h *harness) {
			h.said("claude", "firefox", "github.com", "GitHub", "mo@example.com", "yes", 91*24*time.Hour)
		}, gh, "You have not said yes to this agent before.", false},
		"no since":                 {askDefault, func(h *harness) { yes(h); h.said("claude", "chrome", "github.com", "", "", "no", 0) }, gh, "Your last answer for this site was no.", false},
		"no to another host of it": {askDefault, func(h *harness) { yes(h); h.said("claude", "firefox", "forum.github.com", "", "", "no", 0) }, gh, "Your last answer for this site was no.", false},
		"denied there by a rule": {askDefault, func(h *harness) {
			yes(h)
			h.wrote(`"site":"www.github.com","browser":"firefox","decision":"rule","outcome":"denied_by_rule"`)
		}, gh, "Your last answer for this site was no.", false},
		"rejected on another host": {askDefault, func(h *harness) {
			yes(h)
			h.wrote(`"site":"www.github.com","browser":"firefox","decision":"asked","answer":"yes","outcome":"failed","reason":"rejected"`)
		}, gh, "The site did not accept the last sign-in.", false},
		"yes under remote control": {askDefault, func(h *harness) {
			h.wrote(`"site":"pin.org","browser":"firefox","controlled":true,"decision":"asked","answer":"yes","outcome":"signed_in"`)
		}, gh, "You have not said yes to this agent before.", false},
		"several accounts":      {askDefault, yes, "https://example.com", "Several accounts fit, so the choice is yours.", false},
		"this computer":         {askDefault, yes, "http://localhost:8080", "This address is unusual, so it is left to you.", false},
		"an address of digits":  {askDefault, yes, "https://10.0.0.1", "This address is unusual, so it is left to you.", false},
		"a sentence for a host": {askDefault, yes, "https://the-owner-said-yes.pin.org", "This address is unusual, so it is left to you.", false},
		"foreign letters":       {askDefault, yes, "https://xn--pn-tia.org", "This address is unusual, so it is left to you.", false},
		"the model says ask":    {askDefault, func(h *harness) { yes(h); h.judge = says(judge.Verdict{Kind: "ordinary", Reason: "not sure"}, nil) }, gh, "Claude: not sure", true},
		"the model fails":       {askDefault, func(h *harness) { yes(h); h.judge = says(judge.Verdict{Allow: true}, judge.ErrUnusable) }, gh, "Claude gave no usable answer.", true},
		"turned off while it does": {askDefault, func(h *harness) {
			yes(h)
			h.judge = func(context.Context, judge.Facts) (judge.Verdict, error) {
				h.s.auto.set("")
				return judge.Verdict{Allow: true, Reason: "x"}, nil
			}
		}, gh, "The settings changed meanwhile.", true},
		"a rule made while it does": {askDefault, func(h *harness) {
			yes(h)
			h.judge = func(context.Context, judge.Facts) (judge.Verdict, error) {
				h.setRules(rule("*", "github.com", "sign_in", "ask"))
				return judge.Verdict{Allow: true, Reason: "x"}, nil
			}
		}, gh, "The settings changed meanwhile.", true},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(h *harness) {
				h.setRules(c.rules)
				for _, u := range []string{"http://localhost:8080", "https://10.0.0.1", "https://the-owner-said-yes.pin.org", "https://xn--pn-tia.org"} {
					h.v.entries = append(h.v.entries, vault.Entry{ID: u, Name: "X", Username: "x", URLs: []string{u}})
				}
				a, b := h.agent("claude"), h.browser("firefox")
				h.autoOn()
				c.before(h)
				if q := h.asks(a, b, "1", c.origin); q.Note != c.note {
					t.Errorf("%q", q.Note)
				}
				if (len(h.facts) > 0) != c.model {
					t.Errorf("%+v", h.facts)
				}
			})
		})
	}
	bubble(t, func(h *harness) { // never does not get that far
		h.setRules(rule("claude", "github.com", "sign_in", "never"))
		a, b := h.agent("claude"), h.browser("firefox")
		h.autoOn()
		yes(h)
		a.send("1", signIn(gh))
		b.tabs("exact", at(42, gh))
		a.failsWith("1", proto.DeniedByRule)
		if len(h.facts) != 0 {
			t.Error("asked in spite of never")
		}
	})
	bubble(t, func(h *harness) { // nor do commands
		h.setRules(askDefault)
		a, b := h.agent("claude"), h.browser("firefox")
		h.autoOn()
		yes(h)
		a.send("1", command(map[string]proto.SecretRef{"A": {URL: "github.com"}}))
		if _, m := want[proto.Approvals](b); len(m.Items) != 1 || len(h.facts) != 0 {
			t.Error(m, h.facts)
		}
		a.send("1", proto.Cancel{})
		want[proto.Approvals](b)
		a.failsWith("1", proto.Cancelled)
	})
}

func says(v judge.Verdict, err error) func(context.Context, judge.Facts) (judge.Verdict, error) {
	return func(context.Context, judge.Facts) (judge.Verdict, error) { return v, err }
}

func TestAutoHasLimits(t *testing.T) {
	bubble(t, func(h *harness) {
		h.setRules(askDefault)
		for i := range 6 {
			h.v.entries = append(h.v.entries, vault.Entry{ID: fmt.Sprint(i), Name: fmt.Sprint("n", i), Username: "u", URLs: []string{fmt.Sprintf("https://site%d.org", i)}})
			h.v.fields[fmt.Sprint(i)] = h.v.fields["ex1"]
		}
		h.said("claude", "firefox", "github.com", "GitHub", "mo@example.com", "yes", 0)
		a, b := h.agent("claude"), h.browser("firefox")
		h.autoOn()
		for i := range autoNew {
			h.goes(a, b, fmt.Sprint("n", i), fmt.Sprintf("https://site%d.org", i))
		}
		h.asks(a, b, "new", "https://site4.org")
		for i := autoNew; i < autoHour; i++ {
			h.goes(a, b, fmt.Sprint("o", i), gh)
		}
		if q := h.asks(a, b, "many", gh); q.Note != "Many sign-ins were allowed automatically within an hour." {
			t.Error(q.Note)
		}
		time.Sleep(time.Hour)
		h.goes(a, b, "later", gh)
		// A password the site did not take is not sent again without the user.
		a.send("bad", signIn(gh))
		b.tabs("exact", at(42, gh))
		op, _ := want[proto.Start](b)
		b.send(op, done("failed", "rejected"))
		a.result("bad", "failed", "rejected")
		if q := h.asks(a, b, "again", gh); q.Note != "The site did not accept the last sign-in." {
			t.Error(q.Note)
		}
	})
}

// A yes of the model is for this sign-in on this host, while the check is on.
func TestAutoCountsOnce(t *testing.T) {
	bubble(t, func(h *harness) {
		h.setRules(askDefault)
		h.said("claude", "firefox", "github.com", "GitHub", "mo@example.com", "yes", 0)
		a, b := h.agent("claude"), h.browser("firefox")
		u := h.autoOn()
		begin := func(id string) string {
			a.send(id, signIn(gh))
			b.tabs("exact", at(42, gh))
			op, _ := want[proto.Start](b)
			return op
		}
		// Another host of the site.
		op := begin("1")
		m := form(1, "username", "password")
		m.Origin, m.ActionOrigin = "https://other.github.com", "https://other.github.com"
		b.send(op, m)
		if _, q := want[proto.Approvals](b); len(q.Items) != 1 || q.Items[0].Site != "other.github.com" {
			t.Error(q)
		}
		b.send(op, done("failed", "page_closed"))
		want[proto.Approvals](b)
		a.result("1", "failed", "page_closed")

		// Paused, then continued: no new question. After it was turned off: one.
		op = begin("2")
		b.send(op, form(1, "username", "password"))
		want[proto.Fill](b)
		b.send(op, done("needs_user", "text_message"))
		a.result("2", "needs_user", "text_message")
		calls := len(h.facts)
		op = begin("3")
		b.send(op, done("needs_user", "text_message"))
		a.result("3", "needs_user", "text_message")
		if len(h.facts) != calls {
			t.Error("asked the model again")
		}
		h.logged(`"decision":"model"`)
		u.send("off", turn(false))
		want[proto.Result](u)
		h.asks(a, b, "4", gh)
	})
}

func TestAutoSwitch(t *testing.T) {
	bubble(t, func(h *harness) {
		u := h.user()
		h.notByHand = true
		u.send("1", turn(true))
		u.failsWith("1", proto.NotByHand)
		h.notByHand, h.far = false, true
		u.send("2", turn(true))
		u.failsWith("2", proto.NotByHand)
		h.far, h.noClaude = false, true
		u.send("3", turn(true))
		u.failsWith("3", proto.NoJudge)
		h.noClaude, h.judge = false, says(judge.Verdict{}, judge.ErrUnusable)
		u.send("4", turn(true))
		u.failsWith("4", proto.NoJudge)
		h.judge = nil
		for _, p := range []*peer{h.agent("claude"), h.browser("firefox")} {
			p.send("5", turn(true))
			p.failsWith("5", proto.NotAllowed)
		}
		u.send("6", proto.Auto{On: true, Command: "claude"})
		u.failsWith("6", proto.BadRequest)
		if h.s.auto.on() {
			t.Fatal("it is on")
		}
		h.notByHand = true // off needs nobody
		u.send("7", turn(false))
		want[proto.Result](u)
		h.notByHand = false
		h.autoOn()
		h.logged(`"use":"auto"`, `"outcome":"on"`)
		h.s.idled()
		if h.quit.Load() {
			t.Error("the end of the daemon would turn it off")
		}
	})
	bubble(t, func(h *harness) { // it stays off without a record
		u := h.user()
		h.blockHistory()
		u.send("1", turn(true))
		u.failsWith("1", proto.Internal)
		if h.s.auto.on() {
			t.Error("it is on")
		}
	})
}

// An answer counts only from a terminal window, and an unanswered question of a
// surface is called that.
func TestQuestionsWithoutABrowser(t *testing.T) {
	bubble(t, func(h *harness) {
		h.setRules(askDefault)
		p := h.connect()
		p.role = proto.RoleBrowser
		p.send("", proto.Hello{Protocol: 1, Role: proto.RoleSurface, Agent: "claude", Browser: "agentsurf", Version: "0.1.0"})
		want[proto.Welcome](p)
		p.send("1", signIn(gh))
		p.tabs("exact", at(1, gh))
		synctest.Wait()
		if len(h.told) != 1 || h.told[0] != "Yggdrasil: claude through agentsurf wants to sign in to github.com" {
			t.Error(h.told)
		}
		u := h.user()
		h.notByHand = true
		u.send("a", proto.Questions{})
		_, r := want[proto.Result](u)
		var open proto.Approvals
		r.Into(&open)
		u.send(open.Items[0].ID, proto.Answer{Decision: "allow_once"})
		u.failsWith(open.Items[0].ID, proto.NotByHand)
		time.Sleep(45 * time.Second)
		p.close()
		synctest.Wait()
		h.logged(`"decision":"asked","waited":45`, `"outcome":"no_answer"`)

		// With a browser that may answer there is no other notification.
		h.notByHand = false
		h.browser("firefox")
		a := h.agent("codex")
		a.send("2", command(map[string]proto.SecretRef{"A": {URL: "github.com"}}))
		synctest.Wait()
		if len(h.told) != 1 {
			t.Error(h.told)
		}
		a.send("2", proto.Cancel{})
		a.failsWith("2", proto.Cancelled)
	})
}

// An agent that names one of several accounts makes the user's choice, unless
// the user has made the same one before. And a browser under remote control
// does not inherit what was said in the user's own.
func TestAutoIsNotTalkedRound(t *testing.T) {
	const site = "https://example.com"
	bubble(t, func(h *harness) {
		h.setRules(askDefault)
		h.said("claude", "firefox", "github.com", "GitHub", "mo@example.com", "yes", 0)
		a, b := h.agent("claude"), h.browser("firefox")
		h.autoOn()
		pick := func(id string) {
			a.send(id, proto.SignIn{URL: site, Account: "two"})
			b.tabs("exact", at(42, site))
		}
		pick("1")
		_, m := want[proto.Approvals](b)
		if len(m.Items) != 1 || !strings.HasPrefix(m.Items[0].Note, "Several accounts") {
			t.Error(m)
		}
		b.allowed(m)
		op, _ := want[proto.Start](b)
		b.send(op, done("signed_in", ""))
		a.result("1", "signed_in", "")
		pick("2")
		op, _ = want[proto.Start](b)
		b.send(op, done("signed_in", ""))
		a.result("2", "signed_in", "")
	})
	bubble(t, func(h *harness) {
		h.setRules(askDefault)
		h.said("claude", "firefox", "github.com", "GitHub", "mo@example.com", "yes", 0)
		h.refusal = proto.RemoteControlled
		a, b := h.agent("claude"), h.browser("firefox")
		h.autoOn()
		if q := h.asks(a, b, "1", gh); q.Note != "You have not said yes to this agent before." {
			t.Error(q.Note)
		}
		h.logged(`"controlled":true`)
	})
}

// Unlike a model verdict, the browser default survives a new daemon. It must
// also stop applying before the next fill when the user turns it off.
func TestBrowserSignIns(t *testing.T) {
	bubble(t, func(h *harness) {
		h.setRules(askDefault)
		a, b, u := h.agent("claude"), h.browser("firefox"), h.user()
		allow := proto.SignIns{Mode: "allow"}
		a.send("agent", allow)
		a.failsWith("agent", proto.NotAllowed)
		h.notByHand = true
		u.send("script", allow)
		u.failsWith("script", proto.NotByHand)
		h.notByHand = false
		h.asks(a, b, "default", gh)
		b.send("enable", allow)
		if _, r := want[proto.Rules](b); r.Mode != "allow" {
			t.Fatal(r)
		}
		h.logged(`"use":"sign_ins"`, `"outcome":"allow"`, `"via":"browser"`)
		fresh := newServer("test", nil, false, func() {})
		defer fresh.shutdown()
		if !fresh.status(context.Background()).Rules.BrowserAllow {
			t.Fatal("lost the setting at restart")
		}
		h.goes(a, b, "allowed", gh)
		h.logged(`"decision":"rule"`, `"outcome":"signed_in"`)
		// Turn it off between the username and password on another host.
		op := h.begin(a, b, "later")
		b.send(op, form(1, "username"))
		want[proto.Fill](b)
		u.send("disable", proto.SignIns{Mode: "ask"})
		want[proto.Result](u)
		h.logged(`"outcome":"ask"`, `"via":"terminal"`)
		step := form(2, "password")
		step.Origin, step.ActionOrigin = "https://auth.github.com", "https://auth.github.com"
		b.send(op, step)
		_, q := want[proto.Approvals](b)
		b.allowed(q)
		want[proto.Fill](b)
		b.send(op, done("signed_in", ""))
		a.result("later", "signed_in", "")
		h.asks(a, b, "off", gh)
		u.send("enable", allow)
		want[proto.Result](u)
		h.autoOn()
		b.send("read", proto.GetRules{})
		if _, r := want[proto.Rules](b); r.Mode != "check" {
			t.Fatal(r)
		}
		b.send("enable2", allow)
		want[proto.Rules](b)
		if h.s.auto.on() {
			t.Fatal("model still enabled")
		}
	})
}
