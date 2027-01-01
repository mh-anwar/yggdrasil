//go:build unix

package bitwarden

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/site"
	"github.com/mh-anwar/yggdrasil/internal/vault"
	"github.com/mh-anwar/yggdrasil/internal/vault/fakeprogram"
)

const (
	id     = "11111111-2222-4333-8444-555555555555"
	master = "test-master-password"
	key    = "test-session-key=="
)

func start(t *testing.T, item string) (*fakeprogram.Program, *Provider, string) {
	t.Setenv("BW_SESSION", "of the caller")
	fix, _ := filepath.Abs("../../../testdata/protocol/vault")
	dir := t.TempDir()
	if item == "" {
		b, _ := os.ReadFile(fix + "/bw-list-items.json")
		var items []json.RawMessage
		json.Unmarshal(b, &items)
		item = string(items[0])
	}
	os.WriteFile(dir+"/item", []byte(item), 0o600)
	os.WriteFile(dir+"/open", nil, 0o600)
	bw := fakeprogram.New(t, "bw", "F='"+fix+"'; D='"+dir+"'\n"+`
echo "secret error text $YGG_BW_PASSWORD" >&2
if [ "$*" = "status --nointeraction" ]; then
  if [ -e "$D/open" ] && [ "$BW_SESSION" = '`+key+`' ]; then echo '{"status":"unlocked"}'; else cat "$F/bw-status.json"; fi; exit
fi
if [ "$*" = "unlock --raw --passwordenv YGG_BW_PASSWORD --nointeraction" ]; then
  [ "$YGG_BW_PASSWORD" = `+master+` ] || exit 1
  printf %s '`+key+`'; exit
fi
[ -e "$D/open" ] && [ "$BW_SESSION" = '`+key+`' ] || exit 1
case "$*" in
"list items --url https://github.com --nointeraction"|"list items --url https://example.com --nointeraction") cat "$F/bw-list-items.json";;
"get item `+id+` --nointeraction") cat "$D/item";;
"get totp `+id+` --raw --nointeraction") printf 492039;;
"edit item `+id+` --nointeraction") ;;
*) exit 9;;
esac`)
	return bw, New(bw.Path), dir
}

func check(t *testing.T, bw *fakeprogram.Program) {
	t.Helper()
	for _, c := range bw.Calls() {
		if strings.Contains(c.Args, "test-") || strings.Contains(c.Args, "JBSW") {
			t.Errorf("a secret in the arguments: %s", c.Args)
		}
		if c.Env["YGG_BW_PASSWORD"] != "" && !strings.HasPrefix(c.Args, "unlock ") {
			t.Errorf("the master password went to %s", c.Args)
		}
		if s := c.Env["BW_SESSION"]; s != "" && s != key {
			t.Errorf("a session of the caller went to %s", c.Args)
		}
	}
}

func TestBitwardenAuthenticatorPeriod(t *testing.T) {
	bw, p, _ := start(t, `{"id":"`+id+`","type":1,"login":{"uris":[{"uri":"https://example.com"}],"totp":"otpauth://totp/test?secret=test&period=15"}}`)
	if err := p.Unlock(t.Context(), vault.NewSecret([]byte(master))); err != nil {
		t.Fatal(err)
	}
	page, _ := site.Page("https://example.com")
	code, err := p.Get(t.Context(), page, id, vault.Code)
	defer code.Wipe()
	if err != nil || code.CodePeriod() != 15*time.Second {
		t.Fatal("missing time step", err)
	}
	check(t, bw)
}

func TestBitwardenNotTriedForReal(t *testing.T) {
	bw, p, dir := start(t, "")
	gh, _ := site.Page("https://github.com")
	other, _ := site.Page("https://example.com")
	if _, err := p.Find(t.Context(), gh); err != vault.ErrLocked || p.State(t.Context()) != vault.Locked {
		t.Error(err)
	}
	if err := p.Unlock(t.Context(), vault.NewSecret([]byte("test-wrong"))); err != vault.ErrRefused || p.HoldsKey() {
		t.Error(err)
	}
	if err := p.Unlock(t.Context(), vault.NewSecret([]byte(master))); err != nil || !p.HoldsKey() || p.State(t.Context()) != vault.Ready {
		t.Fatal(err)
	}
	es, err := p.Find(t.Context(), gh)
	if err != nil || len(es) != 1 || es[0].ID != id || es[0].Username != "mo@example.com" {
		t.Fatal(es, err)
	}
	if es, err := p.Find(t.Context(), other); err != nil || len(es) != 0 {
		t.Error(es, err)
	}
	for f, want := range map[vault.Field]string{vault.Password: "test-bw-password", vault.Username: "mo@example.com", vault.Code: "492039", "api-key": "test-bw-api-key"} {
		if s, err := p.Get(t.Context(), gh, id, f); err != nil || string(s.Reveal()) != want {
			t.Errorf("%s: %q %v", f, s.Reveal(), err)
		}
	}
	if _, err := p.Get(t.Context(), gh, id, "nope"); err != vault.ErrNoField {
		t.Error(err)
	}
	if _, err := p.Get(t.Context(), other, id, vault.Password); err != vault.ErrRefused {
		t.Error("gave a password for another site", err)
	}
	if err := p.StoreCode(t.Context(), gh, id, vault.NewSecret([]byte("otpauth://totp/x?secret=JBSW"))); err != vault.ErrCodeExists {
		t.Error("replaced a code", err)
	}
	os.Remove(dir + "/open") // the user ran bw lock
	if _, err := p.Find(t.Context(), gh); err != vault.ErrLocked || p.HoldsKey() {
		t.Error(err)
	}
	check(t, bw)
}

func TestBitwardenStoreNotTriedForReal(t *testing.T) {
	const item = `{"id":"` + id + `","type":1,"name":"GitHub","new_key":{"big":12345678901234567890},"login":{"uris":[{"match":null,"uri":"https://github.com"}],"username":"mo","password":"test-pw","totp":%s,"fido2Credentials":[{"a":1.50}]}}`
	gh, _ := site.Page("https://github.com")
	for in, want := range map[string]string{
		"otpauth://totp/GitHub:mo?secret=JBSW&issuer=GitHub": `"otpauth://totp/GitHub:mo?secret=JBSW\u0026issuer=GitHub"`,
		"otpauth://totp/Steam:mo?secret=JBSW&encoder=steam":  `"steam://JBSW"`,
		"steam://JBSW": `"steam://JBSW"`,
	} {
		bw, p, _ := start(t, strings.Replace(item, "%s", "null", 1))
		p.Unlock(t.Context(), vault.NewSecret([]byte(master)))
		if err := p.StoreCode(t.Context(), gh, id, vault.NewSecret([]byte(in))); err != nil {
			t.Fatal(err)
		}
		calls := bw.Calls()
		sent, err := base64.StdEncoding.DecodeString(calls[len(calls)-1].Stdin)
		if err != nil {
			t.Fatal(err)
		}
		dec := func(s string) (v any) {
			d := json.NewDecoder(strings.NewReader(s))
			d.UseNumber() // 1.50 has to stay 1.50
			d.Decode(&v)
			return v
		}
		if !reflect.DeepEqual(dec(string(sent)), dec(strings.Replace(item, "%s", want, 1))) {
			t.Errorf("sent %s", sent)
		}
		check(t, bw)
	}
}
