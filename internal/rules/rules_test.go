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
		Cases []struct{ Agent, Site, Use, Want, Why string }
	}
	read(t, "decisions.json", &f)
	s, err := Load(dir + f.Rules)
	if err != nil || len(f.Cases) == 0 {
		t.Fatal(err)
	}
	for _, c := range f.Cases {
		if got := s.Decide(c.Agent, c.Use, c.Site); string(got) != c.Want {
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
		r("b", "z.test", "*", "allow"),
	}}
	for _, c := range []struct {
		agent, use, host string
		want             Action
	}{
		{"a", SignIn, "x.test", Ask}, {"a", SignIn, "q.y.x.test", Never}, {"a", Command, "x.test", Never},
		{"b", Command, "z.test", Allow}, {"b", SignIn, "z.test", Ask}, {"b", Code, "z.test", Allow},
		{"a", Code, "y.x.test", Never}, {"b", "read", "z.test", Never}, {"b", Any, "z.test", Never}, {"b", Command, "", Never},
	} {
		if got := s.Decide(c.agent, c.use, c.host); got != c.want {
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
	if s.CanAllow("a", SignIn, "netlify.app") || !s.CanAllow("a", SignIn, "x.netlify.app") {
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
	if !s.CanAllow("a", SignIn, "x.test") { // it would replace the ask
		t.Error("the same rule is in its own way")
	}
	if s.CanAllow("a", SignIn, "auth.x.test") || s.CanAllow("a", SignIn, "www.x.test") || !s.CanAllow("b", SignIn, "x.test") {
		t.Error("CanAllow")
	}
	if s.AsksFor("a", SignIn, "www.x.test", "x.test") || !s.AsksFor("a", SignIn, "auth.x.test", "x.test") ||
		!s.AsksFor("a", SignIn, "www.x.test", "") || s.AsksFor("a", SignIn, "other.test", "") {
		t.Error("AsksFor")
	}
	if !s.HasNever("a", Command) || s.HasNever("a", SignIn) {
		t.Error("HasNever")
	}
}
