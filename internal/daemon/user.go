package daemon

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/mh-anwar/yggdrasil/internal/history"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/rules"
	"github.com/mh-anwar/yggdrasil/internal/site"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

// wanted is one key of a command.
type wanted struct {
	name     string
	ref      proto.SecretRef
	page     site.Site
	entry    entry
	decision string
}

// secrets releases the keys of one command: all or none.
func (s *server) secrets(ctx context.Context, agent string, req proto.SecretsRequest) (res proto.SecretsResult, err error) {
	var ws []*wanted
	for name, ref := range req.Secrets {
		page, err := site.Named(ref.URL)
		if err == site.ErrNotHTTPS {
			return res, proto.NewError(proto.NotHTTPS)
		}
		if err != nil {
			return res, proto.NewError(proto.BadRequest)
		}
		if ref.Field == "" {
			ref.Field = string(vault.Password)
		}
		ws = append(ws, &wanted{name: name, ref: ref, page: page, decision: "rule"})
	}
	slices.SortFunc(ws, func(a, b *wanted) int { return strings.Compare(a.name, b.name) })

	defer func() {
		if recover() != nil {
			err = proto.NewError(proto.Internal)
		}
		outcome := "released"
		if err != nil {
			outcome = asError(err).Code
		}
		if recordSecrets(agent, req.Program, outcome, ws) != nil && err == nil {
			err = proto.NewError(proto.Internal) // nothing is released without a record
		}
		if err != nil {
			for _, v := range res.Values {
				v.Wipe()
			}
			res = proto.SecretsResult{}
		}
	}()

	set, err := s.rules()
	if err != nil {
		return res, err
	}
	actions := map[*wanted]rules.Action{}
	for _, w := range ws {
		if actions[w] = set.Decide(agent, rules.Command, w.page.Host()); actions[w] == rules.Never {
			return res, proto.NewError(proto.DeniedByRule)
		}
	}
	for _, w := range ws {
		if w.ref.Field == string(vault.Code) { // codes are for sign-ins only
			return res, proto.NewError(proto.NoField)
		}
	}

	var qs []*question
	var asked []*wanted
	for _, w := range ws {
		es, err := s.find(ctx, w.page, w.ref.Account)
		if err != nil {
			return res, err
		}
		// A never rule for any address of an entry counts, too.
		es = slices.DeleteFunc(es, func(e entry) bool {
			return slices.ContainsFunc(e.URLs, func(u string) bool {
				host, err := site.HostOf(u)
				return err == nil && set.Decide(agent, rules.Command, host) == rules.Never
			})
		})
		switch {
		case len(es) == 0:
			return res, proto.NewError(proto.DeniedByRule)
		case actions[w] != rules.Allow:
			w.decision = "asked"
			qs = append(qs, newQuestion(agent, rules.Command, w.page.Host(), req.Program, es))
			asked = append(asked, w)
		case len(es) > 1:
			return res, ambiguous(es)
		default:
			w.entry = es[0]
		}
	}
	if len(qs) > 0 {
		got, err := s.ask(ctx, nil, qs...)
		if err != nil {
			return res, err
		}
		for i, w := range asked {
			w.entry = got[i]
		}
	}

	if history.Check() != nil {
		return res, proto.NewError(proto.Internal)
	}
	res.Values = map[string]vault.Secret{}
	for _, w := range ws {
		v, err := w.entry.get(ctx, w.page, vault.Field(w.ref.Field))
		if err != nil {
			return res, err
		}
		res.Values[w.name] = v
		switch n := len(v.Reveal()); {
		case n < proto.MinSecret:
			return res, proto.NewError(proto.SecretTooShort)
		case n > proto.MaxSecret || !utf8.Valid(v.Reveal()) || slices.Contains(v.Reveal(), 0):
			return res, proto.NewError(proto.VaultError)
		}
	}
	return res, ctx.Err()
}

// recordSecrets writes one line for each entry, with the names it was for.
func recordSecrets(agent, program, outcome string, ws []*wanted) error {
	var lines []*history.Entry
	for _, w := range ws {
		h := history.Entry{Agent: agent, Use: rules.Command, Site: w.page.Host(), Decision: w.decision, Outcome: outcome, Program: program}
		if w.entry.from != nil {
			h.Vault, h.Entry, h.Account = w.entry.from.Name(), w.entry.Name, w.entry.label()
		}
		i := slices.IndexFunc(lines, func(o *history.Entry) bool {
			return o.Site == h.Site && o.Vault == h.Vault && o.Entry == h.Entry && o.Account == h.Account && o.Decision == h.Decision
		})
		if i < 0 {
			i = len(lines)
			lines = append(lines, &h)
		}
		lines[i].Names = append(lines[i].Names, w.name)
	}
	for _, h := range lines {
		if err := history.Append(*h); err != nil {
			return err
		}
	}
	return nil
}

