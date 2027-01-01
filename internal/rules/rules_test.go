package rules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mh-anwar/yggdrasil/internal/proto"
)

const dir = "../../testdata/protocol/rules/"

func read(t *testing.T, name string, v any) {
	t.Helper()
	b, err := os.ReadFile(dir + name)
	if err == nil {
		err = json.Unmarshal(b, v)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestDecisions(t *testing.T) {
	var f struct {
		Rules string
		Cases []struct {
			Agent, Through, Site, Use, Program, Want, Why string
			Inline                                        bool
		}
	}
	read(t, "decisions.json", &f)
	s, err := Load(dir + f.Rules)
	if err != nil || len(f.Cases) == 0 {
		t.Fatal(err)
	}
	for _, c := range f.Cases {
		if got := s.DecideFor(c.Agent, c.Use, c.Site, Way{Path: c.Program, Inline: c.Inline, Through: c.Through}); string(got) != c.Want {
			t.Errorf("%s: got %s, want %s", c.Why, got, c.Want)
		}
	}
	again, err := Parse(s.JSON())
	if err != nil || string(again.JSON()) != string(s.JSON()) {
		t.Error("JSON does not survive", err)
	}
}

func TestInvalid(t *testing.T) {
	var cases []struct {
		Why  string
		Rule json.RawMessage
	}
	read(t, "invalid.json", &cases)
	for _, c := range cases {
		s, err := Parse([]byte(`{"version":1,"default":"ask","rules":[` + string(c.Rule) + `]}`))
		if err == nil {
			t.Errorf("%s: accepted as %v", c.Why, s)
		}
	}
	const good = `{"agent":"a","site":"x.test","use":"*","action":"never"}`
	for _, f := range []string{
		``, `null`, `[]`, `{}`, `{"version":2,"default":"ask","rules":[]}`, `{"version":1,"default":"allow","rules":[]}`,
		`{"version":1,"rules":[]}`, `{"version":1,"default":"ask","rules":[]} x`, `{"version":1,"default":"ask","rules":[]}{}`,
		`{"version":1,"default":"ask","rule":[]}`,
		`{"version":1,"default":"never","allow_browser_sign_ins":true}`,
		`{"version":1,"default":"ask","rules":[` + good + `],"rules":[]}`,
		`{"version":1,"default":"ask","rules":[` + good + `],"Rules":[]}`,
		`{"version":1,"default":"ask","rules":[{"agent":"a","site":"x.test","use":"*","action":"never","action":"allow"}]}`,
		`{"version":1,"default":"ask","rules":[` + good + `,]}`,
	} {
		if _, err := Parse([]byte(f)); err == nil {
			t.Errorf("accepted %s", f)
		}
	}
	if _, err := Parse([]byte(`{"version":1,"default":"ask","rules":[` + good + `]}`)); err != nil {
		t.Error(err)
	}
}

func TestErrorsNameThePlace(t *testing.T) {
	_, err := Parse([]byte("{\"version\":1,\n\"default\":\"ask\",\n\"rules\":[\n{\"nope\":1}]}"))
	if err == nil || !strings.HasPrefix(err.Error(), "line 4") {
		t.Error(err)
	}
	_, err = Parse([]byte(`{"version":1,"default":"ask","rules":[{"agent":"a","site":"x.test","use":"*","action":"ask"},{"agent":"a","site":"com","use":"*","action":"ask"}]}`))
	if err == nil || !strings.HasPrefix(err.Error(), "rule 2") {
		t.Error(err)
	}
}

func TestStrictestWins(t *testing.T) {
	r := func(agent, site, use, action string) proto.Rule {
		return proto.Rule{Agent: agent, Site: site, Use: use, Action: action}
	}
	s := &Set{Version: 1, Default: "never", Rules: []proto.Rule{
		r("a", "x.test", "sign_in", "allow"), r("*", "*", "sign_in", "ask"), r("a", "y.x.test", "*", "never"),
		r("b", "z.test", "sign_in", "allow"), {Agent: "b", Site: "z.test", Use: "command", Program: "/usr/bin/gh", Action: "allow"},
	}}
	for _, c := range []struct {
		agent, use, host string
		want             Action
	}{
		{"a", SignIn, "x.test", Ask}, {"a", SignIn, "q.y.x.test", Never}, {"a", Command, "x.test", Never},
		{"b", Command, "z.test", Allow}, {"b", SignIn, "z.test", Ask}, {"b", Code, "z.test", Allow},
		{"a", Code, "y.x.test", Never}, {"b", "read", "z.test", Never}, {"b", Any, "z.test", Never}, {"b", Command, "", Never},
	} {
		if got := s.DecideFor(c.agent, c.use, c.host, Way{Path: "/usr/bin/gh"}); got != c.want {
			t.Errorf("%v: %s", c, got)
		}
	}
}

func TestWithAndMissingFile(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "rules.json"))
	if err != nil || s.Decide("a", SignIn, "x.test") != Ask {
		t.Fatal(err)
	}
	if _, err := Load(""); err == nil {
		t.Error("no home folder must not mean no rules")
	}
	r := proto.Rule{Agent: "a", Site: "x.test", Use: SignIn, Action: "allow"}
	one, err := s.With(r)
	if err != nil || len(s.Rules) != 0 || one.Decide("a", SignIn, "x.test") != Allow {
		t.Fatal(err, s, one)
	}
	r.Action = "never"
	two, _ := one.With(r)
	if len(two.Rules) != 1 || two.Decide("a", SignIn, "x.test") != Never || one.Decide("a", SignIn, "x.test") != Allow {
		t.Error(one, two)
	}
	if len(two.Without(r).Rules) != 0 {
		t.Error("Without")
	}
	r.Site, r.Action = "co.uk", "allow"
	if _, err := s.With(r); err == nil {
		t.Error("invalid rule accepted")
	}
}

