// Package onepassword reads from 1Password through op, with the token of a
// service account. Not tried with the real program: it follows its
// documentation.
package onepassword

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/mh-anwar/yggdrasil/internal/site"
	"github.com/mh-anwar/yggdrasil/internal/vault"
	"github.com/mh-anwar/yggdrasil/internal/vault/child"
)

type Provider struct {
	command string
	vaults  []string

	mu    sync.Mutex
	token string
}

func New(command string, vaults []string) *Provider {
	return &Provider{command: command, vaults: vaults}
}

func (*Provider) Name() string { return "1password" }

func (p *Provider) HoldsKey() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.token != ""
}

func (p *Provider) op(ctx context.Context, token string, args ...string) ([]byte, error) {
	if token == "" {
		return nil, vault.ErrLocked
	}
	// OP_CONNECT_* would win over the token; child does not pass it on.
	return child.Run(ctx, p.command, args, []string{"OP_SERVICE_ACCOUNT_TOKEN=" + token, "OP_BIOMETRIC_UNLOCK_ENABLED=false"}, nil)
}

func (p *Provider) run(ctx context.Context, args ...string) ([]byte, error) {
	p.mu.Lock()
	token := p.token
	p.mu.Unlock()
	return p.op(ctx, token, args...)
}

// Unlock takes a service account token, checks it and keeps it in memory.
func (p *Provider) Unlock(ctx context.Context, secret vault.Secret) error {
	token := string(secret.Reveal())
	if strings.ContainsAny(token, "\x00\r\n") {
		return vault.ErrRefused
	}
	v, err := p.op(ctx, token, "--version")
	if err != nil {
		return err
	}
	if tooOld(string(v)) {
		return vault.ErrTooOld
	}
	if _, err := p.op(ctx, token, "vault", "list", "--format", "json"); err != nil {
		return err
	}
	p.mu.Lock()
	p.token = token
	p.mu.Unlock()
	return nil
}

// tooOld reports whether op is older than 2.30, which brought --reveal.
func tooOld(version string) bool {
	var major, minor int
	n, _ := fmt.Sscanf(version, "%d.%d", &major, &minor)
	return n == 2 && (major < 2 || major == 2 && minor < 30)
}

func (p *Provider) State(ctx context.Context) vault.State {
	switch _, err := p.run(ctx, "vault", "list", "--format", "json"); err {
	case nil:
		return vault.Ready
	case vault.ErrLocked:
		return vault.Locked
	case vault.ErrNotRunning:
		return vault.NotRunning
	}
	return vault.Broken
}

type item struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Info  string `json:"additional_information"` // the user name, in a list
	Vault struct {
		ID string `json:"id"`
	} `json:"vault"`
	URLs []struct {
		Href string `json:"href"`
	} `json:"urls"`
	Fields []struct {
		ID      string `json:"id"`
		Type    string `json:"type"`
		Purpose string `json:"purpose"`
		Label   string `json:"label"`
		Value   string `json:"value"`
	} `json:"fields"`
}

func (i item) entry() vault.Entry {
	e := vault.Entry{ID: i.Vault.ID + "/" + i.ID, Name: i.Title, Username: i.Info}
	for _, u := range i.URLs {
		e.URLs = append(e.URLs, u.Href)
	}
	return e
}

func (p *Provider) Find(ctx context.Context, s site.Site) ([]vault.Entry, error) {
	var all []vault.Entry
	for _, v := range p.vaults {
		b, err := p.run(ctx, "item", "list", "--vault", v, "--categories", "Login,API Credential", "--format", "json")
		if err != nil {
			return nil, err
		}
		var items []item
		if json.Unmarshal(b, &items) != nil {
			return nil, vault.ErrRefused
		}
		for _, i := range items {
			all = append(all, i.entry())
		}
	}
	return vault.Best(all, s), nil
}

func (p *Provider) Get(ctx context.Context, s site.Site, id string, f vault.Field) (vault.Secret, error) {
	inVault, id, ok := strings.Cut(id, "/")
	if !ok || strings.HasPrefix(inVault, "-") || strings.HasPrefix(id, "-") {
		return vault.Secret{}, vault.ErrRefused
	}
	args := []string{"item", "get", id, "--vault", inVault, "--format", "json"}
	if f != vault.Code {
		args = append(args, "--reveal")
	}
	b, err := p.run(ctx, args...)
	if err != nil {
		return vault.Secret{}, err
	}
	defer clear(b)
	var i item
	if json.Unmarshal(b, &i) != nil || i.ID != id || i.Vault.ID != inVault || len(vault.Best([]vault.Entry{i.entry()}, s)) == 0 {
		return vault.Secret{}, vault.ErrRefused
	}
	for _, x := range i.Fields {
		if x.Type == "OTP" { // its value is the seed
			if f != vault.Code {
				continue
			}
			code, err := p.run(ctx, "item", "get", id, "--vault", inVault, "--otp")
			if err != nil {
				return vault.Secret{}, err
			}
			return vault.NewAuthenticator(code, x.Value)
		}
		hit := false
		switch f {
		case vault.Code:
		case vault.Password:
			hit = x.Purpose == "PASSWORD" || x.ID == "credential"
		case vault.Username:
			hit = x.Purpose == "USERNAME" || x.ID == "username"
		default:
			hit = x.Label == string(f)
		}
		if hit && x.Value != "" {
			return some(x.Value)
		}
	}
	return vault.Secret{}, vault.ErrNoField
}

func some(v string) (vault.Secret, error) {
	if v == "" {
		return vault.Secret{}, vault.ErrNoField
	}
	return vault.NewSecret([]byte(v)), nil
}
