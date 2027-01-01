package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

// TestConversations plays the extension's side and compares every message of
// the daemon, including expires_at.
func TestConversations(t *testing.T) {
	ends := map[string]func(a *peer){
		"cancelled-while-filled": func(a *peer) { a.failsWith("1", proto.Cancelled) },
		"code-rejected-once":     func(a *peer) { a.result("1", "signed_in", "") },
		"code-went-stale":        func(a *peer) { a.result("1", "signed_in", "") },
		"no-code-in-vault":       func(a *peer) { a.result("1", "needs_code", "none_in_vault") },
		"no-form":                func(a *peer) { a.failsWith("1", proto.NoForm) },
		"password-then-code":     func(a *peer) { a.result("1", "signed_in", "") },
		"text-message":           func(a *peer) { a.result("1", "needs_user", "text_message") },
	}
	files, _ := filepath.Glob("../../testdata/protocol/conversations/*.json")
	if len(files) != len(ends) {
		t.Fatalf("%d conversations, %d known", len(files), len(ends))
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		t.Run(name, func(t *testing.T) {
			var steps []struct {
				From    string
				Message json.RawMessage
			}
			b, err := os.ReadFile(file)
			if err == nil {
				err = json.Unmarshal(b, &steps)
			}
			if err != nil {
				t.Fatal(err)
			}
			bubble(t, func(h *harness) {
				if name == "no-code-in-vault" {
					h.v.fields["gh"][vault.Code] = ""
				}
				a, b := h.agent("claude"), h.browser("firefox")
				a.send("1", signIn(gh+"/login"))
				b.tabs("exact", at(42, gh))
				op := ""
				for i, s := range steps {
					f, err := proto.Decode(s.Message)
					if err != nil {
						t.Fatal(err)
					}
					if s.From == "extension" {
						b.send(op, f.Message)
						continue
					}
					if name == "cancelled-while-filled" && f.Type == "end" {
						a.send("1", proto.Cancel{})
					}
					got := b.next()
					if op = got.ID; got.Message == nil {
						t.Fatalf("step %d: %s", i, got.Type)
					}
					out, _ := proto.Encode(f.ID, got.Message)
					ref, _ := proto.Encode(f.ID, f.Message)
					if string(out) != string(ref) {
						t.Errorf("step %d\ngot  %s\nwant %s", i, out, ref)
					}
				}
				ends[name](a)
				h.logged(`"agent":"claude","use":"sign_in","site":"github.com","browser":"firefox","vault":"keepassxc","entry":"GitHub","account":"mo@example.com","decision":"rule"`)
				if name == "password-then-code" {
					h.logged(`"outcome":"signed_in","code_used":true}`)
				}
				b.quiet()
			})
		})
	}
}

func TestResultNamesTheTab(t *testing.T) {
	bubble(t, func(h *harness) {
		a, b := h.agent("claude"), h.browser("chrome")
		op := h.begin(a, b, "1")
		b.send(op, done("signed_in", ""))
		r := a.result("1", "signed_in", "")
		if r.Site != "github.com" || r.Account != "mo@example.com" || r.Browser != "chrome" || r.TabID != 42 {
			t.Errorf("%+v", r)
		}
	})
}

// Section 3.2, step by step. Each case fails at one check although all later
// ones would fail, too, or before the vault or the page is touched.
func TestOrderOfChecks(t *testing.T) {
	const never = `{"version":1,"default":"never","rules":[]}`
	for name, c := range map[string]struct {
		rules    string
		url      string
		tab      *proto.FoundTab // nil: no find_tabs is expected
		locked   bool
		want     string
		vault    string // calls it may see
		unlogged bool
	}{
		"no web address":              {rules: "bad", url: "x", want: proto.BadRequest, unlogged: true},
		"file":                        {rules: "bad", url: "file:///etc/passwd", want: proto.NotHTTPS, unlogged: true},
		"tab before rules":            {rules: "bad", url: gh, tab: &proto.FoundTab{}, want: proto.NoTab, unlogged: true},
		"other origin than asked for": {rules: "bad", url: gh, tab: &proto.FoundTab{TabID: 1, Origin: "https://github.com.evil.org", Access: true}, want: proto.NoTab, unlogged: true},
		"https before rules":          {rules: "bad", url: "http://github.com", tab: &proto.FoundTab{TabID: 1, Origin: "http://github.com", Access: true}, want: proto.NotHTTPS, unlogged: true},
		"access before rules":         {rules: "bad", url: gh, tab: &proto.FoundTab{TabID: 1, Origin: gh}, want: proto.NoSiteAccess},
		"rules file":                  {rules: "bad", url: gh, tab: &proto.FoundTab{TabID: 1, Origin: gh, Access: true}, locked: true, want: proto.RulesInvalid},
		"never before the vault":      {rules: never, url: gh, tab: &proto.FoundTab{TabID: 1, Origin: gh, Access: true}, locked: true, want: proto.DeniedByRule},
		"locked":                      {rules: allowAll, url: gh, tab: &proto.FoundTab{TabID: 1, Origin: gh, Access: true}, locked: true, want: proto.VaultLocked, vault: "find"},
		"no entry":                    {rules: allowAll, url: "https://none.org", tab: &proto.FoundTab{TabID: 1, Origin: "https://none.org", Access: true}, want: proto.NoEntry, vault: "find"},
		"no entry, before asking":     {rules: `{"version":1,"default":"ask"}`, url: "https://none.org", tab: &proto.FoundTab{TabID: 1, Origin: "https://none.org", Access: true}, want: proto.NoEntry, vault: "find"},
		"several accounts":            {rules: allowAll, url: "https://example.com", tab: &proto.FoundTab{TabID: 1, Origin: "https://example.com", Access: true}, want: proto.AmbiguousAccount, vault: "find"},
		"several accounts with saved browser default": {rules: `{"version":1,"default":"ask","allow_browser_sign_ins":true}`, url: "https://example.com", tab: &proto.FoundTab{TabID: 1, Origin: "https://example.com", Access: true}, want: proto.AmbiguousAccount, vault: "find"},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(h *harness) {
				h.setRules(c.rules)
				if c.locked {
					h.v.fail("find", vault.ErrLocked)
				}
				a, b := h.agent("claude"), h.browser("firefox")
				a.send("1", signIn(c.url))
				if c.tab != nil {
					if c.tab.TabID == 0 {
						b.tabs("none")
					} else {
						b.tabs("exact", *c.tab)
					}
				}
				e := a.failsWith("1", c.want)
				b.quiet()
				if got := h.v.called(); got != c.vault {
					t.Errorf("the vault saw %q", got)
				}
				if c.want == proto.AmbiguousAccount {
					out, _ := json.Marshal(e.Accounts)
					if string(out) != `[{"id":"keepassxc:ex1","account":"one","name":"Example","vault":"keepassxc"},{"id":"keepassxc:ex2","account":"two","name":"Example","vault":"keepassxc"}]` {
						t.Errorf("%s", out)
					}
				}
				if last := h.history(); strings.Contains(last[len(last)-1], `"use":"sign_in"`) == c.unlogged {
					t.Error(last)
				}
			})
		})
	}
	bubble(t, func(h *harness) {
		a := h.agent("claude")
		a.send("1", signIn(gh))
		a.failsWith("1", proto.NoBrowser)
	})
}