func TestPublicSuffix(t *testing.T) {
	r := proto.Rule{Agent: "a", Site: "netlify.app", Use: SignIn}
	for action, ok := range map[Action]bool{Never: true, Ask: false, Allow: false} {
		if r.Action = string(action); (Check(r) == nil) != ok {
			t.Error(action, Check(r))
		}
	}
	s := &Set{Version: 1, Default: "ask"}
	r.Action = "never"
	n, err := s.With(r)
	if err != nil || n.Decide("a", SignIn, "netlify.app") != Never || n.Decide("a", SignIn, "x.netlify.app") != Never {
		t.Error(err, n)
	}
	if s.CanAllow("a", SignIn, "netlify.app", Way{}) || !s.CanAllow("a", SignIn, "x.netlify.app", Way{}) {
		t.Error("CanAllow")
	}
}

func TestQuestionsAboutRules(t *testing.T) {
	r := func(agent, site, use, action string) proto.Rule {
		return proto.Rule{Agent: agent, Site: site, Use: use, Action: action}
	}
	s := &Set{Version: 1, Default: "ask", Rules: []proto.Rule{
		r("a", "x.test", SignIn, "ask"), r("*", "auth.x.test", Any, "ask"), r("*", "z.test", Command, "never"),
	}}
	if !s.CanAllow("a", SignIn, "x.test", Way{}) { // it would replace the ask
		t.Error("the same rule is in its own way")
	}
	if s.CanAllow("a", SignIn, "auth.x.test", Way{}) || s.CanAllow("a", SignIn, "www.x.test", Way{}) || !s.CanAllow("b", SignIn, "x.test", Way{}) {
		t.Error("CanAllow")
	}
	if s.AsksFor("a", "www.x.test", "x.test", Way{}) || !s.AsksFor("a", "auth.x.test", "x.test", Way{}) ||
		!s.AsksFor("a", "www.x.test", "", Way{}) || s.AsksFor("a", "other.test", "", Way{}) {
		t.Error("AsksFor")
	}
	if !s.HasNever("a", Way{Path: "/usr/bin/gh"}) || (&Set{Rules: s.Rules[:2]}).HasNever("a", Way{}) {
		t.Error("HasNever")
	}
}

