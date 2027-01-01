package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/site"
	"github.com/mh-anwar/yggdrasil/internal/vault"
	"github.com/mh-anwar/yggdrasil/internal/vault/bitwarden"
	"github.com/mh-anwar/yggdrasil/internal/vault/keepassxc"
	"github.com/mh-anwar/yggdrasil/internal/vault/onepassword"
)

type browserPolicy struct {
	terminal    bool
	privateOnly bool
}

// configured reads config.json. If it has a mistake no password manager is
// used at all, and ygg status shows config.json with state error. terminal
// means that no browser may answer, which then holds as well.
func configured() (ps []vault.Provider, policy browserPolicy) {
	ps, policy, err := readConfig()
	if err != nil {
		return []vault.Provider{badConfig{}}, browserPolicy{terminal: true}
	}
	return ps, policy
}

// CheckConfig uses the daemon's parser without starting any provider or
// returning names, paths or parser messages to a host.
func CheckConfig() (valid, hasProviders bool) {
	ps, _, err := readConfig()
	return err == nil, len(ps) > 0
}

func readConfig() ([]vault.Provider, browserPolicy, error) {
	dir := paths.Config()
	if dir == "" {
		return nil, browserPolicy{}, errors.New("unknown config folder")
	}
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return []vault.Provider{keepassxc.New()}, browserPolicy{}, nil
	}
	if err != nil {
		return nil, browserPolicy{}, err
	}
	return parseConfig(b)
}

func parseConfig(b []byte) (ps []vault.Provider, policy browserPolicy, err error) {
	var c struct {
		Version    int             `json:"version"`
		Answers    string          `json:"answers"`
		SignInTabs json.RawMessage `json:"sign_in_tabs"`
		Providers  *[]struct {
			Name    string   `json:"name"`
			Command string   `json:"command"`
			Vaults  []string `json:"vaults"`
		} `json:"providers"`
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return nil, browserPolicy{}, err
	}
	if _, err := d.Token(); err != io.EOF || c.Version != 1 {
		return nil, browserPolicy{}, errors.New("not a version 1 file")
	}
	if c.Answers != "" && c.Answers != "browser" && c.Answers != "terminal" {
		return nil, browserPolicy{}, errors.New("answers must be browser or terminal")
	}
	policy.terminal = c.Answers == "terminal"
	if c.SignInTabs != nil {
		var tabs string
		if json.Unmarshal(c.SignInTabs, &tabs) != nil || (tabs != "any" && tabs != "private") {
			return nil, browserPolicy{}, errors.New("sign_in_tabs must be any or private")
		}
		policy.privateOnly = tabs == "private"
	}
	if c.Providers == nil {
		return []vault.Provider{keepassxc.New()}, policy, nil
	}
	var out []vault.Provider
	seen := map[string]bool{}
	for _, p := range *c.Providers {
		bad := seen[p.Name] || (p.Name == "keepassxc") != (p.Command == "") ||
			p.Command != "" && !filepath.IsAbs(p.Command) || (p.Name == "1password") != (len(p.Vaults) > 0)
		for _, v := range p.Vaults {
			bad = bad || v == "" || v[0] == '-' // op would take it for an option
		}
		if bad {
			return nil, browserPolicy{}, errors.New("a provider is not valid")
		}
		seen[p.Name] = true
		switch p.Name {
		case "keepassxc":
			out = append(out, keepassxc.New())
		case "1password":
			out = append(out, onepassword.New(p.Command, p.Vaults))
		case "bitwarden":
			out = append(out, bitwarden.New(p.Command))
		default:
			return nil, browserPolicy{}, errors.New("unknown provider")
		}
	}
	return out, policy, nil
}

type badConfig struct{}

func (badConfig) Name() string                      { return "config.json" }
func (badConfig) State(context.Context) vault.State { return vault.Broken }
func (badConfig) Find(context.Context, site.Site) ([]vault.Entry, error) {
	return nil, vault.ErrRefused
}
func (badConfig) Get(context.Context, site.Site, string, vault.Field) (vault.Secret, error) {
	return vault.Secret{}, vault.ErrRefused
}

// entry is one entry of one provider.
type entry struct {
	vault.Entry
	from vault.Provider
}

func (e entry) fullID() string { return e.from.Name() + ":" + e.ID }