func TestPrivateTabs(t *testing.T) {
	bubble(t, func(h *harness) {
		h.s.privateOnly = true
		a, b := h.agent("claude"), h.browser("chrome")
		a.send("1", signIn(gh))
		if !b.tabs("exact", at(42, gh)).PrivateOnly {
			h.Fatal("the browser was not asked to confirm private mode")
		}
		a.failsWith("1", proto.PrivateTabOnly)
		b.quiet()

		surf := h.connect()
		surf.send("", proto.Hello{Protocol: 1, Role: proto.RoleSurface, Agent: "claude", Browser: "agentsurf"})
		want[proto.Welcome](surf)
		surf.send("2", signIn(gh))
		surf.failsWith("2", proto.PrivateTabOnly)
		if got := h.v.called(); got != "" {
			h.Fatalf("unconfirmed tabs reached the vault: %q", got)
		}

		private := at(42, gh)
		private.Private = true
		a.send("3", signIn(gh))
		b.tabs("exact", private)
		op, start := want[proto.Start](b)
		if !start.PrivateOnly || start.TabID != 42 {
			h.Fatal("the extension must recheck the tab before filling")
		}
		b.send(op, done("error", proto.PrivateTabOnly))
		a.failsWith("3", proto.PrivateTabOnly)

		a.send("4", signIn(gh))
		b.tabs("exact", private)
		op, _ = want[proto.Start](b)
		b.send(op, form(1, "password"))
		want[proto.Fill](b)
		b.send(op, done("needs_user", "text_message"))
		a.result("4", "needs_user", "text_message")

		// A previously confirmed tab is not a grant for a later sign-in.
		calls := h.v.called()
		a.send("5", signIn(gh))
		b.tabs("exact", at(42, gh))
		a.failsWith("5", proto.PrivateTabOnly)
		b.quiet()
		if h.v.called() != calls {
			h.Fatal("resuming without confirmation reached the vault")
		}
		a.send("6", signIn(gh))
		b.tabs("exact", private)
		op, _ = want[proto.Start](b)
		b.send(op, done("signed_in", ""))
		a.result("6", "signed_in", "")
	})
}

func TestFindingTheTab(t *testing.T) {
	bubble(t, func(h *harness) {
		a, f, c := h.agent("claude"), h.browser("firefox"), h.browser("chrome")
		// The better group wins over the other browser.
		a.send("1", signIn(gh+"/login#x"))
		f.tabs("no_query", at(42, gh))
		c.tabs("no_fragment", at(42, gh))
		op, _ := want[proto.Start](c)
		c.send(op, done("signed_in", ""))
		a.result("1", "signed_in", "")

		// Equal ids in two browsers: the choice picks one.
		a.send("2", signIn(gh))
		f.tabs("exact", at(42, gh))
		c.tabs("exact", at(42, gh))
		e := a.failsWith("2", proto.AmbiguousTab)
		if len(e.Tabs) != 2 || e.Tabs[0].Choice == e.Tabs[1].Choice || e.Tabs[1].Browser != "chrome" || e.Tabs[1].TabID != 42 {
			t.Fatalf("%+v", e.Tabs)
		}
		seven := 7
		choice := e.Tabs[1].Choice
		a.send("3", proto.SignIn{URL: gh, TabID: &seven, Choice: choice})
		if m := c.tabs("origin", at(42, gh)); m.TabID == nil || *m.TabID != 42 {
			t.Errorf("asked for %v", m.TabID)
		}
		op, _ = want[proto.Start](c)
		c.send(op, done("signed_in", ""))
		if r := a.result("3", "signed_in", ""); r.Browser != "chrome" {
			t.Error(r)
		}
		f.quiet()

		// The origin still has to match.
		a.send("4", proto.SignIn{URL: "https://example.com", Choice: choice})
		c.tabs("origin", at(42, gh))
		a.failsWith("4", proto.NoTab)

		// It dies with the connection, even if the same tab is still there.
		c.close()
		c = h.browser("chrome")
		for _, bad := range []string{choice, "nonsense", "-42", strings.Split(e.Tabs[0].Choice, "-")[0] + "-x"} {
			a.send("5", proto.SignIn{URL: gh, Choice: bad})
			a.failsWith("5", proto.NoTab)
		}
		f.quiet()
		c.quiet()

		// A browser that does not answer in 5 s does not count.
		a.send("6", proto.SignIn{URL: gh, TabID: &seven})
		if m := f.tabs("origin", at(7, gh)); *m.TabID != 7 {
			t.Error(m)
		}
		was := time.Now()
		op, _ = want[proto.Start](f)
		if d := time.Since(was); d != 5*time.Second {
			t.Error(d)
		}
		f.send(op, done("signed_in", ""))
		a.result("6", "signed_in", "")
		c.next()
	})
}

func TestTabBusy(t *testing.T) {
	bubble(t, func(h *harness) {
		a, b := h.agent("claude"), h.browser("firefox")
		op := h.begin(a, b, "1")
		a.send("2", signIn(gh))
		b.tabs("exact", at(42, gh))
		a.failsWith("2", proto.TabBusy)
		b.send(op, done("signed_in", ""))
		a.result("1", "signed_in", "")
	})
}

