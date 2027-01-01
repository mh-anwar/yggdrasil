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

func newQuestion(set *rules.Set, agent, use, host string, way rules.Way, entries []entry) *question {
	q := &question{
		Approval: proto.Approval{
			Agent: agent, Use: use, Site: host, Through: way.Through, Program: way.Path, Inline: way.Inline, Replaceable: way.Replaceable,
			Always: set.CanAllow(agent, use, host, way),
		},
		entries: entries, answered: make(chan answer, 1),
	}
	for _, e := range entries {
		q.Accounts = append(q.Accounts, proto.Account{ID: e.fullID(), Account: clip(e.Username), Name: clip(e.Name)})
	}
	return q
}

// Only the native window and compatible terminals see connection and action questions. mu is held.
func (s *server) approvals() proto.Approvals { return s.questionsFor(false, false) }
func (s *server) questionsFor(connections, actions bool) proto.Approvals {
	var a proto.Approvals
	for _, q := range s.questions {
		if (q.Use != "connect" || connections) && (q.Use != "action" || actions) {
			a.Items = append(a.Items, q.Approval)
		}
	}
	return a
}

func (s *server) tellBrowsers() {
	a := s.approvals()
	for _, b := range s.browsers {
		b.send("", a)
	}
}

// interrupted is why ask ended: the page sent this message meanwhile.
type interrupted struct{ m proto.Message }

func (*interrupted) Error() string { return "daemon: the page changed" }

