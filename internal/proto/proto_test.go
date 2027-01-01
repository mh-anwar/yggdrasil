package proto

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mh-anwar/yggdrasil/internal/vault"
)

const fixtures = "../../testdata/protocol/"

type fixture struct {
	From    string          `json:"from"`
	Message json.RawMessage `json:"message"`
}

func load(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, v)
	}
	if err != nil {
		t.Fatal(path, err)
	}
}

func sameJSON(t *testing.T, got, want []byte) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// Equal JSON after a round trip also shows that no field was ignored.
func roundTrip(t *testing.T, raw []byte) Frame {
	t.Helper()
	f, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if f.Message.Type() != f.Type {
		t.Errorf("%T decoded from %s", f.Message, f.Type)
	}
	out, err := Encode(f.ID, f.Message)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "\n") {
		t.Error("more than one line")
	}
	sameJSON(t, out, raw)
	return f
}

func TestMessages(t *testing.T) {
	files, _ := filepath.Glob(fixtures + "messages/*.json")
	if len(files) == 0 {
		t.Fatal("no fixtures")
	}
	seen := map[string]bool{}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			var x fixture
			load(t, file, &x)
			f := roundTrip(t, x.Message)
			seen[f.Type] = true

			role := map[string]string{"agent": RoleAgent, "user": RoleUser, "extension": RoleBrowser}[x.From]
			if got := Allowed(RoleSurface, f.Type); got != slices.Contains([]string{"surface_action", "surface_access", "sign_in", "cancel", "tabs", "form", "done", "pong"}, f.Type) {
				t.Errorf("a surface and %s: %v", f.Type, got)
			}
			for _, r := range []string{RoleAgent, RoleUser, RoleBrowser} {
				want := r == role && f.Type != "hello" || f.Type == "cancel" && r != RoleBrowser || (f.Type == "answer" || f.Type == "sign_ins") && r != RoleAgent
				if Allowed(r, f.Type) != want {
					t.Errorf("Allowed(%s, %s) = %v", r, f.Type, !want)
				}
			}

			r, ok := f.Message.(Result)
			if !ok {
				return
			}
			var into any
			switch name := filepath.Base(file); name {
			case "result-empty.json":
			case "result-secrets.json":
				into = new(SecretsResult)
			case "result-questions.json":
				into = new(Approvals)
			case "result-answer.json":
				into = new(AnswerResult)
			case "result-status.json":
				into = new(Status)
			default:
				into = new(SignInResult)
			}
			if into != nil {
				if err := r.Into(into); err != nil {
					t.Fatal(err)
				}
			}
			again, err := NewResult(into)
			if err != nil {
				t.Fatal(err)
			}
			sameJSON(t, again.Body, r.Body)
			if s, ok := into.(*SignInResult); ok && s.Message != NewSignInResult(s.Status, s.Reason).Message {
				t.Errorf("text differs: %s", s.Message)
			}
		})
	}
	for typ := range kinds {
		if !seen[typ] {
			t.Errorf("no fixture for %s", typ)
		}
	}
}

func TestConversations(t *testing.T) {
	files, _ := filepath.Glob(fixtures + "conversations/*.json")
	if len(files) == 0 {
		t.Fatal("no fixtures")
	}
	for _, file := range files {
		var xs []fixture
		load(t, file, &xs)
		for _, x := range xs {
			roundTrip(t, x.Message)
		}
	}
}

func TestTexts(t *testing.T) {
	var errs map[string]struct{ Message string }
	load(t, fixtures+"errors.json", &errs)
	if len(errs) != len(errorTexts) {
		t.Errorf("%d error codes, want %d", len(errorTexts), len(errs))
	}
	for code, e := range errs {
		if got := NewError(code); got.Code != code || got.Message != e.Message {
			t.Errorf("%s: %v", code, got)
		}
	}
	var outs []struct{ Status, Reason, Message string }
	load(t, fixtures+"outcomes.json", &outs)
	if len(outs) != len(outcomeTexts) {
		t.Errorf("%d outcomes, want %d", len(outcomeTexts), len(outs))
	}
	for _, o := range outs {
		if got := NewSignInResult(o.Status, o.Reason); got.Status != o.Status || got.Reason != o.Reason || got.Message != o.Message {
			t.Errorf("%v: %v", o, got)
		}
	}
	if NewError("nonsense").Code != Internal || NewSignInResult("nonsense", "").Reason != "unclear" {
		t.Error("unknown codes must not pass")
	}
}