// Every form is checked again, and nothing is fetched for a page that fails.
func TestFormChecks(t *testing.T) {
	first := form(1, "username", "password")
	code := form(2, "code")
	with := func(f proto.Form, origin, action string) proto.Form {
		f.Origin, f.ActionOrigin = origin, action
		return f
	}
	for name, c := range map[string]struct {
		forms  []proto.Form
		rules  string // after the first form
		noFind bool   // the entry is not found for another host
		code   string
		status string
		calls  string
	}{
		"http":                        {forms: []proto.Form{with(first, "http://github.com", gh)}, code: proto.NotHTTPS, calls: "find"},
		"another site at once":        {forms: []proto.Form{with(first, "https://evil.org", "https://evil.org")}, code: proto.NoTab, calls: "find"},
		"sent to another site":        {forms: []proto.Form{with(first, gh, "https://evil.org")}, code: proto.CrossSiteForm, calls: "find"},
		"sent without https":          {forms: []proto.Form{with(first, gh, "http://github.com")}, code: proto.CrossSiteForm, calls: "find"},
		"another site later":          {forms: []proto.Form{first, with(code, "https://evil.org", "https://evil.org")}, status: "needs_user/other_site", calls: "find password"},
		"http later":                  {forms: []proto.Form{first, with(code, "http://github.com", gh)}, status: "needs_user/other_site", calls: "find password"},
		"never for the later host":    {forms: []proto.Form{first, with(code, "https://auth.github.com", gh)}, rules: rule("claude", "auth.github.com", "sign_in", "never"), code: proto.DeniedByRule, calls: "find password"},
		"rules broken in between":     {forms: []proto.Form{first, code}, rules: "{", code: proto.RulesInvalid, calls: "find password"},
		"entry is not for later host": {forms: []proto.Form{first, with(code, "https://auth.github.com", gh)}, noFind: true, status: "needs_user/other_site", calls: "find password find"},
		"codes kept to the user":      {forms: []proto.Form{first, code}, rules: strings.Replace(allowAll, `[{`, `[{"agent":"*","site":"github.com","use":"code","action":"never"},{`, 1), status: "needs_code/forbidden_by_rule", calls: "find password"},
		"wrong step":                  {forms: []proto.Form{first, form(3, "code")}, status: "failed/unclear", calls: "find password"},
		"password again":              {forms: []proto.Form{first, form(2, "password")}, status: "failed/rejected", calls: "find password"},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(h *harness) {
				a, b := h.agent("claude"), h.browser("firefox")
				op := h.begin(a, b, "1")
				for i, f := range c.forms {
					if i > 0 {
						want[proto.Fill](b)
						if c.rules != "" {
							h.setRules(c.rules)
						}
						if c.noFind {
							h.v.entries = nil
						}
					}
					b.send(op, f)
				}
				want[proto.End](b)
				b.send(op, done("ended", ""))
				if c.code != "" {
					a.failsWith("1", c.code)
				} else {
					status, reason, _ := strings.Cut(c.status, "/")
					a.result("1", status, reason)
				}
				if got := h.v.called(); got != c.calls {
					t.Errorf("the vault saw %q, want %q", got, c.calls)
				}
			})
		})
	}
}

func TestPasswordOnASubdomain(t *testing.T) {
	bubble(t, func(h *harness) {
		a, b := h.agent("claude"), h.browser("firefox")
		op := h.begin(a, b, "1")
		b.send(op, form(1, "username"))
		if _, f := want[proto.Fill](b); values(f) != "mo@example.com" || f.ExpiresAt != 0 {
			t.Error(values(f))
		}
		if h.v.called() != "find" {
			t.Error("fetched more than was needed: " + h.v.called())
		}
		m := form(2, "password")
		m.Origin, m.ActionOrigin = "https://login.github.com", "https://login.github.com"
		b.send(op, m)
		if _, f := want[proto.Fill](b); values(f) != password || f.Origin != "https://login.github.com" || f.Step != 2 {
			t.Error(values(f), f)
		}
		b.send(op, done("signed_in", ""))
		a.result("1", "signed_in", "")
		if h.v.called() != "find find password" {
			t.Error(h.v.called())
		}
	})
}

func TestTooManySteps(t *testing.T) {
	bubble(t, func(h *harness) {
		a, b := h.agent("claude"), h.browser("firefox")
		op := h.begin(a, b, "1")
		for i := 1; i <= proto.MaxSteps; i++ {
			b.send(op, form(i, "username"))
			want[proto.Fill](b)
		}
		b.send(op, form(proto.MaxSteps+1, "username"))
		want[proto.End](b)
		b.send(op, done("ended", ""))
		a.result("1", "failed", "unclear")
	})
}

// Section 3.6.
func TestCodeTiming(t *testing.T) {
	bubble(t, func(h *harness) {
		a, b := h.agent("claude"), h.browser("firefox")
		op := h.begin(a, b, "1")
		time.Sleep(26 * time.Second) // 4 s are left
		b.send(op, form(1, "code"))
		_, f := want[proto.Fill](b)
		if got := time.Since(start); got != 30*time.Second || values(f) != code2 || f.ExpiresAt != start.Add(time.Minute).UnixMilli() {
			t.Errorf("after %v: %s until %d", got, values(f), f.ExpiresAt)
		}
		if h.v.called() != "find find code" {
			t.Error("expected an account check after the wait and a single code fetch: " + h.v.called())
		}
		b.send(op, done("signed_in", ""))
		a.result("1", "signed_in", "")
	})
	// Exactly 5 s are enough.
	bubble(t, func(h *harness) {
		a, b := h.agent("claude"), h.browser("firefox")
		op := h.begin(a, b, "1")
		time.Sleep(25 * time.Second)
		b.send(op, form(1, "code"))
		if _, f := want[proto.Fill](b); values(f) != code1 {
			t.Error(values(f))
		}
		b.send(op, done("signed_in", ""))
		a.result("1", "signed_in", "")
	})
	// The vault takes so long that the window passes.
	bubble(t, func(h *harness) {
		h.v.delay["code"] = 6 * time.Second
		a, b := h.agent("claude"), h.browser("firefox")
		op := h.begin(a, b, "1")
		time.Sleep(20 * time.Second)
		b.send(op, form(1, "code"))
		_, f := want[proto.Fill](b)
		if values(f) != code2 || time.Since(start) != 36*time.Second {
			t.Error(values(f), time.Since(start))
		}
		b.send(op, done("signed_in", ""))
		a.result("1", "signed_in", "")
	})
	// Never in time: three tries.
	bubble(t, func(h *harness) {
		h.v.delay["code"] = 28 * time.Second
		a, b := h.agent("claude"), h.browser("firefox")
		op := h.begin(a, b, "1")
		b.send(op, form(1, "code"))
		want[proto.End](b)
		b.send(op, done("ended", ""))
		a.failsWith("1", proto.VaultTimeout)
		if h.v.called() != "find find code find code find code" {
			t.Error(h.v.called())
		}
	})
}

