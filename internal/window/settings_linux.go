//go:build amd64 || arm64

package window

import (
	"context"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/rules"
	"github.com/mh-anwar/yggdrasil/internal/site"
)

func combo(b ptr, options []string, index int) ptr {
	p := add(b, gtk_combo_box_text_new())
	for _, option := range options {
		gtk_combo_box_text_append_text(p, option)
	}
	gtk_combo_box_set_active(p, int32(max(0, index)))
	return p
}

func (u *ui) settings() {
	set, mode, err := u.Controls.Settings()
	if err != nil {
		u.say(err.Error())
		return
	}
	col := box(1, 10, 24)
	scroll(u.page(), col)
	u.escape = u.back
	top := add(col, box(0, 8, 0))
	grow(top, text("Agent access", "title"))
	u.button(top, "_Back", u.back)
	stopped, err := u.Controls.Agents("status")
	if err != nil {
		note(col, "Cannot read the agent access setting.")
	} else {
		row := add(col, named(box(0, 6, 0), "row"))
		status, label, mode := "Agents follow your rules", "Stop all agents", "stop"
		if stopped {
			status, label, mode = "All agents stopped", "Allow agents again", "allow"
		}
		grow(row, text(status, "strong"))
		switchButton := u.button(row, label, func() {
			if stopped && time.Now().Before(u.approveAfter) {
				return
			}
			_, err := u.Controls.Agents(mode)
			u.settings()
			if err != nil {
				u.say(err.Error())
			}
		})
		if stopped && !u.unlocked {
			gtk_widget_set_sensitive(switchButton, 0)
			note(col, "Unlock a file to allow agents again, or use ygg agents allow in a trusted terminal.")
		} else if stopped {
			u.approveAfter = time.Now().Add(time.Second)
			gtk_widget_set_sensitive(switchButton, 0)
			u.refresh = func() {
				if time.Now().After(u.approveAfter) {
					gtk_widget_set_sensitive(switchButton, 1)
				}
			}
			note(col, "Allowing agents again restores your rules. Removed profiles stay deleted.")
		} else {
			note(col, "Stopping cancels requests and deletes local AgentSurf profiles. Websites may keep you signed in.")
		}
	}
	add(col, text("Browser sign-ins", "strong"))
	note(col, "This choice applies to all agents on sites without stricter rules. Commands have separate rules.")
	modes := []string{"ask", "check", "allow"}
	pick := add(col, box(0, 8, 0))
	choice := combo(pick, []string{"Ask me", "Ask only when unsure", "Don’t ask"}, slices.Index(modes, mode))
	description := add(col, text("", "muted"))
	gtk_label_set_ellipsize(description, 0)
	gtk_label_set_line_wrap(description, 1)
	gtk_label_set_max_width_chars(description, 70)
	apply := u.button(pick, "Appl_y", func() {
		selected := modes[gtk_combo_box_get_active(choice)]
		if selected == "ask" {
			if err := u.Controls.Mode(context.Background(), selected); err != nil {
				u.say(err.Error())
				return
			}
			u.settings()
			return
		}
		u.confirmMode(selected)
	})
	explain := func() {
		next := modes[gtk_combo_box_get_active(choice)]
		descriptions := map[string]string{"ask": "Review each sign-in unless a rule already decides it.", "check": "Claude Code checks ordinary requests. If it cannot decide, you are asked.", "allow": "Any agent can sign in to saved sites, including sensitive accounts. Ask and never rules still apply."}
		gtk_label_set_text(description, descriptions[next])
		active := int32(1)
		if mode == next || set.Default == "never" {
			active = 0
		}
		gtk_widget_set_sensitive(apply, active)
	}
	u.on(choice, "changed", explain)
	explain()
	if set.Default == "never" {
		note(col, "Your default rule blocks sign-ins. Only specific exceptions can allow them.")
	}
	row := add(col, named(box(0, 8, 0), "row"))
	if info, e := os.Stat(paths.AgentSurf()); e == nil && info.Size() == 64 {
		grow(row, text("AgentSurf is connected", "strong"))
		u.button(row, "Disconnect", func() {
			if e := u.Controls.Disconnect(); e != nil {
				u.say(e.Error())
				return
			}
			u.settings()
			u.say("Disconnected. Existing website sessions and rules remain.")
		})
	} else {
		grow(row, text("AgentSurf is not connected", "strong"))
		u.button(row, "Review requests", u.requestsPage)
		note(col, "Start a sign-in in AgentSurf, then review its connection request here.")
	}
	if paths.TetherSupported() {
		phone := add(col, named(box(0, 8, 0), "row"))
		label, mode := "Connect Tether", "tether_on"
		if paths.TetherEnabled() {
			label, mode = "Disconnect Tether", "tether_off"
		}
		grow(phone, text(paths.TetherStatus(), "strong"))
		u.button(phone, label, func() {
			if _, err := u.Controls.Agents(mode); err != nil {
				u.say(err.Error())
				return
			}
			u.settings()
		})
		note(col, "Tether asks you before every phone code. Turn on Approve codes for Yggdrasil in Tether settings. Agent access there can stay off.")
	}
	u.ruleList(col, set, "")
	u.show(choice)
}
func (u *ui) confirmMode(mode string) {
	b := u.form("Change browser sign-ins?")
	u.escape = u.settings
	if mode == "allow" {
		note(b, "Any agent can sign in to any saved site, including sensitive accounts. Ask and never rules still apply. This stays on after restart.")
	} else {
		note(b, "Claude Code can approve routine requests. Anthropic receives the agent and site names, browser type and past approval timing and frequency. Passwords, keys, codes and account names stay out of the check.")
		note(b, "The check ends when the daemon stops. It will be tried with an example site first.")
	}
	bar := add(b, box(0, 6, 0))
	cancel := u.button(bar, "Cancel", u.settings)
	var apply ptr
	apply = u.button(bar, "Confirm change", func() {
		ctx, cancelJob := context.WithCancel(context.Background())
		u.cancel = cancelJob
		ch := make(chan error, 1)
		u.job = ch
		gtk_widget_set_sensitive(apply, 0)
		u.say("Checking the new setting…")
		go func() { ch <- u.Controls.Mode(ctx, mode) }()
	})
	u.show(cancel)
}