func TestLimits(t *testing.T) {
	var l map[string]any
	load(t, fixtures+"limits.json", &l)
	for name, got := range map[string]int{
		"message_bytes": MaxMessage, "id_chars": MaxID, "url_chars": MaxURL, "account_chars": MaxAccount, "program_chars": MaxProgram, "field_chars": MaxName, "variable_chars": MaxName,
		"secrets_per_command": MaxSecrets, "secret_bytes_max": MaxSecret,
		"secret_bytes_min_for_command": MinSecret, "steps": MaxSteps,
	} {
		if l[name] != float64(got) {
			t.Errorf("%s = %d, want %v", name, got, l[name])
		}
	}
}

func TestDecodeRefuses(t *testing.T) {
	for _, s := range []string{"", "{nope", "null", "[]", `"x"`, `{"type":"ping"}{}`, "{\"type\":\"p\xff\"}",
		`{"type":"ping","x":"` + strings.Repeat("a", MaxMessage) + `"}`} {
		if _, err := Decode([]byte(s)); err != ErrMalformed {
			t.Errorf("%.40q: %v", s, err)
		}
	}
	long := strings.Repeat("a", MaxURL+1)
	for _, s := range []string{
		`{}`, `{"type":7}`, `{"type":"nope","id":"1"}`, `{"type":"sign_in","url":"x"}`,
		`{"type":"status","id":7}`, `{"type":"status","id":"` + strings.Repeat("a", MaxID+1) + `"}`,
		`{"type":"sign_in","id":"1"}`, `{"type":"sign_in","id":"1","url":7}`, `{"type":"sign_in","id":"1","url":"` + long + `"}`,
		`{"type":"sign_in","id":"1","url":"x","tab_id":1.5}`,
		`{"type":"sign_in","id":"1","url":"x","account":"` + long + `"}`,
		`{"type":"secrets","id":"1","program":"gh","secrets":{}}`,
		`{"type":"secrets","id":"1","program":"gh","secrets":{"A=B":{"url":"x"}}}`,
		`{"type":"secrets","id":"1","program":"gh","secrets":{"A":{}}}`,
		`{"type":"secrets","id":"1","program":"` + long[:1025] + `","secrets":{"A":{"url":"x"}}}`,
		`{"type":"secrets","id":"1","program":"x","secrets":{"A":{"url":"x","field":"` + long[:129] + `"}}}`,
		`{"type":"secrets","id":"1","program":"x","secrets":{"` + long[:129] + `":{"url":"x"}}}`,
		`{"type":"unlock","id":"1","provider":"bitwarden"}`,
		`{"type":"unlock","id":"1","provider":"bitwarden","secret":7}`,
		`{"type":"hello","role":"user"}`, `{"type":"hello","protocol":1,"role":"root"}`,
		`{"type":"hello","protocol":1,"role":"agent","agent":"Claude"}`,
		`{"type":"hello","protocol":1,"role":"browser"}`,
		`{"type":"hello","protocol":1,"role":"surface","browser":"agentsurf"}`, `{"type":"hello","protocol":1,"role":"surface","agent":"a"}`,
		`{"type":"hello","protocol":1,"role":"surface","agent":"a","browser":"firefox"}`, `{"type":"hello","protocol":1,"role":"surface","agent":"a","browser":"chromium-2"}`,
		`{"type":"hello","protocol":1,"role":"surface","agent":"a","browser":"Agent Surf"}`,
		`{"type":"tabs","id":"1","match":"exact","tabs":[]}`, `{"type":"tabs","id":"1","match":"near","tabs":[]}`,
		`{"type":"form","id":"1","step":1,"origin":"o","action_origin":"o","needs":[]}`,
		`{"type":"form","id":"1","step":1,"origin":"o","action_origin":"o","needs":["code","code"]}`,
		`{"type":"form","id":"1","step":1,"origin":"o","needs":["code"]}`,
		`{"type":"form","id":"1","step":2,"origin":"o","action_origin":"o","needs":["code"],"filled":["seed"]}`,
		`{"type":"form","id":"1","step":0,"origin":"o","action_origin":"o","needs":["code"]}`,
		`{"type":"done","id":"1","outcome":"failed","cleared":true}`,
		`{"type":"done","id":"1","outcome":"needs_code","reason":"none_in_vault","cleared":true}`,
		`{"type":"done","id":"1","outcome":"error","reason":"my text","cleared":true}`,
		`{"type":"answer","id":"1","decision":"yes"}`,
		`{"type":"fill","id":"1","step":1,"origin":"o","values":{"code":"1"}}`,
	} {
		if f, err := Decode([]byte(s)); !errors.Is(err, NewError(BadRequest)) || f.Message != nil {
			t.Errorf("%.80s: %v", s, err)
		}
	}
	f, _ := Decode([]byte(`{"type":"sign_in","id":"9"}`))
	if f.ID != "9" {
		t.Error("the id is needed to answer")
	}
	if _, err := Decode([]byte(`{"type":"hello","protocol":2,"role":"new"}`)); err != nil {
		t.Error("another protocol must get version_mismatch, not bad_request")
	}
	if _, err := Decode([]byte(`{"type":"ping","new":1}`)); err != nil {
		t.Error("unknown fields are ignored")
	}
}