func TestCodePeriodFromVault(t *testing.T) {
	bubble(t, func(h *harness) {
		h.v.period = 15
		a, b := h.agent("claude"), h.browser("firefox")
		op := h.begin(a, b, "1")
		time.Sleep(13 * time.Second)
		b.send(op, form(1, "code"))
		_, f := want[proto.Fill](b)
		if time.Since(start) != 15*time.Second || values(f) != code2 || f.ExpiresAt != start.Add(30*time.Second).UnixMilli() {
			t.Error("short period near expiry was not refreshed")
		}
		b.send(op, done("signed_in", ""))
		a.result("1", "signed_in", "")
	})
	bubble(t, func(h *harness) {
		h.v.period = 60
		a, b := h.agent("claude"), h.browser("firefox")
		op := h.begin(a, b, "1")
		b.send(op, form(1, "code"))
		_, f := want[proto.Fill](b)
		if values(f) != code1 || f.ExpiresAt != start.Add(time.Minute).UnixMilli() {
			t.Fatal("wrong initial expiration")
		}
		again := form(2, "code")
		again.Rejected = true
		b.send(op, again)
		_, f = want[proto.Fill](b)
		if time.Since(start) != time.Minute || values(f) != code2 || f.ExpiresAt != start.Add(2*time.Minute).UnixMilli() {
			t.Error("retried before the one-minute code changed")
		}
		b.send(op, done("signed_in", ""))
		a.result("1", "signed_in", "")
	})
}

func TestCodeExpirySurvivesResume(t *testing.T) {
	bubble(t, func(h *harness) {
		h.v.period = 60
		a, b := h.agent("claude"), h.browser("firefox")
		op := h.begin(a, b, "1")
		b.send(op, form(1, "code"))
		want[proto.Fill](b)
		b.send(op, done("needs_user", "text_message"))
		a.result("1", "needs_user", "text_message")
		op = h.begin(a, b, "2")
		b.send(op, form(1, "code"))
		_, second := want[proto.Fill](b)
		if time.Since(start) != time.Minute || values(second) != code2 {
			t.Error("resuming repeated an already sent code")
		}
		b.send(op, done("signed_in", ""))
		a.result("2", "signed_in", "")
	})
}

// Editing a login in place preserves the vault's entry ID.
func TestCodeAfterAccountChange(t *testing.T) {
	refused := func(h *harness, a, b *peer, op, id string, step int) {
		h.Helper()
		b.send(op, form(step, "code"))
		want[proto.End](b)
		b.send(op, done("ended", ""))
		if e := a.failsWith(id, proto.NoEntry); e.AfterSubmit != (step > 1) {
			h.Error("wrong submission state")
		}
		if strings.Contains(h.v.called(), "code") {
			h.Error("asked for a code for a different account")
		}
	}
	t.Run("pending approval", func(t *testing.T) {
		bubble(t, func(h *harness) {
			h.setRules(`{"version":1,"default":"ask"}`)
			a, b := h.agent("claude"), h.browser("firefox")
			a.send("1", signIn(gh))
			b.tabs("exact", at(42, gh))
			_, question := want[proto.Approvals](b)
			h.v.entries[0].Username = "different@example.test"
			b.allowed(question)
			op, _ := want[proto.Start](b)
			refused(h, a, b, op, "1", 1)
		})
	})
	for name, pause := range map[string]bool{"next form": false, "resumed sign-in": true} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(h *harness) {
				a, b := h.agent("claude"), h.browser("firefox")
				op := h.begin(a, b, "1")
				b.send(op, form(1, "username", "password"))
				want[proto.Fill](b)
				if pause {
					b.send(op, done("needs_user", "push"))
					a.result("1", "needs_user", "push")
				}
				h.v.entries[0].Username = "different@example.test"
				if pause {
					refused(h, a, b, h.begin(a, b, "2"), "2", 1)
				} else {
					refused(h, a, b, op, "1", 2)
				}
			})
		})
	}
}

func TestAccountChangeWhileWaitingForNextCode(t *testing.T) {
	bubble(t, func(h *harness) {
		// The initial lookup on resume still sees the original account.
		h.v.before = func(string) {
			if time.Since(start) >= time.Second {
				h.v.entries[0].Username = "different@example.test"
			}
		}
		a, b := h.agent("claude"), h.browser("firefox")
		op := h.begin(a, b, "1")
		b.send(op, form(1, "code"))
		want[proto.Fill](b)
		b.send(op, done("needs_user", "push"))
		a.result("1", "needs_user", "push")

		op = h.begin(a, b, "2")
		b.send(op, form(1, "code"))
		want[proto.End](b)
		b.send(op, done("ended", ""))
		a.failsWith("2", proto.NoEntry)
		if time.Since(start) != 30*time.Second || strings.Count(h.v.called(), "code") != 1 {
			t.Error("fetched a second code after the account changed")
		}
	})
}

func TestCodeRejected(t *testing.T) {
	bubble(t, func(h *harness) {
		a, b := h.agent("claude"), h.browser("firefox")
		op := h.begin(a, b, "1")
		b.send(op, form(1, "code"))
		want[proto.Fill](b)
		again := form(2, "code")
		again.Rejected = true
		b.send(op, again)
		if _, f := want[proto.Fill](b); values(f) != code2 {
			t.Error(values(f))
		}
		again.Step = 3
		b.send(op, again)
		want[proto.End](b)
		b.send(op, done("ended", ""))
		a.result("1", "failed", "code_rejected")
	})
	// Password and code on one page: no second try.
	bubble(t, func(h *harness) {
		a, b := h.agent("claude"), h.browser("firefox")
		op := h.begin(a, b, "1")
		b.send(op, form(1, "username", "password", "code"))
		if _, f := want[proto.Fill](b); values(f) != "mo@example.com "+password+" "+code1 {
			t.Error(values(f))
		}
		again := form(2, "username", "password", "code")
		again.Rejected = true
		b.send(op, again)
		want[proto.End](b)
		b.send(op, done("ended", ""))
		a.result("1", "failed", "code_rejected")
		if h.v.called() != "find password find code" {
			t.Error(h.v.called())
		}
	})
}

