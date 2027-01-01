//go:build amd64 || arm64

package window

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/history"
	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/rules"
	"github.com/mh-anwar/yggdrasil/internal/site"
	"github.com/mh-anwar/yggdrasil/internal/vault/kdbx"
)

func (u *ui) list() {
	u.rows = u.File.List()
	u.narrow = gtk_widget_get_allocated_width(u.win) < 720
	body := u.page()
	side := named(box(1, 6, 0), "side")
	if u.narrow {
		grow(body, side)
	} else {
		add(body, side)
		gtk_widget_set_size_request(side, 292, -1)
	}
	label := add(side, box(0, 6, 0))
	grow(label, text("Search logins", "strong"))
	add(label, text("Ctrl+F", "muted"))
	search := field(side, "", u.query, false)
	gtk_entry_set_placeholder_text(search, "Name, username or website")
	u.search = func() { gtk_widget_grab_focus(search) }
	controls := add(side, box(0, 7, 0))
	named(u.button(controls, "Add logi_n", func() { u.edit(kdbx.Login{}) }), "primary")
	u.button(controls, "_Import…", u.importFile)
	if u.undo {
		u.button(controls, "_Undo", func() {
			if err := u.File.Undo(); err != nil {
				u.say(err.Error())
				return
			}
			u.undo = false
			u.list()
		})
	}
	count := add(side, text("", "muted"))
	var container, details ptr
	var update func()
	offset := 0
	u.on(search, "changed", func() { u.query = gtk_entry_get_text(search); u.selected = ""; offset = 0; update() })
	u.on(search, "activate", func() {
		for _, l := range u.rows {
			if l.ID == u.selected {
				u.single(l)
				return
			}
		}
	})
	fixed := u.next
	var tick func()
	update = func() {
		for id := range u.actions {
			if id > fixed {
				delete(u.actions, id)
			}
		}
		if container != 0 {
			gtk_widget_destroy(container)
		}
		if details != 0 && !u.narrow {
			gtk_widget_destroy(details)
		}
		container = grow(side, box(1, 5, 0))
		rows := box(1, 2, 0)
		scroll(container, rows)
		var found []kdbx.Login
		q := strings.ToLower(strings.TrimSpace(u.query))
		for _, l := range u.rows {
			if strings.Contains(strings.ToLower(l.Title+" "+l.Username+" "+l.URL), q) {
				found = append(found, l)
			}
		}
		summary := fmt.Sprintf("%d logins", len(found))
		if len(found) == 1 {
			summary = "1 login"
		}
		gtk_label_set_text(count, summary)
		var chosen kdbx.Login
		if len(found) > 0 {
			chosen = found[offset]
			for i, l := range found {
				if l.ID == u.selected {
					offset = i / 50 * 50
					chosen = l
					break
				}
			}
			u.selected = chosen.ID
		}
		for _, l := range found[offset:min(len(found), offset+50)] {
			p := add(rows, gtk_button_new())
			style := "item"
			if l.ID == chosen.ID {
				style = "selected"
			}
			named(p, style)
			col := box(1, 1, 0)
			gtk_container_add(p, col)
			add(col, text(title(l), "strong"))
			if host, err := site.HostOf(l.URL); err == nil && host != title(l) {
				add(col, text(host, "site"))
			}
			if l.Username != "" {
				add(col, text(l.Username, "muted"))
			}
			u.on(p, "clicked", func() {
				u.selected = l.ID
				if u.narrow {
					u.single(l)
				} else {
					update()
				}
			})
		}
		if len(found) > 50 {
			nav := add(container, box(0, 4, 0))
			if offset > 0 {
				u.button(nav, "Previous", func() { offset -= 50; u.selected = ""; update() })
			}
			if offset+50 < len(found) {
				u.button(nav, "Next", func() { offset += 50; u.selected = ""; update() })
			}
		}
		tick = nil
		if !u.narrow || len(found) == 0 {
			parent := body
			if u.narrow {
				parent = container
			}
			details = grow(parent, box(1, 0, 0))
			if len(found) == 0 {
				msg := "No matching logins. Try another name or website."
				if len(u.rows) == 0 {
					msg = "Add a login with the website’s sign-in address or import a file. Then select the login to set up AgentSurf."
				}
				empty := grow(details, box(1, 8, 22))
				gtk_widget_set_valign(empty, 3)
				note(empty, msg)
			} else {
				tick = u.detail(details, chosen)
			}
		}
		gtk_widget_show_all(u.win)
	}
	update()
	u.show(search)
	u.refresh = func() {
		if (gtk_widget_get_allocated_width(u.win) < 720) != u.narrow {
			u.list()
			return
		}
		if tick != nil {
			tick()
		}
	}
}
func title(l kdbx.Login) string {
	if l.Title != "" {
		return l.Title
	}
	if l.URL != "" {
		return l.URL
	}
	return "Untitled login"
}
func (u *ui) single(l kdbx.Login) {
	u.selected = l.ID
	u.refresh = u.detail(u.page(), l)
	u.escape = u.list
	u.show(0)
}
func (u *ui) detail(parent ptr, l kdbx.Login) func() {
	col := box(1, 5, 24)
	scroll(parent, col)
	bar := add(col, box(0, 6, 0))
	grow(bar, text(title(l), "title"))
	u.button(bar, "_Edit", func() { u.edit(l) })
	var hidePassword func()
	row := func(name, value string, copyFn func()) ptr {
		b := add(col, named(box(0, 10, 0), "row"))
		v := grow(b, box(1, 4, 0))
		add(v, text(name, "muted"))
		label := add(v, text(value, "value"))
		if name == "Password" && l.Password != "" {
			var show ptr
			var until time.Time
			hide := func() {
				until = time.Time{}
				gtk_label_set_text(label, value)
				gtk_label_set_ellipsize(label, 3)
				gtk_button_set_label(show, "_Show")
			}
			show = u.button(b, "_Show", func() {
				if !until.IsZero() {
					hide()
					return
				}
				until = time.Now().Round(0).Add(15 * time.Second)
				gtk_label_set_line_wrap_mode(label, 2)
				gtk_label_set_line_wrap(label, 1)
				gtk_label_set_ellipsize(label, 0)
				gtk_label_set_text(label, l.Password)
				gtk_button_set_label(show, "Hide")
			})
			hidePassword = func() {
				if !until.IsZero() {
					remaining := until.Sub(time.Now().Round(0))
					if remaining <= 0 || remaining > 15*time.Second || gtk_window_has_toplevel_focus(u.win) == 0 {
						hide()
					}
				}
			}
		}
		if copyFn != nil {
			u.button(b, "Copy", copyFn)
		}
		return label
	}
	row("Website", l.URL, func() { u.copy(l.URL) })
	row("Username", l.Username, func() { u.copy(l.Username) })
	if l.Password == "" {
		row("Password", "No password saved", nil)
	} else {
		row("Password", "••••••••••••", func() { u.copy(l.Password) })
	}
	var tick func()
	if l.OTP != "" {
		label := row("Authenticator", "", func() {
			if c, e := kdbx.Code(l.OTP); e == nil {
				defer c.Wipe()
				u.copy(string(c.Reveal()))
			}
		})
		var previous int64
		tick = func() {
			now := time.Now().Unix()
			if previous == now {
				return
			}
			previous = now
			c, e := kdbx.Code(l.OTP)
			if e != nil {
				gtk_label_set_text(label, "Check setup key")
				return
			}
			defer c.Wipe()
			period := int64(c.CodePeriod() / time.Second)
			gtk_label_set_text(label, fmt.Sprintf("%s    ·    %ds", c.Reveal(), period-now%period))
		}
		tick()
	}
	access := add(col, box(0, 8, 0))
	grow(access, text("Agent access", "section"))
	if host, e := site.HostOf(l.URL); e == nil {
		u.button(access, "Si_te rules", func() { u.siteRules(host) })
	}
	if stopped, err := u.Controls.Agents("status"); err != nil {
		note(col, "Cannot determine whether agents are stopped.")
	} else if stopped {
		note(col, "All agents are stopped. Open Access to allow requests again.")
	} else if !u.agents {
		note(col, "Off for this file. You can choose how long agents may use it.")
		u.button(col, "Give an agent access…", u.giveAccess)
	} else {
		set, err := rules.Load(paths.Rules())
		host, e := site.HostOf(l.URL)
		if err != nil || e != nil {
			note(col, "Cannot determine access. Check the website and site rules.")
		} else {
			note(col, "Browser rules cover every login on "+host+". Agent names are self-reported.")
			_, mode, _ := u.Controls.Settings()
			for _, a := range []string{"codex", "claude"} {
				line := add(col, named(box(0, 6, 0), "row"))
				grow(line, text(map[string]string{"codex": "Codex", "claude": "Claude Code"}[a], "strong"))
				decision := set.Decide(a, rules.SignIn, host)
				label := map[rules.Action]string{rules.Ask: "Ask before signing in", rules.Never: "Sign-in blocked", rules.Allow: "Sign-in allowed"}[decision]
				if mode == "check" && decision == rules.Ask && !set.AsksFor(a, host, "", rules.Way{}) {
					label = "Ask only when unsure"
				}
				values := add(line, box(1, 2, 0))
				add(values, text(label, "decision"))
				if l.OTP != "" && decision != rules.Never && set.Decide(a, rules.Code, host) == rules.Never {
					add(values, text("Code blocked", "muted"))
				}
			}
			if l.OTP != "" {
				note(col, "An approved sign-in can use the authenticator code unless a rule blocks it.")
			}
			if info, err := os.Stat(paths.AgentSurf()); err == nil && info.Size() == 64 {
				note(col, "AgentSurf is connected. Its own site rules can differ.")
			} else {
				u.invitation(col, host, true)
			}
		}
	}
	return func() {
		if hidePassword != nil {
			hidePassword()
		}
		if tick != nil {
			tick()
		}
	}
}
func (u *ui) invitation(b ptr, host string, advance bool) {
	siteName := "the current site"
	if host != "" {
		siteName = host
	}
	prompt := "Use AgentSurf with Yggdrasil to sign in to " + siteName + "."
	note(b, "Give your agent this message:")
	row := add(b, named(box(0, 6, 0), "row"))
	grow(row, text(prompt, "strong"))
	u.button(row, "_Copy", func() {
		u.copy(prompt)
		if advance {
			u.requestsPage()
		}
	})
}