func (s *server) status(ctx context.Context) proto.Status {
	out := proto.Status{Version: s.version, PID: os.Getpid(), Providers: make([]proto.ProviderState, len(s.providers))}
	var wg sync.WaitGroup
	for i, p := range s.providers {
		out.Providers[i] = proto.ProviderState{Name: p.Name(), State: string(vault.Broken)}
		wg.Go(func() {
			if st, err := call(ctx, func(ctx context.Context) (vault.State, error) { return p.State(ctx), nil }); err == nil {
				out.Providers[i].State = string(st)
			}
		})
	}
	wg.Wait()
	s.mu.Lock()
	for _, b := range s.browsers {
		out.Browsers = append(out.Browsers, proto.Browser{Browser: b.hello.Browser, Version: b.hello.Version})
	}
	s.mu.Unlock()
	if set, err := s.rules(); err == nil {
		out.Rules = proto.RulesState{OK: true, Count: len(set.Rules)}
	}
	return out
}

func (s *server) provider(name string) vault.Provider {
	for _, p := range s.providers {
		if p.Name() == name {
			return p
		}
	}
	return nil
}

func record(use, vaultName, good string, err error) {
	if err != nil {
		good = asError(err).Code
	}
	history.Append(history.Entry{Use: use, Vault: vaultName, Outcome: good})
}

func (s *server) pair(ctx context.Context, m proto.Pair) error {
	p, ok := s.provider(m.Provider).(vault.Pairer)
	if !ok {
		return proto.NewError(proto.BadRequest)
	}
	limited, stop := context.WithTimeout(ctx, pairTime)
	defer stop()
	err := p.Pair(limited)
	switch {
	case ctx.Err() != nil:
		err = ctx.Err()
	case limited.Err() != nil:
		err = proto.NewError(proto.VaultTimeout)
	case err != nil:
		err = vaultError(err)
	}
	record("pair", m.Provider, "paired", err)
	return err
}

func (s *server) unlock(ctx context.Context, m proto.Unlock) error {
	defer m.Secret.Wipe()
	p, ok := s.provider(m.Provider).(vault.Unlocker)
	if !ok {
		return proto.NewError(proto.BadRequest)
	}
	_, err := call(ctx, func(ctx context.Context) (struct{}, error) { return struct{}{}, p.Unlock(ctx, m.Secret) })
	record("unlock", m.Provider, "unlocked", err)
	return err
}

func (s *server) addCode(ctx context.Context, m proto.AddCode) error {
	defer m.OTPAuth.Wipe()
	page, err := site.Named(m.URL)
	otp := string(m.OTPAuth.Reveal())
	if err != nil || !strings.HasPrefix(otp, "otpauth://totp/") && !strings.HasPrefix(otp, "steam://") {
		return proto.NewError(proto.BadRequest)
	}
	es, err := s.find(ctx, page, m.Account)
	if err != nil {
		return err
	}
	if len(es) > 1 {
		return ambiguous(es)
	}
	e := es[0]
	h := history.Entry{Use: "add_code", Site: page.Host(), Vault: e.from.Name(), Entry: e.Name}
	err = func() error {
		if old, err := e.get(ctx, page, vault.Code); err == nil {
			old.Wipe()
			return proto.NewError(proto.CodeExists)
		}
		store, ok := e.from.(vault.CodeStore)
		if !ok {
			step := proto.NewError(proto.ManualStep)
			step.Vault, step.Name = e.from.Name(), e.Name
			return step
		}
		if history.Check() != nil {
			return proto.NewError(proto.Internal)
		}
		_, err := call(ctx, func(ctx context.Context) (struct{}, error) {
			return struct{}{}, store.StoreCode(ctx, page, e.ID, m.OTPAuth)
		})
		return err
	}()
	h.Outcome = "stored"
	if err != nil {
		h.Outcome = asError(err).Code
	}
	history.Append(h)
	return err
}