func TestPrograms(t *testing.T) {
	gh, sh := Way{Path: "/usr/bin/gh"}, Way{Path: "/usr/bin/sh", Inline: true}
	allow := func(p Way) proto.Rule {
		return proto.Rule{Agent: "a", Site: "x.test", Use: Command, Program: p.Path, Action: string(Allow)}
	}
	s := &Set{Version: 1, Default: "ask"}
	s, err := s.With(allow(gh))
	if err != nil {
		t.Fatal(err)
	}
	if s, err = s.With(allow(sh)); err != nil || len(s.Rules) != 2 {
		t.Fatal(err, s)
	}
	for _, c := range []struct {
		p    Way
		want Action
	}{{gh, Allow}, {sh, Ask}, {Way{Path: "/usr/bin/sh"}, Allow}, {Way{Path: "/tmp/gh"}, Ask}, {Way{Path: gh.Path, Inline: true}, Ask}, {Way{}, Ask}} {
		if got := s.DecideFor("a", Command, "x.test", c.p); got != c.want {
			t.Errorf("%v: %s", c.p, got)
		}
	}
	if s.Decide("a", Command, "x.test") != Ask {
		t.Error("allowed without a program")
	}
	if s.CanAllow("a", Command, "x.test", sh) || !s.CanAllow("a", Command, "y.test", gh) || s.CanAllow("a", Command, "y.test", Way{}) {
		t.Error("CanAllow")
	}
	// Never is for all programs, unless it names one.
	never, _ := s.With(proto.Rule{Agent: "a", Site: "x.test", Use: Command, Action: string(Never)})
	if never.DecideFor("a", Command, "x.test", gh) != Never || !never.Forbids("a", "x.test", sh) {
		t.Error("never")
	}
	never, _ = s.With(proto.Rule{Agent: "a", Site: "x.test", Use: Command, Program: gh.Path, Action: string(Never)})
	if len(never.Rules) != 2 || never.DecideFor("a", Command, "x.test", gh) != Never || never.Forbids("a", "x.test", sh) {
		t.Error("never for one", never)
	}
	_, err = Parse([]byte(`{"version":1,"default":"ask","rules":[{"agent":"a","site":"x.test","use":"command","action":"allow"}]}`))
	if err == nil || !strings.Contains(err.Error(), `add "program"`) {
		t.Error(err)
	}
}

func TestThrough(t *testing.T) {
	surf := Way{Through: "agentsurf"}
	plain := proto.Rule{Agent: "a", Site: "x.test", Use: SignIn, Action: "allow"}
	s, err := (&Set{Version: 1, Default: "ask"}).With(plain)
	if err != nil || s.Decide("a", SignIn, "x.test") != Allow || s.DecideFor("a", SignIn, "x.test", surf) != Ask {
		t.Error("an allow for browsers reaches through a surface", err)
	}
	if !s.CanAllow("a", SignIn, "x.test", surf) {
		t.Error("CanAllow")
	}
	through := plain
	through.Through = "agentsurf"
	s, err = s.With(through)
	if err != nil || len(s.Rules) != 2 || s.DecideFor("a", SignIn, "x.test", surf) != Allow || s.DecideFor("a", SignIn, "x.test", Way{Through: "other"}) != Ask {
		t.Error(s, err)
	}
	only := s.Without(plain)
	if only.Decide("a", SignIn, "x.test") != Ask {
		t.Error("an allow for a surface reaches into browsers")
	}
	never, _ := s.With(proto.Rule{Agent: "a", Site: "x.test", Use: Any, Action: "never"})
	if never.DecideFor("a", SignIn, "x.test", surf) != Never || never.DecideFor("a", Code, "x.test", surf) != Never {
		t.Error("never for an agent does not hold through a surface")
	}
	ask, _ := s.With(proto.Rule{Agent: "a", Site: "x.test", Use: Any, Action: "ask"})
	if ask.DecideFor("a", SignIn, "x.test", surf) != Ask {
		t.Error("nor does ask")
	}
}

func TestBrowserDefault(t *testing.T) {
	s, err := Parse([]byte(`{"version":1,"default":"ask","allow_browser_sign_ins":true,"rules":[
 {"agent":"*","site":"example.com","use":"sign_in","action":"never"},
 {"agent":"*","site":"example.org","use":"sign_in","action":"ask"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		host, use, through string
		want               Action
	}{
		{"mail.example.com", SignIn, "", Never},
		{"example.org", SignIn, "", Ask},
		{"example.net", SignIn, "", Allow},
		{"example.net", SignIn, "agentsurf", Ask},
		{"example.net", Command, "", Ask},
	} {
		if got := s.DecideFor("claude", c.use, c.host, Way{Through: c.through}); got != c.want {
			t.Errorf("%+v: got %s", c, got)
		}
	}
}
