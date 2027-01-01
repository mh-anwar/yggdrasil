//go:build amd64 || arm64

package window

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/mh-anwar/yggdrasil/internal/proto"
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
	gtk_button_set_label(u.review, label)
	if u.reviewing && ids(qs) != u.questionIDs {
		last := u.last
		u.requestsPage()
		u.last = last // incoming requests cannot keep an unattended editor open
	}
}
func ids(qs []proto.Approval) string {
	var s strings.Builder
	for _, q := range qs {
		s.WriteString(q.ID)
		s.WriteByte(0)
	}
	return s.String()
}
func (u *ui) requestsPage() {
	if _, _, err := u.Controls.Settings(); err != nil {
		u.say(err.Error())
		return
	}
	qs := u.Controls.Pending()
	b := box(1, 10, 24)
	scroll(u.page(), b)
	u.escape = u.back
	u.reviewing = true
	u.questionIDs = ids(qs)
	top := add(b, box(0, 6, 0))
	grow(top, text("Requests", "title"))
	u.button(top, "_Back", u.back)
	if len(qs) == 0 {
		note(b, "No requests are waiting. Start a sign-in in AgentSurf to connect it here.")
	}
	var ticks []func()
	for _, q := range qs {
		who := plain(q.Agent)
		if q.Through != "" {
			who += " through " + plain(q.Through)
		}
		heading := who + " wants to sign in to " + q.Site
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
		ticks = append(ticks, func() {
			left := max(0, (q.ExpiresAt-time.Now().UnixMilli()+999)/1000)
			gtk_label_set_text(countdown, fmt.Sprintf("%ds left", left))
		})
		if q.Use == "connect" {
			note(b, "Only connect if you just started AgentSurf. This installation receives passwords and codes to fill forms and follows your browser sign-in setting for all agents.")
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
			u.button(buttons, label, func() {
				m := proto.Answer{Decision: decision}
				if strings.HasPrefix(decision, "allow") {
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
				u.requestsPage()
				if err != nil {
					u.say(err.Error())
				}
			})
		}
		answer("Not now", "refuse")
		if q.Use == "connect" {
			answer("Connect", "connect")
		} else {
			answer("Allow once", "allow_once")
			if q.Always {
				answer("Always allow", "allow_always")
			}
			answer("Never", "never")
		}
	}
	u.refresh = func() {
		for _, f := range ticks {
			f()
		}
	}
	u.refresh()
	u.show(0)
}
