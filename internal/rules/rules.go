// Package rules decides what an agent may do on a site.
package rules

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/site"
)

type Action string

const (
	Allow Action = "allow"
	Ask   Action = "ask"
	Never Action = "never"
)

// The uses a rule can be for. Any means all of them.
const (
	SignIn  = "sign_in"
	Command = "command"
	Code    = "code"
	Any     = "*"
)

// Set is a valid rules file. It is not changed after it was made.
type Set struct {
	Version int          `json:"version"`
	Default string       `json:"default"`
	Rules   []proto.Rule `json:"rules"`
}

// Load reads and validates the file; the error names the line or rule. A
// missing file is an empty set whose default is ask.
func Load(path string) (*Set, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) && path != "" {
		return &Set{Version: 1, Default: string(Ask), Rules: []proto.Rule{}}, nil
	}
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// Parse validates the content of a rules file.
func Parse(b []byte) (*Set, error) {
	if err := checkKeys(b); err != nil {
		return nil, err
	}
	s := new(Set)
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(s); err != nil {
		return nil, fmt.Errorf("line %d: %s", line(b, d.InputOffset()), strings.TrimPrefix(err.Error(), "json: "))
	}
	if s.Version != 1 {
		return nil, errors.New(`"version" must be 1`)
	}
	if s.Default != string(Ask) && s.Default != string(Never) {
		return nil, errors.New(`"default" must be "ask" or "never"`)
	}
	for i, r := range s.Rules {
		if err := Check(r); err != nil {
			return nil, fmt.Errorf("rule %d: %w", i+1, err)
		}
	}
	if s.Rules == nil {
		s.Rules = []proto.Rule{}
	}
	return s, nil
}

// checkKeys refuses what encoding/json lets pass: a name given twice, where
// the last one would win and a never could get lost, names in other case, and
// anything after the end.
func checkKeys(b []byte) error {
	d := json.NewDecoder(bytes.NewReader(b))
	fail := func(what string) error { return fmt.Errorf("line %d: %s", line(b, d.InputOffset()), what) }
	var value func() error
	value = func() error {
		t, err := d.Token()
		if err != nil {
			return fail(strings.TrimPrefix(err.Error(), "json: "))
		}
		delim, ok := t.(json.Delim)
		if !ok {
			return nil
		}
		seen := map[string]bool{}
		for d.More() {
			if delim == '{' {
				k, err := d.Token()
				if err != nil {
					return fail(strings.TrimPrefix(err.Error(), "json: "))
				}
				key := k.(string)
				if seen[key] {
					return fail(fmt.Sprintf("%q is there twice", key))
				}
				if key != strings.ToLower(key) {
					return fail(fmt.Sprintf("unknown field %q", key))
				}
				seen[key] = true
			}
			if err := value(); err != nil {
				return err
			}
		}
		if _, err := d.Token(); err != nil {
			return fail(strings.TrimPrefix(err.Error(), "json: "))
		}
		return nil
	}
	if err := value(); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return fail("something follows the end")
	}
	return nil
}

func line(b []byte, offset int64) int {
	return 1 + bytes.Count(b[:min(offset, int64(len(b)))], []byte("\n"))
}

// Check validates one rule.
func Check(r proto.Rule) error {
	if r.Agent != Any && !proto.ValidAgent(r.Agent) {
		return errors.New(`"agent" must be a name or "*"`)
	}
	if r.Site != Any && !site.IsHost(r.Site) {
		return errors.New(`"site" must be a host such as github.com, in lower case, or "*"; no address or port`)
	}
	if r.Site != Any && r.Action != string(Never) && site.IsPublicSuffix(r.Site) {
		return fmt.Errorf(`anybody can own a site below %s, so a rule for it can only be "never"`, r.Site)
	}
	switch r.Use {
	case SignIn, Command, Any:
	case Code:
		if r.Action != string(Never) {
			return errors.New(`a rule for "code" can only be "never"`)
		}
	default:
		return errors.New(`"use" must be "sign_in", "command", "code" or "*"`)
	}
	switch Action(r.Action) {
	case Allow, Ask, Never:
		return nil
	}
	return errors.New(`"action" must be "allow", "ask" or "never"`)
}

// Decide answers for use sign_in, command or code. The strictest rule that
// matches wins. A code follows its sign-in unless a never rule forbids it.
func (s *Set) Decide(agent, use, host string) Action {
	if use != SignIn && use != Command && use != Code || host == "" {
		return Never
	}
	found := map[Action]bool{}
	for _, r := range s.Rules {
		if concerns(r, agent, use) && covers(r, host) {
			found[Action(r.Action)] = true
		}
	}
	switch {
	case found[Never]:
		return Never
	case use == Code:
		return Allow
	case found[Ask]:
		return Ask
	case found[Allow]:
		return Allow
	}
	return Action(s.Default)
}

func concerns(r proto.Rule, agent, use string) bool {
	return (r.Agent == Any || r.Agent == agent) && (r.Use == Any || r.Use == use)
}

func covers(r proto.Rule, host string) bool { return r.Site == Any || site.Covers(r.Site, host) }

// AsksFor reports whether an ask rule covers host that does not cover allowed,
// the host for which the user was asked already, if any.
func (s *Set) AsksFor(agent, use, host, allowed string) bool {
	return slices.ContainsFunc(s.Rules, func(r proto.Rule) bool {
		return r.Action == string(Ask) && concerns(r, agent, use) && covers(r, host) && (allowed == "" || !covers(r, allowed))
	})
}

// Forbids reports whether a never rule, and not just the default, covers host.
func (s *Set) Forbids(agent, use, host string) bool {
	return slices.ContainsFunc(s.Rules, func(r proto.Rule) bool {
		return r.Action == string(Never) && concerns(r, agent, use) && covers(r, host)
	})
}

// HasNever reports whether any never rule concerns this agent and use.
func (s *Set) HasNever(agent, use string) bool {
	return slices.ContainsFunc(s.Rules, func(r proto.Rule) bool { return r.Action == string(Never) && concerns(r, agent, use) })
}

// CanAllow reports whether a rule for exactly this agent, use and host would
// lead to allow. It does not if a wider rule is stricter.
func (s *Set) CanAllow(agent, use, host string) bool {
	n, err := s.With(proto.Rule{Agent: agent, Site: host, Use: use, Action: string(Allow)})
	return err == nil && n.Decide(agent, use, host) == Allow
}

func same(a, b proto.Rule) bool { return a.Agent == b.Agent && a.Site == b.Site && a.Use == b.Use }

// With returns a set where r replaces the rule for the same agent, site and
// use.
func (s *Set) With(r proto.Rule) (*Set, error) {
	if err := Check(r); err != nil {
		return nil, err
	}
	n := s.Without(r)
	n.Rules = append(n.Rules, r)
	return n, nil
}

// Without returns a set that lacks the rule for the same agent, site and use.
func (s *Set) Without(r proto.Rule) *Set {
	n := *s
	n.Rules = slices.DeleteFunc(slices.Clone(s.Rules), func(o proto.Rule) bool { return same(o, r) })
	return &n
}

// JSON returns the set in the form of the file.
func (s *Set) JSON() []byte {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		panic(err) // only strings and a number
	}
	return append(b, '\n')
}
