package keepassxc

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/nacl/box"

	"github.com/mh-anwar/yggdrasil/internal/site"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

type duplex struct {
	io.Reader
	io.WriteCloser
	r *io.PipeReader
}

func (d duplex) Close() error { d.r.Close(); return d.WriteCloser.Close() }

// fake is the other side of the protocol, with real encryption.
type fake struct {
	t *testing.T

	locked, wrongNonce, wrongFirst, tampered, silent, noLogins, numbers bool

	mu      sync.Mutex
	idKey   string
	actions []string
	urls    []string
	unlocks []string
	conns   sync.WaitGroup
}

const entries = `[
 {"uuid":"5f1c1","name":"GitHub","login":"mo@example.com","password":"test-Passw0rd \"é\"","totp":"492039","group":"Agents",
  "stringFields":[{"KPH: api-key":"test-key"},{"KPH: other":"x"}]},
 {"uuid":"5f1c2","name":"GitHub work","login":"work@example.com","password":"test-two","stringFields":[]}]`

func (f *fake) provider() *Provider {
	return &Provider{file: filepath.Join(f.t.TempDir(), "keepassxc.json"), dial: func() (io.ReadWriteCloser, error) {
		r1, w1 := io.Pipe()
		r2, w2 := io.Pipe()
		f.conns.Add(1)
		go func() { defer f.conns.Done(); f.serve(duplex{r1, w2, r1}) }()
		return duplex{r2, w1, r2}, nil
	}}
}

func (f *fake) serve(c duplex) {
	defer c.Close()
	pub, priv, _ := box.GenerateKey(rand.Reader)
	var client [32]byte
	in := json.NewDecoder(c)
	send := func(v any) {
		b, _ := json.Marshal(v)
		// A notice nobody asked for, then the reply in pieces, all without a
		// separator.
		io.WriteString(c, `{"action":"database-unlocked"}`)
		for len(b) > 0 {
			n := min(7, len(b))
			c.Write(b[:n])
			b = b[n:]
		}
	}
	for {
		var m map[string]string
		if in.Decode(&m) != nil {
			return
		}
		var nonce [24]byte
		n, _ := base64.StdEncoding.DecodeString(m["nonce"])
		copy(nonce[:], n)
		next := increment(nonce)
		if f.wrongNonce && m["action"] == "get-logins" {
			next = nonce
		}
		if f.wrongFirst && m["action"] == "change-public-keys" { // the only reply that is not sealed
			next = nonce
		}
		f.mu.Lock()
		f.actions = append(f.actions, m["action"])
		f.unlocks = append(f.unlocks, m["triggerUnlock"])
		f.mu.Unlock()
		if m["action"] == "change-public-keys" {
			k, _ := base64.StdEncoding.DecodeString(m["publicKey"])
			copy(client[:], k)
			send(map[string]string{"action": m["action"], "publicKey": b64(pub[:]), "nonce": b64(next[:]), "success": "true"})
			continue
		}
		sealed, _ := base64.StdEncoding.DecodeString(m["message"])
		plain, ok := box.Open(nil, sealed, &nonce, &client, priv)
		if !ok {
			f.t.Error("cannot decrypt the request")
			return
		}
		var req struct {
			Action, ID, Key, URL string
			IDKey                string `json:"idKey"`
			Keys                 []struct{ ID, Key string }
		}
		json.Unmarshal(plain, &req)
		if f.silent {
			continue
		}
		code := func(s string, n int) {
			if f.numbers {
				send(map[string]any{"action": m["action"], "errorCode": n, "error": "text of KeePassXC"})
			} else {
				send(map[string]any{"action": m["action"], "errorCode": s, "error": "text of KeePassXC"})
			}
		}
		if f.locked {
			code("1", 1)
			continue
		}
		body := map[string]any{"success": "true", "nonce": b64(next[:])}
		f.mu.Lock()
		switch {
		case req.Action != m["action"]:
			f.t.Error("inner and outer action differ")
		case req.Action == "associate":
			f.idKey = req.IDKey
			body["id"] = "ygg"
		case req.Action == "test-associate":
			ok = req.ID == "ygg" && req.Key == f.idKey
		case req.Action == "get-logins":
			f.urls = append(f.urls, req.URL)
			ok = len(req.Keys) == 1 && req.Keys[0].Key == f.idKey
			body["entries"] = json.RawMessage(entries)
		}
		f.mu.Unlock()
		if !ok {
			code("8", 8)
			continue
		}
		if f.noLogins && req.Action == "get-logins" {
			code("15", 15)
			continue
		}
		b, _ := json.Marshal(body)
		out := box.Seal(nil, b, &next, &client, priv)
		if f.tampered && req.Action == "get-logins" {
			out[len(out)-1] ^= 1
		}
		send(map[string]string{"action": m["action"], "message": b64(out), "nonce": b64(next[:])})
	}
}

