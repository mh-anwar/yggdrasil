package keepassxc

import (
	"os"
	"testing"

	"github.com/mh-anwar/yggdrasil/internal/vault"
)

// TestRealKeePassXC talks to a running KeePassXC. It is skipped unless
// YGG_REAL_KEEPASSXC is set, by a script that has started one off-screen with
// a made-up database: github.com with mo@example.com, test-Passw0rd "é", a
// code and "KPH: api-key" = test-key, and an entry without an address.
// "pair" needs somebody to confirm the dialog; "locked" expects a locked
// database.
func TestRealKeePassXC(t *testing.T) {
	step := os.Getenv("YGG_REAL_KEEPASSXC")
	if step == "" {
		t.Skip("YGG_REAL_KEEPASSXC is not set")
	}
	p := New()
	gh := page(t, "https://github.com")
	switch step {
	case "pair":
		if s := p.State(t.Context()); s != vault.NotPaired {
			t.Error(s)
		}
		if err := p.Pair(t.Context()); err != nil {
			t.Fatal(err)
		}
	case "locked":
		if s := p.State(t.Context()); s != vault.Locked {
			t.Error(s)
		}
		if _, err := p.Find(t.Context(), gh); err != vault.ErrLocked {
			t.Error(err)
		}
		return
	}
	if s := p.State(t.Context()); s != vault.Ready {
		t.Fatal(s)
	}
	es, err := p.Find(t.Context(), gh)
	if err != nil || len(es) != 1 || es[0].Username != "mo@example.com" || es[0].Name != "GitHub" {
		t.Fatal(es, err)
	}
	for f, want := range map[vault.Field]string{vault.Password: `test-Passw0rd "é"`, "api-key": "test-key", vault.Username: "mo@example.com"} {
		if s, err := p.Get(t.Context(), gh, es[0].ID, f); err != nil || string(s.Reveal()) != want {
			t.Errorf("%s: %v", f, err)
		}
	}
	if s, err := p.Get(t.Context(), gh, es[0].ID, vault.Code); err != nil || len(s.Reveal()) != 6 {
		t.Error("code", err)
	}
	if _, err := p.Get(t.Context(), gh, es[0].ID, "nope"); err != vault.ErrNoField {
		t.Error(err)
	}
	for _, none := range []string{"https://none.test", "https://evil-github.com"} {
		if es, err := p.Find(t.Context(), page(t, none)); err != nil || len(es) != 0 {
			t.Error(none, es, err)
		}
	}
}