func TestEncode(t *testing.T) {
	for _, c := range []struct {
		m    Message
		id   string
		want string
	}{
		{Approvals{}, "", `{"type":"approvals","items":[]}`},
		{Approvals{Items: []Approval{{ID: "a"}}}, "", `{"type":"approvals","items":[{"id":"a","agent":"","use":"","site":"","accounts":[],"always":false,"expires_at":0}]}`},
		{Tabs{Match: "none"}, "1", `{"type":"tabs","id":"1","match":"none","tabs":[]}`},
		{Rules{Default: "ask"}, "1", `{"type":"rules","id":"1","default":"ask","rules":[]}`},
		{End{}, "1", `{"type":"end","id":"1"}`},
		{Unlock{"b", vault.NewSecret([]byte("<&>\u2028\n\x00"))}, "1", `{"type":"unlock","id":"1","provider":"b","secret":"<&>\u2028\n\u0000"}`},
	} {
		got, err := Encode(c.id, c.m)
		if err != nil || string(got) != c.want {
			t.Errorf("got %s, %v\nwant %s", got, err, c.want)
		}
	}
	wiped := vault.NewSecret([]byte("test"))
	wiped.Wipe()
	for name, f := range map[string]Frame{
		"no id":     {ID: "", Message: End{}},
		"id":        {ID: "1", Message: Ping{}},
		"wiped":     {ID: "1", Message: Unlock{"b", wiped}},
		"not UTF-8": {ID: "1", Message: Unlock{"b", vault.NewSecret([]byte("\xff"))}},
		"too long":  {ID: "1", Message: SignIn{URL: strings.Repeat("a", MaxMessage)}},
	} {
		if _, err := Encode(f.ID, f.Message); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestPrintingHidesSecrets(t *testing.T) {
	const secret = "test-hunter2"
	s := vault.NewSecret([]byte(secret))
	r, err := NewResult(SecretsResult{map[string]vault.Secret{"K": s}})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []Message{r, Unlock{"b", s}, AddCode{"u", "a", s}, Fill{Values: Values{"u", s, s}}} {
		f := Frame{Message: m}
		for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
			out := fmt.Sprintf(verb, f)
			if strings.Contains(out, secret) || strings.Contains(out, "116 101 115 116") || strings.Contains(out, "0x74, 0x65") {
				t.Errorf("%s of %T: %s", verb, m, out)
			}
		}
	}
}