func (u *ui) giveAccess() {
	b := u.form("Give an agent access")
	u.escape = u.list
	note(b, "This applies to every login in the file, under your site rules. Closing the window keeps access active. Lock now ends it.")
	choice := combo(b, []string{"Not at all", "For 12 hours", "Until I lock it"}, 0)
	pass := field(b, "Confirm master password to enable access", "", true)
	apply := func() {
		mode := []kdbx.Access{kdbx.Off, kdbx.TwelveHours, kdbx.UntilLock}[max(0, gtk_combo_box_get_active(choice))]
		if mode == kdbx.Off {
			u.list()
			return
		}
		u.File.Hide()
		if err := u.File.Open(u.path, gtk_entry_get_text(pass), false, mode); err != nil {
			u.reset()
			u.start(false)
			u.say(err.Error())
			return
		}
		u.undo = false
		u.agents = true
		u.rows = u.File.List()
		u.requestsPage()
		if !(preference{u.path, mode}).save() {
			u.say("Could not remember the access choice.")
		}
	}
	u.on(pass, "activate", apply)
	named(u.button(b, "_Continue", apply), "primary")
	u.button(b, "_Skip for now", u.list)
	u.show(choice)
}

func (u *ui) edit(l kdbx.Login) {
	heading := "Edit login"
	if l.ID == "" {
		heading = "Add login"
	}
	b := u.form(heading)
	u.escape = u.list
	name := field(b, "Name", l.Title, false)
	address := field(b, "Website", l.URL, false)
	user := field(b, "Username", l.Username, false)
	password := field(b, "Password", l.Password, true)
	controls := add(b, box(0, 6, 0))
	u.button(controls, "_Generate", func() { gtk_entry_set_text(password, rand.Text()) })
	show := add(controls, gtk_check_button_new_with_mnemonic("Sho_w password"))
	u.on(show, "toggled", func() { gtk_entry_set_visibility(password, gtk_toggle_button_get_active(show)) })
	setup := field(b, "Authenticator setup key or link (optional)", l.OTP, true)
	bar := add(b, box(0, 6, 0))
	save := func() {
		l.Title = gtk_entry_get_text(name)
		l.URL = gtk_entry_get_text(address)
		l.Username = gtk_entry_get_text(user)
		l.Password = gtk_entry_get_text(password)
		l.OTP = gtk_entry_get_text(setup)
		if strings.TrimSpace(l.Title) == "" {
			u.say("Enter a name for the login.")
			return
		}
		rows := []kdbx.Login{l}
		if err := u.File.Save(rows); err != nil {
			u.say(err.Error())
			return
		}
		u.undo = false
		u.selected = rows[0].ID
		u.query = ""
		if len(u.rows) == 0 {
			u.rows = u.File.List()
			if stopped, err := u.Controls.Agents("status"); err == nil && !stopped {
				if !u.agents {
					u.giveAccess()
					return
				}
				u.requestsPage()
				return
			}
		}
		u.list()
	}
	named(u.button(bar, "_Save", save), "primary")
	u.on(setup, "activate", save)
	u.button(bar, "Cancel", u.list)
	if l.ID != "" {
		u.button(bar, "_Delete", func() {
			if err := u.File.Delete(l.ID); err != nil {
				u.say(err.Error())
				return
			}
			u.undo = true
			u.list()
			u.say("Login deleted. Undo before the next save or lock.")
		})
	}
	u.show(name)
}
func (u *ui) importFile() {
	b := u.form("Import logins")
	u.escape = u.list
	note(b, "Use a KeePass file or a CSV from a browser, 1Password or Bitwarden.")
	file := field(b, "File", "", false)
	u.button(b, "_Browse…", func() { u.choose(file) })
	pass := field(b, "Master password for KeePass only", "", true)
	u.button(b, "_Preview", func() {
		path := gtk_entry_get_text(file)
		rows, err := kdbx.Preview(path, gtk_entry_get_text(pass))
		if err != nil {
			u.say(err.Error())
			return
		}
		csv := strings.HasSuffix(strings.ToLower(path), ".csv")
		u.preview(rows, csv, 0)
	})
	u.show(file)
}