func (u *ui) siteRules(host string) {
	set, _, err := u.Controls.Settings()
	if err != nil {
		u.say(err.Error())
		return
	}
	col := box(1, 10, 24)
	scroll(u.page(), col)
	u.escape = u.list
	top := add(col, box(0, 6, 0))
	grow(top, text(host, "title"))
	u.button(top, "_Back", u.list)
	note(col, "Rules apply to every account on this site and its subdomains. A broader block still wins.")
	note(col, "Choose an agent for AgentSurf. Choose Ask me to review each sign-in. Other agents keep their existing rules.")
	pick := add(col, box(0, 6, 0))
	for _, agent := range []string{"codex", "claude"} {
		u.button(pick, agent, func() {
			u.editRule(host, proto.Rule{Agent: agent, Site: host, Through: "agentsurf", Use: rules.SignIn, Action: "ask"}, true)
		})
	}
	u.ruleList(col, set, host)
	u.show(0)
}
func (u *ui) ruleList(b ptr, set *rules.Set, host string) {
	top := add(b, box(0, 8, 0))
	grow(top, text("Site rules", "section"))
	u.button(top, "_New rule", func() { u.editRule(host, proto.Rule{Site: host, Use: rules.SignIn, Action: "ask"}, true) })
	count := 0
	for _, r := range set.Rules {
		if host != "" && r.Site != "*" && !site.Covers(r.Site, host) {
			continue
		}
		count++
		row := add(b, named(box(0, 10, 0), "row"))
		col := grow(row, box(1, 3, 0))
		agent := r.Agent
		if agent == "*" {
			agent = "All agents"
		}
		if r.Through != "" {
			agent += " through " + r.Through
		}
		add(col, text(agent+"   ·   "+r.Site, "strong"))
		action := map[string]string{"ask": "Ask me", "never": "Never", "allow": "Allow"}[r.Action]
		use := map[string]string{"sign_in": "Sign in", "code": "Authenticator code", "command": "Command", "*": "All uses"}[r.Use]
		note(col, use+"   ·   "+action)
		if r.Program != "" {
			note(col, plain(r.Program))
		}
		u.button(row, "Edit", func() { u.editRule(host, r, false) })
	}
	if count == 0 {
		note(b, "No matching rules. The default sign-in choice applies.")
	}
}
func (u *ui) editRule(host string, r proto.Rule, create bool) {
	existing := !create
	heading := "New rule"
	if existing {
		heading = "Edit rule"
	}
	b := u.form(heading)
	back := func() {
		if host != "" {
			u.siteRules(host)
		} else {
			u.settings()
		}
	}
	u.escape = back
	note(b, "Rules cover every login at the site and its subdomains. Use * for any agent or site.")
	agent := field(b, "Agent", r.Agent, false)
	address := field(b, "Site", r.Site, false)
	surface := field(b, "Through (blank for general rules)", r.Through, false)
	gtk_entry_set_placeholder_text(surface, "For example, agentsurf")
	uses := []string{"sign_in", "command", "code", "*"}
	add(b, text("Use", "caption"))
	use := combo(b, []string{"Sign in", "Command", "Authenticator code", "All uses"}, slices.Index(uses, r.Use))
	command := add(b, box(1, 6, 0))
	program := field(command, "Program path for commands", r.Program, false)
	if existing {
		for _, widget := range []ptr{agent, address, surface, use, program} {
			gtk_widget_set_sensitive(widget, 0)
		}
	}
	actions := []string{"ask", "allow", "never"}
	add(b, text("Decision", "caption"))
	action := combo(b, []string{"Ask me", "Allow", "Never"}, slices.Index(actions, r.Action))
	limit := func() {
		kind := uses[gtk_combo_box_get_active(use)]
		if kind == "code" {
			gtk_combo_box_set_active(action, 2)
			gtk_widget_set_sensitive(action, 0)
		} else {
			gtk_widget_set_sensitive(action, 1)
		}
		visible := int32(0)
		if kind == "command" {
			visible = 1
		}
		gtk_widget_set_visible(command, visible)
	}
	u.on(use, "changed", limit)
	save := func(remove bool) {
		if !remove {
			r.Agent = strings.TrimSpace(gtk_entry_get_text(agent))
			r.Site = strings.TrimSpace(gtk_entry_get_text(address))
			r.Through = strings.TrimSpace(gtk_entry_get_text(surface))
			r.Use = uses[gtk_combo_box_get_active(use)]
			r.Program = ""
			if r.Use == "command" {
				r.Program = gtk_entry_get_text(program)
			}
			r.Action = actions[gtk_combo_box_get_active(action)]
		}
		if err := u.Controls.Change(r, remove); err != nil {
			u.say(err.Error())
			return
		}
		back()
	}
	bar := add(b, box(0, 6, 0))
	named(u.button(bar, "_Save", func() { save(false) }), "primary")
	u.button(bar, "Cancel", back)
	if existing {
		u.button(bar, "Remove", func() { save(true) })
	}
	u.show(agent)
	limit()
}
