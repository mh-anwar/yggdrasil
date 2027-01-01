// Package bitwarden reads from Bitwarden through bw, and can store an
// authenticator code there. Not tried with the real program: it follows its
// documentation.
package bitwarden

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"sync"

	"github.com/mh-anwar/yggdrasil/internal/site"
	"github.com/mh-anwar/yggdrasil/internal/vault"
	"github.com/mh-anwar/yggdrasil/internal/vault/child"
)

type Provider struct {
	command string

	mu      sync.Mutex
	session string
}

func New(command string) *Provider { return &Provider{command: command} }

func (*Provider) Name() string { return "bitwarden" }

func (p *Provider) key() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.session
}

func (p *Provider) HoldsKey() bool { return p.key() != "" }

func (p *Provider) bw(ctx context.Context, env, stdin string, args ...string) ([]byte, error) {
	var extra []string
	if env != "" {
		extra = []string{env}
	}
	return child.Run(ctx, p.command, append(args, "--nointeraction"), extra, []byte(stdin))
}

// run is a call that needs the vault open.
func (p *Provider) run(ctx context.Context, stdin string, args ...string) ([]byte, error) {
	key := p.key()
	if key == "" {
		return nil, vault.ErrLocked
	}
	b, err := p.bw(ctx, "BW_SESSION="+key, stdin, args...)
	if err == vault.ErrRefused && p.status(ctx, key) == "locked" {
		// Somebody locked it, so the key is of no use any more.
		p.mu.Lock()
		if p.session == key {
			p.session = ""
		}
		p.mu.Unlock()
		return nil, vault.ErrLocked
	}
	return b, err
}

func (p *Provider) status(ctx context.Context, key string) string {
	env := ""
	if key != "" {
		env = "BW_SESSION=" + key
	}
	b, err := p.bw(ctx, env, "", "status")
	if err == vault.ErrNotRunning {
		return "not_running"
	}
	var s struct {
		Status string `json:"status"`
	}
	if err != nil || json.Unmarshal(b, &s) != nil {
		return ""
	}
	return s.Status
}

func (p *Provider) State(ctx context.Context) vault.State {
	key := p.key()
	switch p.status(ctx, key) {
	case "unlocked":
		return vault.Ready
	case "locked":
		return vault.Locked
	case "not_running":
		return vault.NotRunning
	}
	return vault.Broken // also when the user has not run bw login
}

// Unlock takes the master password and keeps only the session key.
func (p *Provider) Unlock(ctx context.Context, secret vault.Secret) error {
	if bytes.IndexByte(secret.Reveal(), 0) >= 0 {
		return vault.ErrRefused
	}
	b, err := p.bw(ctx, "YGG_BW_PASSWORD="+string(secret.Reveal()), "", "unlock", "--raw", "--passwordenv", "YGG_BW_PASSWORD")
	if err != nil {
		return err
	}
	key := strings.TrimSpace(string(b))
	if key == "" || strings.ContainsAny(key, " \r\n") {
		return vault.ErrRefused
	}
	p.mu.Lock()
	p.session = key
	p.mu.Unlock()
	return nil
}

const loginType = 1

// listed has only what Find may look at.
type listed struct {
	ID    string `json:"id"`
	Type  int    `json:"type"`
	Name  string `json:"name"`
	Login struct {
		Username string `json:"username"`
		URIs     []struct {
			URI string `json:"uri"`
		} `json:"uris"`
	} `json:"login"`
}

func (i listed) entry() vault.Entry {
	e := vault.Entry{ID: i.ID, Name: i.Name, Username: i.Login.Username}
	for _, u := range i.Login.URIs {
		e.URLs = append(e.URLs, u.URI)
	}
	return e
}

func (p *Provider) Find(ctx context.Context, s site.Site) ([]vault.Entry, error) {
	b, err := p.run(ctx, "", "list", "items", "--url", s.Origin())
	if err != nil {
		return nil, err
	}
	defer clear(b)
	var items []listed
	if json.Unmarshal(b, &items) != nil {
		return nil, vault.ErrRefused
	}
	var all []vault.Entry
	for _, i := range items {
		if i.Type == loginType {
			all = append(all, i.entry())
		}
	}
	return vault.Best(all, s), nil
}

// item reads a whole entry and checks that it belongs to the site.
func (p *Provider) item(ctx context.Context, s site.Site, id string) ([]byte, error) {
	if id == "" || strings.HasPrefix(id, "-") {
		return nil, vault.ErrRefused
	}
	b, err := p.run(ctx, "", "get", "item", id)
	if err != nil {
		return nil, err
	}
	var i listed
	if json.Unmarshal(b, &i) != nil || i.ID != id || len(vault.Best([]vault.Entry{i.entry()}, s)) == 0 {
		clear(b)
		return nil, vault.ErrRefused
	}
	return b, nil
}

func (p *Provider) Get(ctx context.Context, s site.Site, id string, f vault.Field) (vault.Secret, error) {
	b, err := p.item(ctx, s, id)
	if err != nil {
		return vault.Secret{}, err
	}
	defer clear(b)
	var i struct {
		Login struct {
			Username string `json:"username"`
			Password string `json:"password"`
			TOTP     string `json:"totp"`
		} `json:"login"`
		Fields []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"fields"`
	}
	if json.Unmarshal(b, &i) != nil {
		return vault.Secret{}, vault.ErrRefused
	}
	v := ""
	switch f {
	case vault.Password:
		v = i.Login.Password
	case vault.Username:
		v = i.Login.Username
	case vault.Code:
		if i.Login.TOTP == "" {
			break
		}
		code, err := p.run(ctx, "", "get", "totp", id, "--raw")
		if err != nil {
			return vault.Secret{}, err
		}
		return vault.NewAuthenticator(code, i.Login.TOTP)
	default:
		for _, x := range i.Fields {
			if x.Name == string(f) {
				v = x.Value
				break
			}
		}
	}
	if v == "" {
		return vault.Secret{}, vault.ErrNoField
	}
	return vault.NewSecret([]byte(v)), nil
}

// StoreCode changes only login.totp; everything else goes back as it came.
func (p *Provider) StoreCode(ctx context.Context, s site.Site, id string, otpauth vault.Secret) error {
	b, err := p.item(ctx, s, id)
	if err != nil {
		return err
	}
	defer clear(b)
	var item, login map[string]json.RawMessage
	if json.Unmarshal(b, &item) != nil || json.Unmarshal(item["login"], &login) != nil || login == nil {
		return vault.ErrRefused
	}
	var old string
	if raw, ok := login["totp"]; ok && json.Unmarshal(raw, &old) != nil || old != "" {
		return vault.ErrCodeExists
	}
	if login["totp"], err = json.Marshal(form(string(otpauth.Reveal()))); err != nil {
		return vault.ErrRefused
	}
	if item["login"], err = json.Marshal(login); err != nil {
		return vault.ErrRefused
	}
	changed, err := json.Marshal(item)
	if err != nil {
		return vault.ErrRefused
	}
	_, err = p.run(ctx, base64.StdEncoding.EncodeToString(changed), "edit", "item", id)
	return err
}

// form turns the way KeePassXC marks a Steam code into Bitwarden's.
func form(otpauth string) string {
	u, err := url.Parse(otpauth)
	if err == nil && u.Scheme == "otpauth" && strings.EqualFold(u.Query().Get("encoder"), "steam") {
		return "steam://" + u.Query().Get("secret")
	}
	return otpauth
}