// named reports whether a request means this entry. No account means any.
func (e entry) named(account string) bool {
	return account == "" || account == e.fullID() || strings.EqualFold(account, e.Username) || strings.EqualFold(account, e.Name)
}

// label is how a reply names the account.
func (e entry) label() string {
	if e.Username != "" {
		return clip(e.Username)
	}
	return clip(e.Name)
}

// clip shortens a name for showing it. A vault may hold names of any length.
func clip(s string) string {
	if r := []rune(s); len(r) > proto.MaxAccount {
		return string(r[:proto.MaxAccount-1]) + "…"
	}
	return s
}

// call runs one provider call within its time. The error is a *proto.Error,
// or that of ctx.
func call[T any](ctx context.Context, f func(context.Context) (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	limited, stop := context.WithTimeout(ctx, vaultTime)
	defer stop()
	v, err := guard(func() (T, error) { return f(limited) })
	switch {
	case err == nil:
		return v, nil
	case ctx.Err() != nil:
		return zero, ctx.Err()
	case limited.Err() != nil:
		return zero, proto.NewError(proto.VaultTimeout)
	}
	return zero, vaultError(err)
}

func vaultError(err error) error {
	var e *proto.Error
	if errors.As(err, &e) {
		return e // internal, from guard
	}
	for from, code := range map[error]string{
		vault.ErrNotRunning: proto.VaultNotRunning, vault.ErrNotPaired: proto.VaultNotPaired,
		vault.ErrLocked: proto.VaultLocked, vault.ErrNoField: proto.NoField, vault.ErrCodeExists: proto.CodeExists, vault.ErrTooOld: proto.VaultTooOld,
	} {
		if errors.Is(err, from) {
			return proto.NewError(code)
		}
	}
	return proto.NewError(proto.VaultError)
}

func (e entry) get(ctx context.Context, s site.Site, f vault.Field) (vault.Secret, error) {
	return call(ctx, func(ctx context.Context) (vault.Secret, error) { return e.from.Get(ctx, s, e.ID, f) })
}

// find asks all providers at once for the entries of a site and keeps those
// that account names, if it is not empty. None at all is an error: that of a
// locked provider before others, or no_entry.
func (s *server) find(ctx context.Context, page site.Site, account string) ([]entry, error) {
	providers := s.activeProviders()
	found := make([][]entry, len(providers))
	errs := make([]error, len(providers))
	var wg sync.WaitGroup
	for i, p := range providers {
		wg.Go(func() { found[i], errs[i] = findIn(ctx, p, page) })
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var out []entry
	for _, es := range found {
		for _, e := range es {
			if e.named(account) {
				out = append(out, e)
			}
		}
	}
	if len(out) > 0 {
		// An id names one entry, even if another one has it as its title.
		for _, e := range out {
			if account == e.fullID() {
				return []entry{e}, nil
			}
		}
		return out, nil
	}
	var worst error = proto.NewError(proto.NoEntry)
	for _, err := range errs {
		if err != nil && (errors.Is(worst, proto.NewError(proto.NoEntry)) || errors.Is(err, proto.NewError(proto.VaultLocked))) {
			worst = err
		}
	}
	return nil, worst
}

func findIn(ctx context.Context, p vault.Provider, page site.Site) ([]entry, error) {
	es, err := call(ctx, func(ctx context.Context) ([]vault.Entry, error) { return p.Find(ctx, page) })
	out := make([]entry, len(es))
	for i, e := range es {
		out[i] = entry{e, p}
	}
	return out, err
}

func accounts(es []entry) []proto.Account {
	var out []proto.Account
	for _, e := range es {
		out = append(out, proto.Account{ID: e.fullID(), Account: clip(e.Username), Name: clip(e.Name), Vault: e.from.Name()})
	}
	return out
}

func ambiguous(es []entry) error {
	err := proto.NewError(proto.AmbiguousAccount)
	err.Accounts = accounts(es)
	return err
}

func (s *server) activeProviders() []vault.Provider {
	if s.window.File.State(context.Background()) != vault.Ready {
		return s.providers
	}
	if len(s.providers) > 0 {
		if _, bad := s.providers[0].(badConfig); bad {
			return s.providers
		}
	}
	return append(s.providers[:len(s.providers):len(s.providers)], &s.window.File)
}