// ask shows all questions of one request at once and returns the chosen
// entries. The first refusal counts for all and withdraws the rest. For a
// sign-in it also stops when its browser b is gone or its page sends
// something.
func (s *server) ask(ctx context.Context, b *conn, page <-chan proto.Message, qs ...*question) ([]entry, error) {
	var gone <-chan struct{}
	if b != nil {
		gone = b.ctx.Done()
	}
	if err := s.show(qs); err != nil {
		return nil, err
	}
	defer s.withdraw(qs)
	defer s.notify(ctx, qs)()

	defer reportWait(ctx, askTime)()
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
		case m := <-page:
			return nil, &interrupted{m}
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

// notify tells the user on the desktop, unless a browser that may answer shows
// the question already. The returned function takes the notification away.
func (s *server) notify(ctx context.Context, qs []*question) func() {
	s.mu.Lock()
	shown := slices.ContainsFunc(s.browsers, func(b *conn) bool { return b.refusal == "" })
	s.mu.Unlock()
	if shown && qs[0].Use != "connect" && qs[0].Use != "action" {
		return func() {}
	}
	q := qs[0]
	who, what := q.Agent, "sign in to "+q.Site
	if q.Through != "" {
		who += " through " + q.Through
	}
	if q.Use == rules.Command {
		what = "use a key for " + q.Site
	}
	ctx, stop := context.WithTimeout(ctx, askTime)
	if q.Use == "action" {
		what = "take an action on " + q.Site
	}
	title := "Yggdrasil: " + who + " wants to " + what
	if q.Use == "connect" {
		title = "Connect AgentSurf to Yggdrasil?"
	}
	message := "Open Yggdrasil Passwords to review the request or use ygg approve."
	if d, ok := s.window.Controls.(desktop); ok && d.terminal {
		message = "To answer, run in a terminal: ygg approve"
	}
	go s.tell(ctx, title, message)
	return stop
}

// show adds the questions to the list, all or none.
func (s *server) show(qs []*question) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	mine := len(qs)
	for _, q := range s.questions {
		if q.Agent == qs[0].Agent {
			mine++
		}
	}
	if mine > maxOfOne || len(s.questions)+len(qs) > maxQuestions {
		return proto.NewError(proto.NoAnswer)
	}
	before := s.questions
	for _, q := range qs {
		q.ID = s.nextLocked("a")
		q.ExpiresAt = time.Now().Add(askTime).UnixMilli()
	}
	s.questions = append(slices.Clone(before), qs...)
	if _, err := proto.Encode("", s.questionsFor(true, true)); err != nil { // too long to be sent
		s.questions = before
		return proto.NewError(proto.Internal)
	}
	s.tellBrowsers()
	s.window.Alert.Store(true)
	return nil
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

// answer passes an answer on. A user at a terminal hears whether it counted; a
// browser sees it in the next list. If the rule of the answer cannot be saved,
// it counts this once and both hear of it.
func (c *conn) answer(id string, m proto.Answer) {
	if m.Decision == "connect" && c.hello.Role != proto.RoleUser {
		c.send(id, proto.NewError(proto.NotAllowed))
		return
	}
	via := "browser"
	if c.hello.Role == proto.RoleUser {
		via = "terminal"
	}
	counted, err := c.s.answerFrom(id, m, via)
	switch {
	case c.hello.Role == proto.RoleBrowser && err != nil:
		c.send(id, asError(err))
	case c.hello.Role == proto.RoleBrowser:
	case !counted:
		c.send(id, proto.NewError(proto.QuestionClosed))
	case err != nil:
		c.sendResult(id, proto.AnswerResult{RuleError: asError(err).Code})
	default:
		c.sendResult(id, nil)
	}
}

// answer takes the first usable answer. One that names no account although
// several were offered, or another one, does not count.
func (s *server) answerFrom(id string, m proto.Answer, via string) (counted bool, ruleErr error) {
	s.mu.Lock()
	i := slices.IndexFunc(s.questions, func(q *question) bool { return q.ID == id })
	if i < 0 {
		s.mu.Unlock()
		return false, nil
	}
	q := s.questions[i]
	if time.Now().UnixMilli() >= q.ExpiresAt {
		s.mu.Unlock()
		return false, nil
	}
	a := answer{err: proto.NewError(proto.RefusedByUser)}
	action := ""
	if q.Use == "action" && ((via != "terminal" && via != "window") || m.Decision != "refuse" && m.Decision != "allow_once") {
		s.mu.Unlock()
		return false, nil
	}
	if q.Use == "connect" && m.Decision != "connect" && m.Decision != "refuse" || q.Use != "connect" && m.Decision == "connect" {
		s.mu.Unlock()
		return false, nil
	}
	switch m.Decision {
	case "connect":
		a = answer{}
	case "never":
		action = string(rules.Never)
	case "allow_once", "allow_always":
		if q.Use == "action" {
			a = answer{}
			break
		}
		if m.Decision == "allow_always" {
			action = string(rules.Allow)
		}
		j := slices.IndexFunc(q.entries, func(e entry) bool { return e.fullID() == m.AccountID })
		if m.AccountID == "" && len(q.entries) == 1 {
			j = 0
		}
		if j < 0 {
			s.mu.Unlock()
			return false, nil
		}
		a = answer{entry: q.entries[j]}
	}
	s.questions = slices.Delete(s.questions, i, i+1)
	s.tellBrowsers()
	s.mu.Unlock()

	if action != "" {
		// Before the answer is passed on, so that it holds for what comes next.
		ruleErr = s.putAnswer(q.Always, q.rule(action), via)
	}
	q.answered <- a
	return true, ruleErr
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
	return s.changeRulesFrom(r, false, "browser", func(set *rules.Set) (*rules.Set, error) { return set.With(r) })
}

// rule is what Always allow and Never write. Always is for this program only,
// Never for all of them, since a copy of the program would get around it.
func (q *question) rule(action string) proto.Rule {
	r := proto.Rule{Agent: q.Agent, Through: q.Through, Site: q.Site, Use: q.Use, Action: action}
	if action == string(rules.Allow) {
		r.Program = q.Program
	}
	return r
}

// putAnswer writes the rule of an answer, but not one that would change nothing
// because a wider rule is stricter.
func (s *server) putAnswer(always bool, r proto.Rule, via string) error {
	return s.changeRulesFrom(r, false, via, func(set *rules.Set) (*rules.Set, error) {
		if r.Action == string(rules.Allow) && (!always || !set.CanAllow(r.Agent, r.Use, r.Site, rules.Way{Path: r.Program, Through: r.Through})) {
			return nil, proto.NewError(proto.BadRequest)
		}
		return set.With(r)
	})
}

func (s *server) deleteRule(r proto.Rule) error {
	return s.changeRulesFrom(r, true, "browser", func(set *rules.Set) (*rules.Set, error) { return set.Without(r), nil })
}

func (s *server) changeRulesFrom(r proto.Rule, removed bool, via string, change func(*rules.Set) (*rules.Set, error)) error {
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
	return s.saveRules(before, set, history.Entry{Use: "rules", Outcome: "changed", Via: via, Removed: removed, Rule: &r})
}

// rulesMu is held across the read, write and history update.
func (s *server) saveRules(before []byte, set *rules.Set, event history.Entry) error {
	b := set.JSON()
	if bytes.Equal(b, before) {
		return nil
	}
	if history.Check() != nil || paths.WriteFile(paths.Rules(), b) != nil {
		return proto.NewError(proto.Internal)
	}
	s.rulesFile = b
	history.Append(event)
	return nil
}

func (s *server) setSignIns(mode, via string) error {
	s.rulesMu.Lock()
	defer s.rulesMu.Unlock()
	if err := s.browserDefault(mode, via); err != nil {
		return err
	}
	if s.auto.set("") {
		history.Append(history.Entry{Use: "auto", Outcome: "off", Via: via})
	}
	return nil
}

// Caller holds rulesMu. Switching to the model also clears the saved allow.
func (s *server) browserDefault(mode, via string) error {
	set, err := s.loadRules()
	if err != nil {
		return err
	}
	before := set.JSON()
	if mode == "allow" && set.Default == "never" {
		return proto.NewError(proto.BadRequest)
	}
	set.BrowserAllow = mode == "allow"
	return s.saveRules(before, set, history.Entry{Use: "sign_ins", Outcome: mode, Via: via})
}

func (c *conn) sendRules(id string, err error) {
	if err == nil {
		var set *rules.Set
		if set, err = c.s.rules(); err == nil {
			mode := "ask"
			if set.BrowserAllow {
				mode = "allow"
			} else if c.s.auto.on() {
				mode = "check"
			}
			c.send(id, proto.Rules{Mode: mode, Default: set.Default, Rules: set.Rules})
			return
		}
	}
	c.send(id, asError(err))
}

type waitReporter struct{}

func reportWait(ctx context.Context, limit time.Duration) func() {
	if send, ok := ctx.Value(waitReporter{}).(func(int64)); ok && limit.Milliseconds() > 0 {
		send(limit.Milliseconds())
		return func() { send(0) }
	}
	return func() {}
}
