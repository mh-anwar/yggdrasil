//go:build amd64 || arm64

package window

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/site"
)

// Don't let a field supplied by a program fake a new line or reverse a label.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
}
func (u *ui) back() {
	if u.unlocked {
		u.list()
	} else {
		u.start(false)
	}
}
func (u *ui) updateRequests() {
	if u.review == 0 {
		return
	}
	qs := u.Controls.Pending()
	label := "_Requests"
	if len(qs) > 0 {
		label += fmt.Sprintf(" (%d)", len(qs))
	}
	if u.Alert.Swap(false) && gtk_window_has_toplevel_focus(u.win) == 0 {
		gtk_window_set_urgency_hint(u.win, 1)
	}
	gtk_button_set_label(u.review, label)
}
func (u *ui) requestsPage() {
	if _, _, err := u.Controls.Settings(); err != nil {
		u.say(err.Error())
		return
	}
	b := box(1, 10, 24)
	scroll(u.page(), b)
	u.escape = u.back
	top := add(b, box(0, 6, 0))
	grow(top, text("Requests", "title"))
	u.button(top, "_Back", u.back)
	empty := add(b, box(1, 0, 0))
	host := ""
	if u.unlocked {
		for _, l := range u.rows {
			if l.ID == u.selected {
				host, _ = site.HostOf(l.URL)
				break
			}
		}
	}
	u.invitation(empty, host, false)
	note(empty, "Waiting for a request. Choose Connect only if you just asked AgentSurf to sign in. Check the site and agent before approving.")
	// Append new rows at the bottom. A closed row stays disabled until
	// we leave this page, so the buttons below it never slide up.
	rows := map[string]func(bool){}
	u.approveAfter = time.Now().Add(time.Second)
	u.refresh = func() {
		qs := u.Controls.Pending()
		live := map[string]bool{}
		for _, q := range qs {
			live[q.ID] = true
			if rows[q.ID] == nil {
				if len(rows) >= 64 {
					last := u.last
					u.requestsPage()
					u.last = last
					return
				}
				rows[q.ID] = u.requestRow(b, q)
				u.approveAfter = time.Now().Add(time.Second)
			}
		}
		if len(rows) > 0 {
			gtk_widget_set_visible(empty, 0)
		}
		for id, update := range rows {
			update(live[id])
		}
	}
	u.show(0)
	u.refresh()
}
func (u *ui) requestRow(parent ptr, q proto.Approval) func(bool) {
	b := add(parent, box(1, 8, 0))
	var grants []ptr
	who := plain(q.Agent)
	if q.Through != "" {
		who += " through " + plain(q.Through)
	}
	heading := who + " wants to sign in to " + q.Site
	if q.Use == "action" {
		heading = who + " requests an action on " + plain(q.Site)
	}
	if q.Use == "command" {
		heading = who + " wants to use a key for " + q.Site
	}
	if q.Use == "connect" {
		heading = "Connect AgentSurf?"
	}
	line := add(b, named(box(0, 8, 0), "row"))
	title := grow(line, text(heading, "strong"))
	gtk_label_set_ellipsize(title, 0)
	gtk_label_set_line_wrap(title, 1)
	gtk_label_set_line_wrap_mode(title, 2)
	countdown := add(line, text("", "muted"))
	if q.Use == "phone" {
		note(b, "Waiting for your answer in Tether")
	} else if q.Use == "connect" {
		note(b, "Only connect if you just started AgentSurf. This installation receives passwords and codes to fill forms and follows your browser sign-in setting for all agents.")
	} else if q.Use == "action" {
		note(b, "Check the description supplied by the page. This decision applies only once.")
		detail := add(b, text(plain(q.Detail), "value"))
		gtk_label_set_ellipsize(detail, 0)
		gtk_label_set_line_wrap(detail, 1)
		gtk_label_set_line_wrap_mode(detail, 2)
		gtk_label_set_max_width_chars(detail, 64)
	} else if q.Through != "" {
		note(b, plain(q.Through)+" receives the password and code. Only allow a program you trust like a browser.")
	}
	if q.Use == "command" {
		note(b, "The agent chose this program. It can read the requested values.")
		note(b, plain(q.Program))
		for _, k := range q.Keys {
			note(b, plain(k.Field)+" as "+plain(k.Variable))
		}
		if q.Inline || q.Replaceable {
			note(b, "This program can run supplied code or be replaced. Permanent approval is unavailable.")
		}
	}
	if q.Note != "" {
		note(b, plain(q.Note))
	}
	var accounts ptr
	if len(q.Accounts) > 0 {
		options := []string{}
		if len(q.Accounts) > 1 {
			options = append(options, "Choose an account")
		}
		for _, a := range q.Accounts {
			name := plain(a.Account)
			if a.Name != "" {
				name += "   " + plain(a.Name)
			}
			provider, _, _ := strings.Cut(a.ID, ":")
			options = append(options, strings.TrimSpace(name)+"   ·   "+plain(provider))
		}
		accounts = combo(b, options, 0)
	}
	buttons := add(b, box(0, 7, 0))
	answer := func(label, decision string) {
		grant := decision == "connect" || strings.HasPrefix(decision, "allow")
		button := u.button(buttons, label, func() {
			if grant && (time.Now().Before(u.approveAfter) || gtk_window_has_toplevel_focus(u.win) == 0) {
				return
			}
			m := proto.Answer{Decision: decision}
			if q.Use != "action" && strings.HasPrefix(decision, "allow") {
				i := int(gtk_combo_box_get_active(accounts))
				if len(q.Accounts) > 1 {
					i--
				}
				if i < 0 || i >= len(q.Accounts) {
					u.say("Choose an account first.")
					return
				}
				m.AccountID = q.Accounts[i].ID
			}
			err := u.Controls.Answer(q.ID, m)
			u.refresh()
			if err != nil {
				u.say(err.Error())
			}
		})
		named(button, "answer")
		if grant {
			grants = append(grants, button)
		}
	}
	switch q.Use {
	case "phone":
		answer("Cancel", "refuse")
	case "action":
		answer("Refuse", "refuse")
		answer("Allow once", "allow_once")
	case "connect":
		answer("Not now", "refuse")
		answer("Connect", "connect")
	default:
		answer("Not now", "refuse")
		answer("Allow once", "allow_once")
		if q.Always {
			answer("Always allow", "allow_always")
		}
		answer("Never", "never")
	}
	gtk_widget_show_all(b)
	return func(live bool) {
		left := (q.ExpiresAt - time.Now().UnixMilli() + 999) / 1000
		if !live || left <= 0 {
			gtk_widget_set_sensitive(b, 0)
			gtk_label_set_text(countdown, "Closed")
			return
		}
		gtk_label_set_text(countdown, fmt.Sprintf("%ds left", left))
		ready := int32(0)
		if !time.Now().Before(u.approveAfter) && gtk_window_has_toplevel_focus(u.win) != 0 {
			ready = 1
		}
		for _, button := range grants {
			gtk_widget_set_sensitive(button, ready)
		}
	}
}