func (u *ui) preview(rows []kdbx.Login, csv bool, offset int) {
	heading := fmt.Sprintf("Import %d logins?", len(rows))
	if len(rows) == 1 {
		heading = "Import 1 login?"
	}
	b := u.form(heading)
	u.escape = u.list
	note(b, "Adds new entries, including duplicates.")
	note(b, "Copies names, websites, usernames, passwords and authenticator keys.")
	if csv {
		note(b, "Delete the unencrypted CSV after importing.")
	}
	end := min(offset+8, len(rows))
	for _, l := range rows[offset:end] {
		add(b, text(title(l)+"    "+l.Username, "value"))
	}
	if len(rows) > 8 {
		nav := add(b, box(0, 6, 0))
		if offset > 0 {
			u.button(nav, "Previous", func() { u.preview(rows, csv, offset-8) })
		}
		grow(nav, text(fmt.Sprintf("%d–%d of %d", offset+1, end, len(rows)), "muted"))
		if end < len(rows) {
			u.button(nav, "Next", func() { u.preview(rows, csv, end) })
		}
	}
	bar := add(b, box(0, 6, 0))
	named(u.button(bar, "_Import", func() {
		if err := u.File.Save(rows); err != nil {
			u.say(err.Error())
			return
		}
		u.undo = false
		u.query = ""
		u.list()
		if csv {
			u.say("Imported. Delete the unencrypted CSV now.")
		} else {
			u.say("Logins imported.")
		}
	}), "primary")
	u.button(bar, "Cancel", u.list)
	u.show(0)
}
func (u *ui) history() {
	b := box(1, 8, 24)
	scroll(u.page(), b)
	u.escape = u.list
	add(b, text("Recent activity", "title"))
	note(b, "The last 100 requests across all password managers.")
	var lines []string
	err := history.Read(func(line []byte) bool {
		var e history.Entry
		if json.Unmarshal(line, &e) == nil {
			lines = append(lines, strings.Join([]string{e.Time, e.Agent, e.Use, e.Site, e.Outcome}, "    "))
		}
		return true
	})
	if err != nil {
		note(b, "Could not read history.")
	} else if len(lines) == 0 {
		note(b, "No activity yet.")
	}
	for i := len(lines) - 1; i >= max(0, len(lines)-100); i-- {
		add(b, text(lines[i], "row"))
	}
	u.show(0)
}