// allowed answers the open question of a sign-in.
func (p *peer) allowed(m proto.Approvals) {
	p.h.Helper()
	if len(m.Items) != 1 {
		p.h.Fatalf("%+v", m)
	}
	p.send(m.Items[0].ID, proto.Answer{Decision: "allow_once", AccountID: m.Items[0].Accounts[0].ID})
	if _, m := want[proto.Approvals](p); len(m.Items) != 0 {
		p.h.Error(m)
	}
}

// askedFirst begins a sign-in that needs a question.
func (h *harness) askedFirst(a, b *peer, id string) (op string) {
	h.Helper()
	a.send(id, signIn(gh))
	b.tabs("exact", at(42, gh))
	_, m := want[proto.Approvals](b)
	b.allowed(m)
	op, _ = want[proto.Start](b)
	return op
}

// Section 3.5: the half-finished sign-in goes on, and what the user allowed
// once is not worth more than that.
func TestResume(t *testing.T) {
	const ask = `{"version":1,"default":"ask"}`
	halt := func(h *harness, a, b *peer, op, id string) {
		h.Helper()
		b.send(op, done("needs_user", "text_message"))
		a.result(id, "needs_user", "text_message")
	}
	pause := func(h *harness, a, b *peer) {
		h.Helper()
		op := h.askedFirst(a, b, "1")
		b.send(op, form(1, "username", "password"))
		want[proto.Fill](b)
		halt(h, a, b, op, "1")
	}
	for name, c := range map[string]func(h *harness, a, b *peer){
		"goes on without a question": func(h *harness, a, b *peer) {
			time.Sleep(14 * time.Minute)
			op := h.begin(a, b, "2")
			b.send(op, form(1, "code"))
			want[proto.Fill](b)
			b.send(op, done("signed_in", ""))
			a.result("2", "signed_in", "")
			a.send("3", signIn(gh)) // and that was it
			b.tabs("exact", at(42, gh))
			want[proto.Approvals](b)
		},
		"a pause does not extend the time": func(h *harness, a, b *peer) {
			time.Sleep(10 * time.Minute)
			op := h.begin(a, b, "2")
			halt(h, a, b, op, "2")
			time.Sleep(6 * time.Minute)
			a.send("3", signIn(gh))
			b.tabs("exact", at(42, gh))
			want[proto.Approvals](b)
		},
		"the password again is a new question": func(h *harness, a, b *peer) {
			op := h.begin(a, b, "2")
			halt(h, a, b, op, "2") // a pause in between does not make it forget
			op = h.begin(a, b, "3")
			b.send(op, form(1, "username", "password"))
			_, m := want[proto.Approvals](b)
			if strings.Count(h.v.called(), "password") != 1 {
				h.Error("fetched before the question")
			}
			b.allowed(m)
			want[proto.Fill](b)
			time.Sleep(time.Minute)
			halt(h, a, b, op, "3")
			time.Sleep(14*time.Minute + 30*time.Second) // counts from the new permission
			op = h.begin(a, b, "4")
			b.send(op, done("signed_in", ""))
			a.result("4", "signed_in", "")
		},
		"refused then": func(h *harness, a, b *peer) {
			op := h.begin(a, b, "2")
			b.send(op, form(1, "password"))
			_, m := want[proto.Approvals](b)
			b.send(m.Items[0].ID, proto.Answer{Decision: "refuse"})
			want[proto.Approvals](b)
			want[proto.End](b)
			b.send(op, done("ended", ""))
			a.failsWith("2", proto.RefusedByUser)
		},
		"another host": func(h *harness, a, b *peer) {
			a.send("2", signIn("https://login.github.com"))
			b.tabs("exact", at(42, "https://login.github.com"))
			if _, m := want[proto.Approvals](b); m.Items[0].Site != "login.github.com" {
				h.Error(m)
			}
		},
		"another agent": func(h *harness, a, b *peer) {
			x := h.agent("codex")
			x.send("2", signIn(gh))
			b.tabs("exact", at(42, gh))
			_, m := want[proto.Approvals](b)
			b.send(m.Items[0].ID, proto.Answer{Decision: "refuse"})
			want[proto.Approvals](b)
			x.failsWith("2", proto.RefusedByUser)
			x.send("3", proto.SignIn{URL: gh, Account: "nobody"})
			b.tabs("exact", at(42, gh))
			x.failsWith("3", proto.NoEntry)
			op := h.askedFirst(x, b, "5") // gets as far as the page
			b.send(op, done("error", proto.NoForm))
			x.failsWith("5", proto.NoForm)
			// The first one can still go on.
			op = h.begin(a, b, "4")
			b.send(op, done("signed_in", ""))
			a.result("4", "signed_in", "")
		},
		"allowed anew, then locked": func(h *harness, a, b *peer) {
			h.v.fail("password", vault.ErrLocked)
			op := h.begin(a, b, "2")
			b.send(op, form(1, "password"))
			_, m := want[proto.Approvals](b)
			b.allowed(m)
			want[proto.End](b)
			b.send(op, done("ended", ""))
			a.failsWith("2", proto.VaultLocked)
			h.v.fail("password", nil)
			op = h.begin(a, b, "3")
			b.send(op, form(1, "password"))
			want[proto.Fill](b)
			b.send(op, done("signed_in", ""))
			a.result("3", "signed_in", "")
		},
		"another profile with the same tab number": func(h *harness, a, b *peer) {
			other := h.browser("firefox")
			a.send("2", signIn(gh))
			b.tabs("none")
			other.tabs("exact", at(42, gh))
			_, m := want[proto.Approvals](other)
			want[proto.Approvals](b)
			other.send(m.Items[0].ID, proto.Answer{Decision: "refuse"})
			want[proto.Approvals](other)
			want[proto.Approvals](b)
			a.failsWith("2", proto.RefusedByUser)
			// The first profile still owns its paused authenticator step.
			a.send("3", signIn(gh))
			b.tabs("exact", at(42, gh))
			other.tabs("none")
			op, _ := want[proto.Start](b)
			b.send(op, form(1, "code"))
			if _, f := want[proto.Fill](b); values(f) != code1 {
				t.Error("expected only the authenticator code")
			}
			b.send(op, done("signed_in", ""))
			a.result("3", "signed_in", "")
		},
		"another account": func(h *harness, a, b *peer) {
			a.send("2", proto.SignIn{URL: gh, Account: "someone"})
			b.tabs("exact", at(42, gh))
			a.failsWith("2", proto.NoEntry)
		},
		"another site": func(h *harness, a, b *peer) {
			a.send("2", signIn("https://pin.org"))
			b.tabs("exact", at(42, "https://pin.org"))
			want[proto.Approvals](b)
		},
		"never since": func(h *harness, a, b *peer) {
			h.setRules(rule("*", "github.com", "*", "never"))
			calls := h.v.called()
			a.send("2", signIn(gh))
			b.tabs("exact", at(42, gh))
			a.failsWith("2", proto.DeniedByRule)
			if h.v.called() != calls {
				h.Error("the vault was asked")
			}
		},
		"no form is left": func(h *harness, a, b *peer) {
			op := h.begin(a, b, "2")
			b.send(op, done("error", proto.NoForm))
			a.result("2", "failed", "unclear")
			op = h.askedFirst(a, b, "3")
			b.send(op, done("error", proto.NoForm))
			a.failsWith("3", proto.NoForm)
		},
		"locked meanwhile, then cancelled": func(h *harness, a, b *peer) {
			h.v.fail("code", vault.ErrLocked)
			op := h.begin(a, b, "2")
			b.send(op, form(1, "code"))
			want[proto.End](b)
			b.send(op, done("ended", ""))
			if e := a.failsWith("2", proto.VaultLocked); e.AfterSubmit {
				h.Error("nothing was submitted in this call")
			}
			h.v.fail("code", nil)
			op = h.begin(a, b, "3")
			a.send("3", proto.Cancel{})
			want[proto.End](b)
			b.send(op, done("ended", ""))
			a.failsWith("3", proto.Cancelled)
			time.Sleep(14 * time.Minute)
			op = h.begin(a, b, "4")
			b.send(op, done("signed_in", ""))
			a.result("4", "signed_in", "")
		},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(h *harness) {
				h.setRules(ask)
				a, b := h.agent("claude"), h.browser("firefox")
				pause(h, a, b)
				c(h, a, b)
			})
		})
	}
	// Begun under an allow rule that is an ask now.
	bubble(t, func(h *harness) {
		a, b := h.agent("claude"), h.browser("firefox")
		halt(h, a, b, h.begin(a, b, "1"), "1")
		h.setRules(ask)
		op := h.askedFirst(a, b, "2")
		b.send(op, done("signed_in", ""))
		a.result("2", "signed_in", "")
	})
}

