package daemon

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/program"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/rules"
)

// desktop is installed only in the daemon's own GTK window. No IPC message
// can supply any of its arguments. Terminal-only installations stay that way.
type desktop struct {
	s        *server
	terminal bool
}

func (d desktop) check() error {
	if d.terminal {
		return errors.New("This installation only accepts changes and answers in a terminal.")
	}
	if d.s.window.File.Agents() != nil && !d.s.window.File.WindowOpen() {
		return errors.New("Unlock the window before reviewing requests or changing access.")
	}
	return nil
}

func (d desktop) Pending() []proto.Approval {
	if d.check() != nil {
		return nil
	}
	d.s.mu.Lock()
	defer d.s.mu.Unlock()
	items := d.s.questionsFor(true, true).Items
	if d.s.phone != nil {
		items = append(items, d.s.phone.view)
	}
	return items
}
func (d desktop) Answer(id string, m proto.Answer) error {
	if err := d.check(); err != nil {
		return err
	}
	d.s.mu.Lock()
	if w := d.s.phone; w != nil && w.view.ID == id && m.Decision == "refuse" {
		w.cancel()
		d.s.mu.Unlock()
		return nil
	}
	d.s.mu.Unlock()
	counted, err := d.s.answerFrom(id, m, "window")
	if !counted {
		return errors.New("The request ended or the account is no longer available.")
	}
	if err != nil {
		return errors.New("The answer counted once. The rule could not be saved.")
	}
	return nil
}
func (d desktop) Settings() (*rules.Set, string, error) {
	if err := d.check(); err != nil {
		return nil, "", err
	}
	set, err := d.s.rules()
	if err != nil {
		return nil, "", errors.New("Cannot read the rules. Check rules.json.")
	}
	mode := "ask"
	if set.BrowserAllow {
		mode = "allow"
	} else if d.s.auto.on() {
		mode = "check"
	}
	return set, mode, nil
}
func (d desktop) Change(r proto.Rule, remove bool) error {
	if err := d.check(); err != nil {
		return err
	}
	if err := rules.Check(r); err != nil {
		return err
	}
	return d.s.changeRulesFrom(r, remove, "window", func(set *rules.Set) (*rules.Set, error) {
		if remove {
			return set.Without(r), nil
		}
		return set.With(r)
	})
}
func (d desktop) Mode(ctx context.Context, mode string) error {
	if err := d.check(); err != nil {
		return err
	}
	switch mode {
	case "ask", "allow":
		return d.s.setSignIns(mode, "window")
	case "check":
		cmd, err := program.Resolve("claude", "")
		if err != nil {
			return errors.New("Claude Code was not found. The previous setting is unchanged.")
		}
		ctx, stop := context.WithTimeout(ctx, time.Minute)
		defer stop()
		if d.s.setAutoFrom(ctx, proto.Auto{On: true, Command: cmd}, "window") != nil {
			return errors.New("Could not start the automatic check. Check Claude Code and its sign-in.")
		}
		return nil
	}
	return proto.NewError(proto.BadRequest)
}
func (d desktop) Disconnect() error {
	if err := d.check(); err != nil {
		return err
	}
	if err := os.Remove(paths.AgentSurf()); err != nil && !os.IsNotExist(err) {
		return errors.New("Could not disconnect AgentSurf.")
	}
	return nil
}

// Stopping is the only change allowed while the window is locked.
func (d desktop) CanStopAgents() bool { return !d.terminal }

// Agents returns whether all agent requests are stopped. Status is public.
func (d desktop) Agents(mode string) (bool, error) {
	if mode != "status" && !(mode == "stop" && d.CanStopAgents()) {
		if err := d.check(); err != nil {
			return false, err
		}
	}
	if mode == "allow" && !d.s.window.File.WindowOpen() {
		return false, errors.New("Unlock the window before allowing agents again.")
	}
	state, err := d.s.setAccess(mode)
	if err != nil {
		return state.Stopped, errors.New("Could not update agent access. Check ygg agents status.")
	}
	return state.Stopped, nil
}
