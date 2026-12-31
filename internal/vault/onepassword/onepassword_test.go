//go:build unix

package onepassword

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/site"
	"github.com/mh-anwar/yggdrasil/internal/vault"
	"github.com/mh-anwar/yggdrasil/internal/vault/fakeprogram"
)

const token = "ops_test-token"

var version = "2.30.3"

func start(t *testing.T, body string) (*fakeprogram.Program, *Provider) {
	t.Setenv("OP_CONNECT_HOST", "http://wrong")
	t.Setenv("OP_CONNECT_TOKEN", "wrong")
	t.Setenv("SOME_SECRET", "of the caller")
	fix, _ := filepath.Abs("../../../testdata/protocol/vault")
	op := fakeprogram.New(t, "op", "F='"+fix+"'\n"+`
echo "secret error text $OP_SERVICE_ACCOUNT_TOKEN" >&2
V=`+version+`
[ "$OP_SERVICE_ACCOUNT_TOKEN" = `+token+` ] || exit 1
case "$*" in
`+body+`
"vault list --format json") echo '[]';;
"--version") echo ${V:-2.30.3};;
"item list --vault Agents --categories Login,API Credential --format json") cat "$F/op-item-list.json";;
"item get opitem0000000000000000001 --vault opvault000000000000000001 --format json --reveal") cat "$F/op-item-get.json";;
"item get opitem0000000000000000001 --vault opvault000000000000000001 --format json") cat "$F/op-item-get.json";;
*) exit 9;;
esac`)
	return op, New(op.Path, []string{"Agents"})
}

func check(t *testing.T, op *fakeprogram.Program) {
	t.Helper()
	for _, c := range op.Calls() {
		if strings.Contains(c.Args, "test-") {
			t.Errorf("a secret in the arguments: %s", c.Args)
		}
		if c.Env["OP_SERVICE_ACCOUNT_TOKEN"] == "" || c.Env["OP_BIOMETRIC_UNLOCK_ENABLED"] != "false" {
			t.Errorf("environment of %s", c.Args)
		}
		for _, k := range []string{"OP_CONNECT_HOST", "OP_CONNECT_TOKEN", "SOME_SECRET"} {
			if c.Env[k] != "" {
				t.Errorf("%s was passed on", k)
			}
		}
	}
}

const id = "opvault000000000000000001/opitem0000000000000000001"

func TestOnePasswordNotTriedForReal(t *testing.T) {
	op, p := start(t, "")
	gh, _ := site.Page("https://github.com")
	other, _ := site.Page("https://example.com")
	if _, err := p.Find(t.Context(), gh); err != vault.ErrLocked || p.State(t.Context()) != vault.Locked || len(op.Calls()) > 0 {
		t.Error("without a token op must not run", err)
	}
	if err := p.Unlock(t.Context(), vault.NewSecret([]byte("test-wrong"))); err != vault.ErrRefused || p.HoldsKey() {
		t.Error("wrong token", err)
	}
	if err := p.Unlock(t.Context(), vault.NewSecret([]byte(token))); err != nil || !p.HoldsKey() {
		t.Fatal(err)
	}
	if s := p.State(t.Context()); s != vault.Ready {
		t.Error(s)
	}
	es, err := p.Find(t.Context(), gh)
	if err != nil || len(es) != 1 || es[0].ID != id || es[0].Username != "mo@example.com" || es[0].Name != "GitHub" {
		t.Fatal(es, err)
	}
	if es, err := p.Find(t.Context(), other); err != nil || len(es) != 0 {
		t.Error(es, err)
	}
	for f, want := range map[vault.Field]string{vault.Password: "test-op-password", vault.Username: "mo@example.com", "api-key": "test-op-api-key"} {
		if s, err := p.Get(t.Context(), gh, id, f); err != nil || string(s.Reveal()) != want {
			t.Errorf("%s: %q %v", f, s.Reveal(), err)
		}
	}
	for _, f := range []vault.Field{vault.Code, "nope"} {
		if _, err := p.Get(t.Context(), gh, id, f); err != vault.ErrNoField {
			t.Errorf("%s: %v", f, err)
		}
	}
	if _, err := p.Get(t.Context(), other, id, vault.Password); err != vault.ErrRefused {
		t.Error("gave a password for another site", err)
	}
	check(t, op)
}

func TestOnePasswordCodeNotTriedForReal(t *testing.T) {
	const item = `{"id":"i","title":"GitHub","vault":{"id":"v"},"urls":[{"href":"https://github.com"}],"fields":[{"id":"TOTP_1","type":"OTP","label":"one-time password","value":"otpauth://totp/x?secret=test-seed&period=60","totp":"111111"}]}`
	op, p := start(t, `
"item get i --vault v --format json"*) echo '`+item+`';;
"item get i --vault v --otp") echo 492039;;`)
	gh, _ := site.Page("https://github.com")
	if err := p.Unlock(t.Context(), vault.NewSecret([]byte(token))); err != nil {
		t.Fatal(err)
	}
	if s, err := p.Get(t.Context(), gh, "v/i", vault.Code); err != nil || string(s.Reveal()) != "492039" || s.CodePeriod() != time.Minute {
		t.Errorf("%q %v", s.Reveal(), err)
	}
	if s, err := p.Get(t.Context(), gh, "v/i", "one-time password"); err != vault.ErrNoField {
		t.Errorf("the seed came out: %q", s.Reveal())
	}
	check(t, op)
	if _, err := New("/no/such/op", []string{"A"}).op(t.Context(), token, "x"); err != vault.ErrNotRunning {
		t.Error(err)
	}
}

func TestOldOnePasswordNotTriedForReal(t *testing.T) {
	defer func(v string) { version = v }(version)
	version = "2.29.1"
	_, p := start(t, "")
	if err := p.Unlock(t.Context(), vault.NewSecret([]byte(token))); err != vault.ErrTooOld || p.HoldsKey() {
		t.Error(err)
	}
	for v, want := range map[string]bool{"2.30.0": false, "2.31.0-beta.01": false, "3.0": false, "2.9.9": true, "1.12.0": true, "": false} {
		if tooOld(v) != want {
			t.Error(v)
		}
	}
}