// A later step on another host obeys a rule of its own.
func TestLaterHost(t *testing.T) {
	const auth = "https://auth.github.com"
	base := `{"version":1,"default":"ask","rules":[{"agent":"*","site":"github.com","use":"sign_in","action":"ask"}`
	step := form(2, "password")
	step.Origin, step.ActionOrigin = auth, auth
	for name, c := range map[string]struct {
		rules string
		asks  bool
		code  string
	}{
		"covered by the same ask": {base + `]}`, false, ""},
		"only the default":        {`{"version":1,"default":"ask"}`, false, ""},
		"its own ask":             {base + `,{"agent":"claude","site":"auth.github.com","use":"*","action":"ask"}]}`, true, ""},
		"its own never":           {base + `,{"agent":"claude","site":"auth.github.com","use":"*","action":"never"}]}`, false, proto.DeniedByRule},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(h *harness) {
				h.setRules(c.rules)
				a, b := h.agent("claude"), h.browser("firefox")
				op := h.askedFirst(a, b, "1")
				b.send(op, form(1, "username"))
				want[proto.Fill](b)
				time.Sleep(30 * time.Second)
				b.send(op, step)
				if c.code != "" {
					want[proto.End](b)
					b.send(op, done("ended", ""))
					if e := a.failsWith("1", c.code); !e.AfterSubmit {
						t.Error("not marked")
					}
					return
				}
				if c.asks {
					_, m := want[proto.Approvals](b)
					if m.Items[0].Site != "auth.github.com" || len(m.Items[0].Accounts) != 1 {
						t.Error(m)
					}
					time.Sleep(100 * time.Second) // does not count
					b.allowed(m)
				}
				if _, f := want[proto.Fill](b); values(f) != password {
					t.Error(values(f))
				}
				from := start
				if c.asks {
					from = from.Add(100 * time.Second)
				}
				want[proto.End](b)
				if d := time.Since(from); d != 120*time.Second {
					t.Error("ended after", d)
				}
				b.send(op, done("ended", ""))
				a.result("1", "failed", "timeout")
			})
		})
	}
	// Under an allow for the first host, an ask for the later one asks. The
	// page closes before anybody answers.
	bubble(t, func(h *harness) {
		h.setRules(`{"version":1,"default":"ask","rules":[{"agent":"*","site":"github.com","use":"sign_in","action":"allow"},{"agent":"*","site":"auth.github.com","use":"sign_in","action":"ask"}]}`)
		a, b := h.agent("claude"), h.browser("firefox")
		op := h.begin(a, b, "1")
		b.send(op, form(1, "username"))
		want[proto.Fill](b)
		b.send(op, step)
		want[proto.Approvals](b)
		b.send(op, done("failed", "page_closed"))
		if _, m := want[proto.Approvals](b); len(m.Items) != 0 {
			t.Error("the question stays")
		}
		a.result("1", "failed", "page_closed")
	})
}

// The rules change while the vault works or a code is waited for.
func TestRuleChangesBeforeTheFill(t *testing.T) {
	for name, c := range map[string]struct {
		rules string
		needs string
		code  string
	}{
		"never, password":  {rule("*", "github.com", "sign_in", "never"), "password", proto.DeniedByRule},
		"never, code":      {rule("*", "github.com", "sign_in", "never"), "code", proto.DeniedByRule},
		"broken":           {"{", "password", proto.RulesInvalid},
		"never for codes":  {strings.Replace(allowAll, `[{`, `[{"agent":"*","site":"github.com","use":"code","action":"never"},{`, 1), "code", ""},
		"ask, then refuse": {`{"version":1,"default":"ask"}`, "password", proto.RefusedByUser},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(h *harness) {
				a, b := h.agent("claude"), h.browser("firefox")
				h.v.delay["password"] = 2 * time.Second
				op := h.begin(a, b, "1")
				time.Sleep(27 * time.Second) // so that a code has to wait
				b.send(op, form(1, c.needs))
				time.Sleep(time.Second)
				h.setRules(c.rules)
				if strings.HasPrefix(name, "ask") {
					_, m := want[proto.Approvals](b)
					b.send(m.Items[0].ID, proto.Answer{Decision: "refuse"})
					want[proto.Approvals](b)
				}
				want[proto.End](b)
				b.send(op, done("ended", ""))
				if c.code == "" {
					a.result("1", "needs_code", "forbidden_by_rule")
				} else {
					a.failsWith("1", c.code)
				}
			})
		})
	}
}