func page(t *testing.T, s string) site.Site {
	t.Helper()
	p, err := site.Page(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func paired(t *testing.T) (*fake, *Provider) {
	t.Helper()
	f := &fake{t: t}
	p := f.provider()
	if err := p.Pair(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.conns.Wait)
	return f, p
}

func TestPairFindGet(t *testing.T) {
	f, p := paired(t)
	if i, err := os.Stat(p.file); err != nil || i.Mode().Perm()&0o077 != 0 {
		t.Error(i, err)
	}
	if s := p.State(t.Context()); s != vault.Ready {
		t.Error(s)
	}
	gh := page(t, "https://github.com/login?x")
	es, err := p.Find(t.Context(), gh)
	if err != nil || len(es) != 2 || es[0].ID != "5f1c1" || es[0].Name != "GitHub" || es[0].Username != "mo@example.com" {
		t.Fatal(es, err)
	}
	for field, want := range map[vault.Field]string{
		vault.Password: `test-Passw0rd "é"`, vault.Username: "mo@example.com", vault.Code: "492039", "api-key": "test-key",
	} {
		if s, err := p.Get(t.Context(), gh, "5f1c1", field); err != nil || string(s.Reveal()) != want {
			t.Errorf("%s: %q %v", field, s.Reveal(), err)
		}
	}
	for _, c := range []struct {
		id    string
		field vault.Field
		want  error
	}{{"5f1c2", vault.Code, vault.ErrNoField}, {"5f1c1", "nope", vault.ErrNoField}, {"5f1c1", "KPH: api-key", vault.ErrNoField}, {"other", vault.Password, vault.ErrRefused}} {
		if _, err := p.Get(t.Context(), gh, c.id, c.field); err != c.want {
			t.Errorf("%s %s: %v", c.id, c.field, err)
		}
	}
	for i, a := range f.actions {
		if f.unlocks[i] == "true" != (a == "associate") {
			t.Errorf("%s with triggerUnlock %q", a, f.unlocks[i])
		}
	}
}

// KeePassXC 2.8.0 crashes on some lookups, see the package comment. Only
// get-logins with the origin of a page may ever be sent.
func TestCrashGuard(t *testing.T) {
	f, p := paired(t)
	if _, err := p.Find(t.Context(), site.Site{}); err != vault.ErrRefused {
		t.Errorf("no site: %v", err)
	}
	if _, err := p.Get(t.Context(), site.Site{}, "5f1c1", vault.Password); err != vault.ErrRefused {
		t.Errorf("no site: %v", err)
	}
	p.State(t.Context())
	p.Find(t.Context(), page(t, "https://github.com/a/b"))
	p.Get(t.Context(), page(t, "http://localhost:3000"), "5f1c1", vault.Password)
	f.mu.Lock()
	defer f.mu.Unlock()
	if got := strings.Join(f.urls, " "); got != "https://github.com http://localhost:3000" {
		t.Errorf("asked for %s", got)
	}
	for _, a := range f.actions {
		switch a {
		case "change-public-keys", "associate", "test-associate", "get-logins":
		default:
			t.Errorf("sent %s", a)
		}
	}
}

func TestFailures(t *testing.T) {
	for name, c := range map[string]struct {
		set   func(*fake)
		want  error
		state vault.State
	}{
		"locked":            {func(f *fake) { f.locked = true }, vault.ErrLocked, vault.Locked},
		"locked, a number":  {func(f *fake) { f.locked, f.numbers = true, true }, vault.ErrLocked, vault.Locked},
		"other database":    {func(f *fake) { f.idKey = "another" }, vault.ErrNotPaired, vault.NotPaired},
		"wrong nonce":       {func(f *fake) { f.wrongNonce = true }, vault.ErrRefused, vault.Ready},
		"wrong first nonce": {func(f *fake) { f.wrongFirst = true }, vault.ErrRefused, vault.Broken},
		"tampered":          {func(f *fake) { f.tampered = true }, vault.ErrRefused, vault.Ready},
		"no logins":         {func(f *fake) { f.noLogins, f.numbers = true, true }, nil, vault.Ready},
	} {
		f, p := paired(t)
		c.set(f)
		if es, err := p.Find(t.Context(), page(t, "https://github.com")); err != c.want || len(es) > 0 {
			t.Errorf("%s: %v %v", name, es, err)
		}
		if s := p.State(t.Context()); s != c.state {
			t.Errorf("%s: %s", name, s)
		}
	}
	p := (&fake{t: t}).provider()
	if _, err := p.Find(t.Context(), page(t, "https://github.com")); err != vault.ErrNotPaired {
		t.Error(err)
	}
	p.dial = func() (io.ReadWriteCloser, error) { return nil, errors.New("x") }
	if s := p.State(t.Context()); s != vault.NotRunning {
		t.Error(s)
	}
}

func TestTimeoutEndsTheConnection(t *testing.T) {
	f, p := paired(t)
	f.silent = true
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := p.Find(ctx, page(t, "https://github.com")); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	f.conns.Wait() // or the test hangs
}

func TestIncrement(t *testing.T) {
	if n := increment([24]byte{255, 255, 0}); n != [24]byte{0, 0, 1} {
		t.Error(n)
	}
}
