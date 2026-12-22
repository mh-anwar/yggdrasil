package daemon

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/history"
	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/rules"
)

// question is open while it is in server.questions. Whoever takes it out
// sends the one answer.
type question struct {
	proto.Approval
	entries  []entry
	answered chan answer
}

type answer struct {
	entry entry
	err   error
}

func newQuestion(agent, use, host, program string, entries []entry) *question {
	q := &question{
		Approval: proto.Approval{Agent: agent, Use: use, Site: host, Program: program},
		entries:  entries, answered: make(chan answer, 1),
	}
	for _, e := range entries {
		q.Accounts = append(q.Accounts, proto.Account{ID: e.fullID(), Account: e.Username, Name: e.Name})
	}
	return q
}

// approvals is the complete list. mu is held.
func (s *server) approvals() proto.Approvals {
	var a proto.Approvals
	for _, q := range s.questions {
		a.Items = append(a.Items, q.Approval)
	}
	return a
}

func (s *server) tellBrowsers() {
	a := s.approvals()
	for _, b := range s.browsers {
		b.send("", a)
	}
}

// ask shows all questions at once and returns the chosen entries. The first
// refusal counts for all and withdraws the rest. gone is another reason to
// stop asking.
func (s *server) ask(ctx context.Context, gone <-chan struct{}, qs ...*question) ([]entry, error) {
	s.mu.Lock()
	if len(s.browsers) == 0 || len(s.questions)+len(qs) > maxQuestions {
		s.mu.Unlock()
		return nil, proto.NewError(proto.NoAnswer)
	}
	for _, q := range qs {
		q.ID = s.nextLocked("a")
		q.ExpiresAt = time.Now().Add(askTime).UnixMilli()
		s.questions = append(s.questions, q)
	}
	s.tellBrowsers()
	s.mu.Unlock()
	defer s.withdraw(qs)

	late := time.NewTimer(askTime)
	defer late.Stop()
	// Any refusal ends the wait at once, whichever question it is for.
	all := make(chan answer)
	stop := make(chan struct{})
	defer close(stop)
	got := make([]entry, len(qs))
	for i, q := range qs {
		go func() {
			select {
			case a := <-q.answered:
				got[i] = a.entry
				select {
				case all <- a:
				case <-stop:
				}
			case <-stop:
			}
		}()
	}
	for range qs {
		select {
		case a := <-all:
			if a.err != nil {
				select {
				case <-gone: // the better reason, if both came
					return nil, errBrowserGone
				default:
					return nil, a.err
				}
			}
		case <-late.C:
			return nil, proto.NewError(proto.NoAnswer)
		case <-gone:
			return nil, errBrowserGone
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return got, nil
}

func (s *server) withdraw(qs []*question) {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := len(s.questions)
	s.questions = slices.DeleteFunc(s.questions, func(q *question) bool { return slices.Contains(qs, q) })
	if len(s.questions) != before {
		s.tellBrowsers()
	}
}

// answer takes the first usable answer. One that names no account although
// several were offered, or another one, does not count.
func (s *server) answer(id string, m proto.Answer) {
	s.mu.Lock()
	i := slices.IndexFunc(s.questions, func(q *question) bool { return q.ID == id })
	if i < 0 {
		s.mu.Unlock()
		return
	}
	q := s.questions[i]
	a := answer{err: proto.NewError(proto.RefusedByUser)}
	action := ""
	switch m.Decision {
	case "never":
		action = string(rules.Never)
	case "allow_once", "allow_always":
		if m.Decision == "allow_always" {
			action = string(rules.Allow)
		}
		j := slices.IndexFunc(q.entries, func(e entry) bool { return e.fullID() == m.AccountID })
		if m.AccountID == "" && len(q.entries) == 1 {
			j = 0
		}
		if j < 0 {
			s.mu.Unlock()
			return
		}
		a = answer{entry: q.entries[j]}
	}
	s.questions = slices.Delete(s.questions, i, i+1)
	s.tellBrowsers()
	s.mu.Unlock()

	if action != "" {
		// If the rule cannot be written, the answer still counts this time.
		s.putRule(proto.Rule{Agent: q.Agent, Site: q.Site, Use: q.Use, Action: action})
	}
	q.answered <- a
}

// Rules. The file is read anew for each decision.

func (s *server) rules() (*rules.Set, error) {
	s.rulesMu.Lock()
	defer s.rulesMu.Unlock()
	return s.loadRules()
}

func (s *server) loadRules() (*rules.Set, error) {
	b, err := os.ReadFile(paths.Rules())
	if err != nil && (!errors.Is(err, fs.ErrNotExist) || paths.Rules() == "") {
		return nil, proto.NewError(proto.RulesInvalid)
	}
	if s.rulesSeen && !bytes.Equal(b, s.rulesFile) {
		history.Append(history.Entry{Use: "rules", Outcome: "changed", Via: "file"})
	}
	s.rulesSeen, s.rulesFile = true, b
	if err != nil {
		b = []byte(`{"version":1,"default":"ask"}`)
	}
	set, err := rules.Parse(b)
	if err != nil {
		return nil, proto.NewError(proto.RulesInvalid)
	}
	return set, nil
}

func (s *server) putRule(r proto.Rule) error {
	return s.changeRules(r, false, func(set *rules.Set) (*rules.Set, error) { return set.With(r) })
}

func (s *server) deleteRule(r proto.Rule) error {
	return s.changeRules(r, true, func(set *rules.Set) (*rules.Set, error) { return set.Without(r), nil })
}

func (s *server) changeRules(r proto.Rule, removed bool, change func(*rules.Set) (*rules.Set, error)) error {
	s.rulesMu.Lock()
	defer s.rulesMu.Unlock()
	set, err := s.loadRules()
	if err != nil {
		return err
	}
	before := set.JSON()
	if set, err = change(set); err != nil {
		return proto.NewError(proto.BadRequest)
	}
	b := set.JSON()
	if bytes.Equal(b, before) {
		return nil
	}
	if history.Check() != nil || paths.WriteFile(paths.Rules(), b) != nil {
		return proto.NewError(proto.Internal)
	}
	s.rulesFile = b
	history.Append(history.Entry{Use: "rules", Outcome: "changed", Via: "browser", Removed: removed, Rule: &r})
	return nil
}

func (c *conn) sendRules(id string, err error) {
	if err == nil {
		var set *rules.Set
		if set, err = c.s.rules(); err == nil {
			c.send(id, proto.Rules{Default: set.Default, Rules: set.Rules})
			return
		}
	}
	c.send(id, asError(err))
}