// A code fetched before the user was asked is too old afterwards.
func TestFreshCodeAfterTheQuestion(t *testing.T) {
	bubble(t, func(h *harness) {
		a, b := h.agent("claude"), h.browser("firefox")
		h.v.delay["code"] = 2 * time.Second
		op := h.begin(a, b, "1")
		b.send(op, form(1, "code"))
		time.Sleep(time.Second)
		h.setRules(`{"version":1,"default":"ask"}`)
		_, m := want[proto.Approvals](b)
		time.Sleep(40 * time.Second)
		b.allowed(m)
		if _, f := want[proto.Fill](b); values(f) != code2 || f.ExpiresAt != start.Add(time.Minute).UnixMilli() {
			t.Error(values(f), f.ExpiresAt)
		}
		b.send(op, done("signed_in", ""))
		a.result("1", "signed_in", "")
	})
}

// The use is on record before the page gets anything, in case we are killed.
func TestStartedLine(t *testing.T) {
	bubble(t, func(h *harness) {
		a, b := h.agent("claude"), h.browser("firefox")
		op := h.begin(a, b, "1")
		b.send(op, form(1, "username"))
		want[proto.Fill](b)
		h.logged(`"agent":"claude","use":"sign_in","site":"github.com"`, `"account":"mo@example.com","decision":"rule","outcome":"started"}`)
		b.send(op, form(2, "password"))
		want[proto.Fill](b)
		b.send(op, done("signed_in", ""))
		a.result("1", "signed_in", "")
		if n := len(h.history()); n != 2 {
			t.Error(h.history())
		}
	})
}

// A vault that is locked halfway leaves the sign-in to be continued.
func TestLockedHalfway(t *testing.T) {
	bubble(t, func(h *harness) {
		a, b := h.agent("claude"), h.browser("firefox")
		op := h.begin(a, b, "1")
		b.send(op, form(1, "username"))
		want[proto.Fill](b)
		h.v.fail("password", vault.ErrLocked)
		b.send(op, form(2, "password"))
		want[proto.End](b)
		b.send(op, done("ended", ""))
		if e := a.failsWith("1", proto.VaultLocked); !e.AfterSubmit {
			t.Error("not marked")
		}
		h.v.fail("password", nil)
		calls := h.v.called()
		op = h.begin(a, b, "2")
		if h.v.called() != calls {
			t.Error("began anew")
		}
		b.send(op, done("signed_in", ""))
		a.result("2", "signed_in", "")
	})
}

