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
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/mh-anwar/yggdrasil/internal/program"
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
	BrowserAllow bool         `json:"allow_browser_sign_ins,omitempty"`
	Version      int          `json:"version"`
	Default      string       `json:"default"`
	Rules        []proto.Rule `json:"rules"`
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
	if s.BrowserAllow && s.Default == string(Never) {
		return nil, errors.New(`"allow_browser_sign_ins" requires "default": "ask"`)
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
	if r.Through != "" && (!proto.ValidSurface(r.Through) || r.Use != SignIn && r.Use != Code) {
		return errors.New(`"through" must be the name of a program that shows pages itself, not of a browser, and "use" then "sign_in" or "code"`)
	}
	if r.Program != "" {
		if r.Use != Command {
			return errors.New(`"program" can only be there when "use" is "command"`)
		}
		if !filepath.IsAbs(r.Program) || filepath.Clean(r.Program) != r.Program || utf8.RuneCountInString(r.Program) > proto.MaxProgram || !program.Readable(r.Program) {
			return errors.New(`"program" must be the full path of a program, such as "/usr/bin/gh"`)
		}
	}
	if r.Action == string(Allow) && r.Use == Command && r.Program == "" {
		return errors.New(`a rule that allows commands must say which program: add "program" with its full path, such as "/usr/bin/gh"`)
	}
	if r.Action == string(Allow) && r.Use == Any {
		return errors.New(`"use" cannot be "*" in a rule that allows: make one rule with "sign_in", and one with "command" for each program, with its full path in "program"`)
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

// Way is how an agent would use a password or key.
type Way struct {
	Connected bool // installation key confirmed by the user
	// Through is the surface of a sign-in: a program that shows pages itself.
	Through string
	// Path is the program of a command.
	Path string
	// Inline means that it only runs what it is given. Such a one is never
	// allowed by a rule.
	Inline bool
	// Replaceable means that programs of the user can put something else in
	// its place. The user is not offered to allow it for good.
	Replaceable bool
}

// Decide answers for use sign_in or code, and for a command whose program is
// not known, which no rule allows. The strictest rule that matches wins. A
// code follows its sign-in unless a never rule forbids it.
func (s *Set) Decide(agent, use, host string) Action {
	return s.DecideFor(agent, use, host, Way{})
}

// DecideFor answers with regard to the way.
func (s *Set) DecideFor(agent, use, host string, w Way) Action {
	if use != SignIn && use != Command && use != Code || host == "" {
		return Never
	}
	found := map[Action]bool{}
	for _, r := range s.Rules {
		if concerns(r, agent, use, w) && covers(r, host) {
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
	case use == SignIn && (w.Through == "" || w.Connected) && s.BrowserAllow && s.Default == string(Ask):
		return Allow
	}
	return Action(s.Default)
}

func concerns(r proto.Rule, agent, use string, w Way) bool {
	return (r.Agent == Any || r.Agent == agent) && (r.Use == Any || r.Use == use) &&
		(r.Program == "" || r.Program == w.Path) && !(w.Inline && r.Action == string(Allow)) &&
		(r.Through == w.Through || r.Through == "" && r.Action != string(Allow))
}

func covers(r proto.Rule, host string) bool { return r.Site == Any || site.Covers(r.Site, host) }

// AsksFor reports whether an ask rule for sign-ins covers host that does not cover allowed,
// the host for which the user was asked already, if any.
func (s *Set) AsksFor(agent, host, allowed string, w Way) bool {
	return slices.ContainsFunc(s.Rules, func(r proto.Rule) bool {
		return r.Action == string(Ask) && concerns(r, agent, SignIn, w) && covers(r, host) && (allowed == "" || !covers(r, allowed))
	})
}

// Forbids reports whether a never rule, and not just the default, forbids a
// command to use a key of host.
func (s *Set) Forbids(agent, host string, w Way) bool {
	return slices.ContainsFunc(s.Rules, func(r proto.Rule) bool {
		return r.Action == string(Never) && concerns(r, agent, Command, w) && covers(r, host)
	})
}

// HasNever reports whether any never rule concerns this command.
func (s *Set) HasNever(agent string, w Way) bool {
	return slices.ContainsFunc(s.Rules, func(r proto.Rule) bool { return r.Action == string(Never) && concerns(r, agent, Command, w) })
}

// CanAllow reports whether a rule for exactly this agent, use and host would
// lead to allow and mean what it says. A wider rule can be stricter.
func (s *Set) CanAllow(agent, use, host string, w Way) bool {
	if w.Replaceable {
		return false
	}
	n, err := s.With(proto.Rule{Agent: agent, Site: host, Use: use, Program: w.Path, Through: w.Through, Action: string(Allow)})
	return err == nil && n.DecideFor(agent, use, host, w) == Allow
}

func same(a, b proto.Rule) bool {
	return a.Agent == b.Agent && a.Site == b.Site && a.Use == b.Use && a.Program == b.Program && a.Through == b.Through
}

// With returns a set where r replaces the rule for the same agent,
// surface, site, use and program.
func (s *Set) With(r proto.Rule) (*Set, error) {
	if err := Check(r); err != nil {
		return nil, err
	}
	n := s.Without(r)
	n.Rules = append(n.Rules, r)
	return n, nil
}

// Without returns a set that lacks the rule for the same agent,
// surface, site, use and program.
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

// ForSignIn returns only the policy inputs for the named agent's login hosts.
func (s *Set) ForSignIn(agent string, hosts []string, way Way) Set {
	out := *s
	out.Rules = nil
	for _, r := range s.Rules {
		if concerns(r, agent, SignIn, way) && slices.ContainsFunc(hosts, func(host string) bool { return covers(r, host) }) {
			out.Rules = append(out.Rules, r)
		}
	}
	return out
}
