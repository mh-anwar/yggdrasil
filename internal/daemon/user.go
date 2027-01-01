package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/mh-anwar/yggdrasil/internal/history"
	"github.com/mh-anwar/yggdrasil/internal/otpimport"
	"github.com/mh-anwar/yggdrasil/internal/program"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/redact"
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
	decision string // rule, or asked once the user has been asked
	answer   string
	waited   int
	value    vault.Secret
}

// secrets releases the keys of one command: all or none.
func (s *server) secrets(ctx context.Context, agent string, req proto.SecretsRequest) (res proto.SecretsResult, err error) {
	ctx, finish, err := s.admit(ctx)
	if err != nil {
		return res, err
	}
	defer finish()
	if !filepath.IsAbs(req.Program) || !program.Readable(req.Program) {
		return res, proto.NewError(proto.BadRequest)
	}
	// Not only what the client says: an old one may know fewer such programs.
	prog := rules.Way{Path: req.Program, Inline: req.Inline || program.Inline(req.Program),
		Replaceable: req.Replaceable || s.replaceable(req.Program)}
	var ws []*wanted
	for name, ref := range req.Secrets {
		page, err := site.Named(ref.URL)
		if err == site.ErrNotHTTPS {
			return res, proto.NewError(proto.NotHTTPS)
		}
		if err != nil || !page.Known() { // it may be a key, so it is not written down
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
		if recordSecrets(agent, prog, outcome, ws) != nil && err == nil {
			err = proto.NewError(proto.Internal) // nothing is released without a record
		}
		if err != nil {
			wipe(ws)
			return
		}
		res.Values = map[string]vault.Secret{}
		for _, w := range ws {
			res.Values[w.name] = w.value
		}
	}()

	// The rules are read again after every wait, for the user may have changed
	// them. A round that finds nothing to ask with all values at hand is the
	// last. Each round asks for a key at most once, so there is an end.
	for fetched := false; ; fetched = true {
		set, err := s.rules()
		if err != nil {
			return res, err
		}
		var open []*wanted
		for _, w := range ws {
			action := set.DecideFor(agent, rules.Command, w.page.Host(), prog)
			if action == rules.Never || w.entry.from != nil && forbidden(set, agent, prog, w.entry) {
				return res, proto.NewError(proto.DeniedByRule)
			}
			if action == rules.Ask && w.decision == "rule" {
				open = append(open, w)
			}
		}
		if fetched && len(open) == 0 {
			return res, ctx.Err()
		}
		if slices.ContainsFunc(ws, func(w *wanted) bool { return w.ref.Field == string(vault.Code) }) {
			return res, proto.NewError(proto.NoField) // codes are for sign-ins only
		}
		if err := s.choose(ctx, set, agent, prog, ws, open); err != nil {
			return res, err
		}
		if history.Check() != nil {
			return res, proto.NewError(proto.Internal)
		}
		wipe(ws)
		for _, w := range ws {
			if w.value, err = w.entry.get(ctx, w.page, vault.Field(w.ref.Field)); err != nil {
				return res, err
			}
			if redact.TooShort(w.value) {
				return res, proto.NewError(proto.SecretTooShort)
			}
			if v := w.value.Reveal(); len(v) > proto.MaxSecret || !utf8.Valid(v) || slices.Contains(v, 0) {
				return res, proto.NewError(proto.VaultError)
			}
		}
	}
}

func wipe(ws []*wanted) {
	for _, w := range ws {
		w.value.Wipe()
	}
}

// choose finds the entry of each key, asking the user about those in open.
func (s *server) choose(ctx context.Context, set *rules.Set, agent string, prog rules.Way, ws, open []*wanted) error {
	found := map[string][]entry{}
	var qs []*question
	groups := map[string]*question{} // keys of the same site and entries
	members := map[*question][]*wanted{}
	for _, w := range ws {
		ask := slices.Contains(open, w)
		if w.entry.from != nil && !ask {
			continue
		}
		key := w.page.Origin() + "\n" + w.ref.Account
		es, ok := found[key]
		if !ok {
			var err error
			if es, err = s.find(ctx, w.page, w.ref.Account); err != nil {
				return err
			}
			es = slices.DeleteFunc(es, func(e entry) bool { return forbidden(set, agent, prog, e) })
			found[key] = es
		}
		if len(es) == 0 {
			return proto.NewError(proto.DeniedByRule)
		}
		if !ask {
			if len(es) > 1 {
				return ambiguous(es)
			}
			w.entry = es[0]
			continue
		}
		key = w.page.Origin()
		for _, e := range es {
			key += "\n" + e.fullID()
		}
		q := groups[key]
		if q == nil {
			q = newQuestion(set, agent, rules.Command, w.page.Host(), prog, es)
			groups[key] = q
			qs = append(qs, q)
		}
		q.Keys = append(q.Keys, proto.Key{Variable: w.name, Field: w.ref.Field})
		members[q] = append(members[q], w)
	}
	if len(qs) == 0 {
		return nil
	}
	since := time.Now()
	got, err := s.ask(ctx, nil, nil, qs...)
	answer, waited := answered(err, since)
	for i, q := range qs {
		for _, w := range members[q] {
			w.decision, w.answer, w.waited = "asked", answer, waited
			if err == nil {
				w.entry = got[i]
			}
		}
	}
	return err
}

// forbidden reports whether a never rule for commands covers any address of
// the entry. One that cannot be read counts as covered, if there is any.
func forbidden(set *rules.Set, agent string, prog rules.Way, e entry) bool {
	return slices.ContainsFunc(e.URLs, func(u string) bool {
		if strings.TrimSpace(u) == "" {
			return false
		}
		host, err := site.HostOf(u)
		if err != nil {
			return set.HasNever(agent, prog)
		}
		return set.Forbids(agent, host, prog)
	})
}

// recordSecrets writes one line for each entry, with the names it was for.
func recordSecrets(agent string, prog rules.Way, outcome string, ws []*wanted) error {
	var lines []*history.Entry
	for _, w := range ws {
		h := history.Entry{Agent: agent, Use: rules.Command, Site: w.page.Host(), Decision: w.decision, Answer: w.answer, Waited: w.waited, Outcome: outcome, Program: prog.Path, Inline: prog.Inline}
		if w.entry.from != nil {
			h.Vault, h.Entry, h.Account = w.entry.from.Name(), clip(w.entry.Name), w.entry.label()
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
	providers := s.activeProviders()
	out := proto.Status{FileAccess: s.window.File.Agents().Label(), WindowOpen: s.window.File.WindowOpen(), Version: s.version, PID: os.Getpid(), PrivateOnly: s.privateOnly, Providers: make([]proto.ProviderState, len(providers))}
	var wg sync.WaitGroup
	for i, p := range providers {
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
		out.Browsers = append(out.Browsers, proto.Browser{Browser: b.hello.Browser, Version: b.hello.Version, MayAnswer: b.refusal == ""})
	}
	s.mu.Unlock()
	out.Auto = s.auto.on()
	if set, err := s.rules(); err == nil {
		out.Rules = proto.RulesState{OK: true, BrowserAllow: set.BrowserAllow, Count: len(set.Rules)}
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

func (s *server) codeEntry(ctx context.Context, address, account string) (site.Site, entry, error) {
	page, err := site.Named(address)
	if err != nil || !page.Known() {
		return site.Site{}, entry{}, proto.NewError(proto.BadRequest)
	}
	es, err := s.find(ctx, page, account)
	if err != nil {
		return site.Site{}, entry{}, err
	}
	if len(es) > 1 {
		return site.Site{}, entry{}, ambiguous(es)
	}
	return page, es[0], nil
}

// checkCode is an explicit user diagnostic. It never signs in, unblocks an
// approval, or returns the code to the caller.
func (s *server) checkCode(ctx context.Context, m proto.CheckCode) error {
	page, e, err := s.codeEntry(ctx, m.URL, m.Account)
	if err != nil {
		return err
	}
	if history.Check() != nil {
		return proto.NewError(proto.Internal)
	}
	code, err := e.get(ctx, page, vault.Code)
	if err == nil && (len(code.Reveal()) == 0 || code.CodePeriod() <= codeMinLeft) {
		err = proto.NewError(proto.VaultError)
	}
	code.Wipe()
	h := history.Entry{Use: "check_code", Site: page.Host(), Vault: e.from.Name(), Outcome: "ready"}
	if err != nil {
		h.Outcome = asError(err).Code
	}
	if history.Append(h) != nil {
		return proto.NewError(proto.Internal)
	}
	return err
}

func (s *server) addCode(ctx context.Context, m proto.AddCode) error {
	defer m.OTPAuth.Wipe()
	otp := string(m.OTPAuth.Reveal())
	if !strings.HasPrefix(otp, "otpauth://totp/") && !strings.HasPrefix(otp, "steam://") {
		return proto.NewError(proto.BadRequest)
	}
	codes, _, err := otpimport.Parse(otp)
	if err != nil || len(codes) != 1 {
		return proto.NewError(proto.BadRequest)
	}
	codes[0].Key.Wipe()
	page, e, err := s.codeEntry(ctx, m.URL, m.Account)
	if err != nil {
		return err
	}
	h := history.Entry{Use: "add_code", Site: page.Host(), Vault: e.from.Name(), Entry: clip(e.Name)}
	err = func() error {
		if old, err := e.get(ctx, page, vault.Code); err == nil {
			old.Wipe()
			return proto.NewError(proto.CodeExists)
		} else if !errors.Is(err, proto.NewError(proto.NoField)) {
			return err // a vault error is not evidence that the field is empty
		}
		store, ok := e.from.(vault.CodeStore)
		if !ok {
			step := proto.NewError(proto.ManualStep)
			step.Vault, step.Name = e.from.Name(), clip(e.Name)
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