// Section 3.7.
func TestThingsBreak(t *testing.T) {
	filled := func(h *harness, a, b *peer) string {
		op := h.begin(a, b, "1")
		b.send(op, form(1, "username", "password"))
		want[proto.Fill](b)
		return op
	}
	run := func(name string, f func(h *harness, a, b *peer)) {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(h *harness) { f(h, h.agent("claude"), h.browser("firefox")) })
		})
	}
	run("browser gone while finding", func(h *harness, a, b *peer) {
		a.send("1", signIn(gh))
		want[proto.FindTabs](b)
		b.close()
		a.failsWith("1", proto.NoBrowser)
	})
	run("browser gone while probing", func(h *harness, a, b *peer) {
		h.begin(a, b, "1")
		b.close()
		a.failsWith("1", proto.NoBrowser)
	})
	run("browser gone after filling", func(h *harness, a, b *peer) {
		filled(h, a, b)
		b.close()
		a.result("1", "failed", "browser_gone")
		h.logged(`"outcome":"failed","reason":"browser_gone"`)
	})
	run("browser gone while the vault thinks", func(h *harness, a, b *peer) {
		h.v.delay["password"] = 20 * time.Second
		op := h.begin(a, b, "1")
		b.send(op, form(1, "password"))
		time.Sleep(time.Second)
		b.close()
		was := time.Now()
		a.result("1", "failed", "browser_gone")
		if time.Since(was) > 0 {
			h.Error("waited for the vault")
		}
	})
	run("page closed while the vault thinks", func(h *harness, a, b *peer) {
		h.v.delay["password"] = 2 * time.Second
		op := h.begin(a, b, "1")
		b.send(op, form(1, "password"))
		time.Sleep(time.Second)
		b.send(op, done("failed", "page_closed"))
		a.result("1", "failed", "page_closed")
		b.quiet() // above all no fill
	})
	run("page changed while the vault thinks", func(h *harness, a, b *peer) {
		h.v.delay["password"] = 2 * time.Second
		op := h.begin(a, b, "1")
		b.send(op, form(1, "password"))
		time.Sleep(time.Second)
		b.send(op, form(2, "username", "password"))
		if _, f := want[proto.Fill](b); f.Step != 2 {
			h.Error("answered the old form")
		}
		b.send(op, done("signed_in", ""))
		a.result("1", "signed_in", "")
	})
	run("agent gone", func(h *harness, a, b *peer) {
		op := filled(h, a, b)
		a.close()
		want[proto.End](b)
		b.send(op, done("ended", ""))
		b.quiet()
		h.logged(`"outcome":"cancelled"`)
	})
	run("cancelled while the vault thinks", func(h *harness, a, b *peer) {
		h.v.delay["password"] = 20 * time.Second
		op := h.begin(a, b, "1")
		b.send(op, form(1, "password"))
		time.Sleep(time.Second)
		a.send("1", proto.Cancel{})
		want[proto.End](b)
		b.send(op, done("ended", ""))
		a.failsWith("1", proto.Cancelled)
	})
	run("no answer to end", func(h *harness, a, b *peer) {
		filled(h, a, b)
		a.send("1", proto.Cancel{})
		want[proto.End](b)
		was := time.Now()
		a.result("1", "failed", "browser_gone")
		if d := time.Since(was); d != 3*time.Second {
			h.Error(d)
		}
		if f := b.next(); f.Type != "closed" { // which makes the page clear itself
			h.Error(f)
		}
	})
	run("not cleared", func(h *harness, a, b *peer) {
		op := filled(h, a, b)
		b.send(op, proto.Done{Outcome: "signed_in"})
		a.result("1", "failed", "unclear")
	})
	run("not cleared on cancel", func(h *harness, a, b *peer) {
		op := filled(h, a, b)
		a.send("1", proto.Cancel{})
		want[proto.End](b)
		b.send(op, proto.Done{Outcome: "ended"})
		a.result("1", "failed", "unclear")
	})
	run("time is up", func(h *harness, a, b *peer) {
		op := filled(h, a, b)
		want[proto.End](b)
		if d := time.Since(start); d != 120*time.Second {
			h.Error(d)
		}
		b.send(op, done("ended", ""))
		a.result("1", "failed", "timeout")
	})
	run("asking does not count", func(h *harness, a, b *peer) {
		h.setRules(`{"version":1,"default":"ask"}`)
		a.send("1", signIn(gh))
		b.tabs("exact", at(42, gh))
		_, q := want[proto.Approvals](b)
		time.Sleep(100 * time.Second)
		b.send(q.Items[0].ID, proto.Answer{Decision: "allow_once"})
		want[proto.Approvals](b)
		op, _ := want[proto.Start](b)
		want[proto.End](b)
		if d := time.Since(start); d != 220*time.Second {
			h.Error(d)
		}
		b.send(op, done("ended", ""))
		a.result("1", "failed", "timeout")
	})
	run("vault hangs", func(h *harness, a, b *peer) {
		h.v.delay["find"] = time.Hour
		a.send("1", signIn(gh))
		b.tabs("exact", at(42, gh))
		a.failsWith("1", proto.VaultTimeout)
		if d := time.Since(start); d != 30*time.Second {
			h.Error(d)
		}
	})
	run("vault panics", func(h *harness, a, b *peer) {
		h.v.before = func(what string) {
			if what == "password" {
				panic(password)
			}
		}
		op := h.begin(a, b, "1")
		b.send(op, form(1, "password"))
		want[proto.End](b)
		b.send(op, done("ended", ""))
		a.failsWith("1", proto.Internal)
	})
	run("extension sends rubbish", func(h *harness, a, b *peer) {
		op := filled(h, a, b)
		b.raw(`{"type":"form","id":"` + op + `","step":"two"}`)
		b.failsWith(op, proto.BadRequest)
		want[proto.End](b)
		b.send(op, done("ended", ""))
		a.result("1", "failed", "unclear")
	})
	run("tab is not loaded", func(h *harness, a, b *peer) {
		b.send(h.begin(a, b, "1"), done("error", proto.TabNotLoaded))
		a.failsWith("1", proto.TabNotLoaded)
	})
	run("tab is hidden after a step", func(h *harness, a, b *peer) {
		op := filled(h, a, b)
		b.send(op, done("error", proto.TabHidden))
		if e := a.failsWith("1", proto.TabHidden); !e.AfterSubmit {
			h.Error("not marked")
		}
		h.setRules(`{"version":1,"default":"never","rules":[{"agent":"claude","site":"github.com","use":"sign_in","action":"allow"}]}`)
		calls := h.v.called()
		op = h.begin(a, b, "1") // goes on, without looking for the entry
		if h.v.called() != calls {
			h.Error("began anew")
		}
		b.send(op, done("signed_in", ""))
		a.result("1", "signed_in", "")
	})
	run("extension names a daemon error", func(h *harness, a, b *peer) {
		b.send(h.begin(a, b, "1"), done("error", proto.DeniedByRule))
		a.failsWith("1", proto.Internal)
	})
	run("no history, no secret", func(h *harness, a, b *peer) {
		os.Mkdir(filepath.Join(h.home, "history.jsonl"), 0o700)
		op := h.begin(a, b, "1")
		b.send(op, form(1, "password"))
		want[proto.End](b)
		b.send(op, done("ended", ""))
		a.failsWith("1", proto.Internal)
		if h.v.called() != "find" {
			h.Error(h.v.called())
		}
	})
	run("daemon stops", func(h *harness, a, b *peer) {
		op := filled(h, a, b)
		over := make(chan struct{})
		go func() { h.s.shutdown(); close(over) }()
		want[proto.End](b)
		b.send(op, done("ended", ""))
		a.failsWith("1", proto.Cancelled)
		if f := a.next(); f.Type != "closed" {
			h.Error(f)
		}
		<-over
	})
}

// A page that sends itself after the user name never got the password, so it
// may be given in the next step. One that got it never gets it again.
func TestPasswordThatWasNotFilled(t *testing.T) {
	again := func(step int, filled []string) proto.Form {
		f := form(step, "username", "password")
		f.Filled = filled
		return f
	}
	for name, c := range map[string]struct {
		forms []proto.Form // after the first
		fills int
	}{
		"only the user name":               {[]proto.Form{again(2, []string{"username"})}, 2},
		"nothing":                          {[]proto.Form{again(2, []string{})}, 2},
		"both":                             {[]proto.Form{again(2, []string{"username", "password"})}, 1},
		"not said":                         {[]proto.Form{again(2, nil)}, 1},
		"said too late":                    {[]proto.Form{again(2, []string{"username"}), again(3, []string{"username", "password"}), again(4, []string{"username"})}, 2},
		"a step without a password before": {[]proto.Form{form(2, "username"), again(3, []string{"username"})}, 1},
		"stale":                            {[]proto.Form{func() proto.Form { f := again(2, []string{}); f.Stale = true; return f }()}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(h *harness) {
				a, b := h.agent("claude"), h.browser("firefox")
				op := h.begin(a, b, "1")
				b.send(op, form(1, "username", "password"))
				want[proto.Fill](b)
				fills := 1
				for _, f := range c.forms {
					b.send(op, f)
					m := b.next()
					if m.Type == "end" {
						b.send(op, done("ended", ""))
						if f.Stale {
							a.result("1", "needs_user", "unknown")
						} else {
							a.result("1", "failed", "rejected")
						}
						if fills != c.fills {
							t.Errorf("%d fills", fills)
						}
						return
					}
					if fill := m.Message.(proto.Fill); fill.Values.Password != (vault.Secret{}) {
						fills++
					}
				}
				b.send(op, done("signed_in", ""))
				a.result("1", "signed_in", "")
				if fills != c.fills {
					t.Errorf("%d fills", fills)
				}
			})
		})
	}
}
