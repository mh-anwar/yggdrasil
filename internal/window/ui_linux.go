//go:build amd64 || arm64

package window

import (
	"context"
	_ "embed"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/ebitengine/purego"
	"github.com/mh-anwar/yggdrasil/icon"
	"github.com/mh-anwar/yggdrasil/internal/vault/kdbx"
)

//go:embed style.css
var css string

type ui struct {
	*Window
	review                          ptr
	brand                           ptr
	approveAfter                    time.Time
	cancel                          context.CancelFunc
	job                             chan error
	win, root, notice, clip, dialog ptr
	signal                          ptr
	actions                         map[ptr]func()
	next                            ptr
	last, clearAt                   time.Time
	path, query, selected           string
	unlocked, agents, undo, narrow  bool
	rows                            []kdbx.Login
	escape, refresh, search         func()
}

func (w *Window) Show() bool {
	w.once.Do(func() { w.requests = make(chan chan bool); go w.run() })
	reply := make(chan bool, 1)
	select {
	case w.requests <- reply:
		return <-reply
	case <-time.After(4 * time.Second):
		return false
	}
}
func (w *Window) run() {
	runtime.LockOSThread()
	first := <-w.requests
	if !bind() {
		first <- false
		for r := range w.requests {
			r <- false
		}
		return
	}
	u := &ui{Window: w}
	u.clip = gtk_clipboard_get(gdk_atom_intern("CLIPBOARD", 0))
	var icons ptr
	var pin runtime.Pinner
	for _, size := range icon.Sizes {
		png := icon.PNG(size)
		pin.Pin(&png[0])
		if p := gdk_pixbuf_new_from_stream(g_memory_input_stream_new_from_data(&png[0], int64(len(png)), 0), 0, 0); p != 0 {
			icons = g_list_append(icons, p)
		}
	}
	pin.Unpin()
	gtk_window_set_default_icon_list(icons)
	provider := gtk_css_provider_new()
	gtk_css_provider_load_from_data(provider, css, -1, 0)
	gtk_style_context_add_provider_for_screen(gdk_screen_get_default(), provider, 600)
	u.signal = purego.NewCallback(func(_ ptr, id ptr) ptr {
		if f := u.actions[id]; f != nil {
			u.last = time.Now()
			f()
		}
		return 0
	})
	event := purego.NewCallback(func(_, e, _ ptr) ptr {
		u.last = time.Now()
		var key, state uint32
		if gdk_event_get_keyval(e, &key) == 0 {
			return 0
		}
		gdk_event_get_state(e, &state)
		if key == 0xff1b && u.escape != nil {
			u.escape()
			return 1
		}
		if state&4 != 0 && key == 'w' {
			gtk_widget_destroy(u.win)
			return 1
		}
		if state&4 != 0 && key == 'l' {
			u.lock()
			return 1
		}
		if state&4 != 0 && u.unlocked {
			switch key {
			case 'f':
				if u.search != nil {
					u.search()
					return 1
				}
			case 'n':
				if u.search != nil {
					u.edit(kdbx.Login{})
					return 1
				}
			}
		}
		return 0
	})
	closed := purego.NewCallback(func(_, _ ptr) ptr {
		u.reset()
		u.win = 0
		u.root = 0
		u.actions = nil
		w.CloseView()
		return 0
	})
	focus := purego.NewCallback(func(_, _, _ ptr) ptr {
		u.approveAfter = time.Now().Add(time.Second)
		gtk_window_set_urgency_hint(u.win, 0)
		return 0
	})
	show := func() {
		if u.win == 0 {
			w.Visible.Store(true)
			u.win = gtk_window_new(0)
			gtk_window_set_title(u.win, "Yggdrasil Passwords")
			gtk_window_set_default_size(u.win, 960, 664)
			for _, s := range []string{"key-press-event", "button-press-event"} {
				g_signal_connect_data(u.win, s, event, 0, 0, 0)
			}
			g_signal_connect_data(u.win, "focus-in-event", focus, 0, 0, 0)
			g_signal_connect_data(u.win, "destroy", closed, 0, 0, 0)
			u.start(false)
		}
		u.approveAfter = time.Now().Add(time.Second)
		gtk_window_present(u.win)
	}
	g_timeout_add(200, purego.NewCallback(func(_ ptr) int32 {
		select {
		case r := <-w.requests:
			show()
			r <- true
		default:
		}
		if u.win != 0 {

			visible := int32(1)
			if gtk_widget_get_allocated_width(u.win) < 575 {
				visible = 0
			}
			gtk_widget_set_visible(u.brand, visible)
			u.updateRequests()
			if u.job != nil {
				select {
				case err := <-u.job:
					u.settings()
					if err != nil {
						u.say(err.Error())
					}
				default:
				}
			}
			if !u.clearAt.IsZero() && time.Now().After(u.clearAt) {
				u.clear()
				if u.unlocked {
					u.say("Copy expired.")
				}
			}
			if u.agents && u.File.Agents() == nil {
				u.agents = false
				if u.unlocked {
					u.say("Agent access has ended.")
					if u.search != nil {
						u.list()
					}
				} else {
					u.start(false)
				}
			}
			if w.Idle(u.last) {
				u.hide()
			} else if u.refresh != nil {
				u.refresh()
			}
		}
		return 1
	}), 0)
	show()
	first <- true
	gtk_main()
}

func (u *ui) clear() {
	if !u.clearAt.IsZero() {
		gtk_clipboard_clear(u.clip)
		u.clearAt = time.Time{}
	}
}
func (u *ui) reset() {
	u.endPage()
	u.clear()
	u.rows = nil
	u.agents = false
	u.undo = false
	u.unlocked = false
	u.query = ""
	u.selected = ""
	u.escape = nil
	u.search = nil
	u.refresh = nil
}
func (u *ui) lock() {
	u.File.Lock()
	u.hide()
}
func (u *ui) hide() {
	if u.dialog != 0 {
		gtk_native_dialog_destroy(u.dialog)
		u.dialog = 0
	}
	u.reset()
	u.start(false)
}
func (u *ui) copy(s string) {
	gtk_clipboard_set_text(u.clip, s, -1)
	u.clearAt = time.Now().Add(30 * time.Second)
	u.say("Copied. Clears in 30 seconds.")
}
func (u *ui) on(p ptr, s string, f func()) {
	u.next++
	u.actions[u.next] = f
	g_signal_connect_data(p, s, u.signal, u.next, 0, 0)
}
func named(p ptr, s string) ptr { gtk_widget_set_name(p, s); return p }
func box(axis, gap, pad int32) ptr {
	b := gtk_box_new(axis, gap)
	gtk_container_set_border_width(b, uint32(pad))
	return b
}
func add(b, p ptr) ptr  { gtk_box_pack_start(b, p, 0, 1, 0); return p }
func grow(b, p ptr) ptr { gtk_box_pack_start(b, p, 1, 1, 0); return p }
func text(s, style string) ptr {
	p := named(gtk_label_new(s), style)
	gtk_label_set_xalign(p, 0)
	gtk_label_set_ellipsize(p, 3)
	return p
}
func note(b ptr, s string) {
	p := add(b, text(s, "muted"))
	gtk_label_set_ellipsize(p, 0)
	gtk_label_set_line_wrap(p, 1)
	gtk_label_set_line_wrap_mode(p, 2)
	gtk_label_set_max_width_chars(p, 55)
}
func scroll(b, p ptr) {
	sw := grow(b, gtk_scrolled_window_new(0, 0))
	gtk_scrolled_window_set_policy(sw, 2, 1)
	gtk_container_add(sw, p)
}
func (u *ui) button(b ptr, label string, f func()) ptr {
	p := add(b, gtk_button_new_with_mnemonic(label))
	u.on(p, "clicked", f)
	return p
}
func field(b ptr, label, value string, hidden bool) ptr {
	if label != "" {
		add(b, text(label, "caption"))
	}
	e := add(b, gtk_entry_new())
	if hidden {
		gtk_entry_set_visibility(e, 0)
		gtk_entry_set_input_hints(e, 1<<1|1<<10)
	}
	gtk_entry_set_text(e, value)
	return e
}
func (u *ui) endPage() {
	if u.cancel != nil {
		u.cancel()
		u.cancel = nil
	}
	u.job = nil

	u.review = 0
}
func (u *ui) page() ptr {
	u.endPage()
	u.last = time.Now()
	u.refresh = nil
	u.search = nil
	u.escape = nil
	u.actions = map[ptr]func(){}
	if u.root != 0 {
		gtk_widget_destroy(u.root)
	}
	u.root = box(1, 0, 0)
	gtk_container_add(u.win, u.root)
	bar := add(u.root, named(box(0, 8, 0), "bar"))
	u.brand = grow(bar, text("Yggdrasil", "brand"))
	if u.unlocked {
		u.button(bar, "_Logins", u.list)
		u.button(bar, "_History", u.history)
	}
	u.review = u.button(bar, "_Requests", u.requestsPage)
	u.button(bar, "_Access", u.settings)
	if u.unlocked || u.File.Agents() != nil {
		u.button(bar, "Loc_k now", u.lock)
	}
	body := grow(u.root, box(0, 0, 0))
	u.notice = add(u.root, text("", "notice"))
	if u.unlocked || u.File.Agents() != nil {
		label := filepath.Base(u.path)
		if !u.unlocked {
			label = "Window locked"
		}
		if stopped, err := u.Controls.Agents("status"); err == nil && stopped {
			u.say(label + "   ·   All agents stopped")
		} else {
			u.say(label + "   ·   File access for agents " + u.File.Agents().Label())
		}
	}
	return body
}
func (u *ui) say(s string) {
	gtk_label_set_text(u.notice, s)
	gtk_label_set_ellipsize(u.notice, 0)
	gtk_label_set_line_wrap(u.notice, 1)
}
func (u *ui) show(focus ptr) {
	gtk_widget_show_all(u.win)
	if focus != 0 {
		gtk_widget_grab_focus(focus)
	}
}
func (u *ui) form(title string) ptr {
	b := box(1, 9, 24)
	scroll(u.page(), b)
	gtk_widget_set_halign(b, 3)
	gtk_widget_set_valign(b, 3)
	gtk_widget_set_size_request(b, 408, -1)
	add(b, text(title, "title"))
	return b
}
func (u *ui) choose(entry ptr) {
	dialog := gtk_file_chooser_native_new("Choose a file", u.win, 0, "Choose", "Cancel")
	u.dialog = dialog
	result := gtk_native_dialog_run(dialog)
	if u.dialog == 0 {
		return
	}
	if result == -3 {
		p := gtk_file_chooser_get_filename(dialog)
		if p != 0 {
			gtk_entry_set_text(entry, g_strstr_len(p, -1, ""))
			g_free(p)
		}
	}
	gtk_native_dialog_destroy(dialog)
	u.dialog = 0
}

func (u *ui) start(create bool) {
	if !create && remembered().welcome(u.path) && u.File.Agents() == nil {
		b := u.form("Welcome to Yggdrasil")
		note(b, "Keep your passwords in an encrypted file and choose when an agent can sign in for you.")
		first := named(u.button(b, "_Create a password file", func() { u.fileForm(true) }), "primary")
		u.button(b, "_Open a KeePass file I have", func() { u.fileForm(false) })
		u.show(first)
		return
	}
	u.fileForm(create)
}
func (u *ui) fileForm(create bool) {
	title := "Unlock a KeePass file"
	if create {
		title = "Create a KeePass file"
	}
	pref := remembered()
	if u.path == "" {
		u.path = pref.Path
	}
	u.agents = u.File.Agents() != nil
	b := u.form(title)
	if !create && u.path == "" {
		note(b, "Browse to a password-only KeePass 4 file.")
	}
	if !create && u.agents && u.Controls.CanStopAgents() {
		if stopped, err := u.Controls.Agents("status"); err != nil || !stopped {
			row := add(b, named(box(0, 8, 0), "row"))
			grow(row, text("Agent access is on", "strong"))
			u.button(row, "_Stop all agents", func() {
				if _, err := u.Controls.Agents("stop"); err != nil {
					u.say(err.Error())
					return
				}
				u.start(false)
			})
			note(b, "Stopping cancels requests and deletes local AgentSurf profiles. The file stays unlocked in memory.")
		} else {
			note(b, "All agents are stopped. Unlock the window and open Access to allow them again.")
		}
	}
	path := u.path
	if create {
		home, _ := os.UserHomeDir()
		path = filepath.Join(home, "Passwords.kdbx")
	}
	add(b, text("Database file", "caption"))
	row := add(b, box(0, 6, 0))
	file := grow(row, gtk_entry_new())
	gtk_entry_set_text(file, path)
	gtk_entry_set_placeholder_text(file, "Choose a .kdbx file")
	if !create {
		u.button(row, "_Browse…", func() { u.choose(file) })
	}
	pass := field(b, "Master password", "", true)
	var confirm ptr
	if create {
		confirm = field(b, "Repeat master password", "", true)
		note(b, "Keep this password safe. It cannot be reset.")
	}
	add(b, text("Agents can use this file", "caption"))
	agents := add(b, gtk_combo_box_text_new())
	choices := []kdbx.Access{kdbx.Off, kdbx.TwelveHours, kdbx.UntilLock}
	for _, label := range []string{"Not at all", "For 12 hours", "Until I lock it"} {
		gtk_combo_box_text_append_text(agents, label)
	}
	selectMode := func() {
		gtk_combo_box_set_active(agents, 0)
		if !create && gtk_entry_get_text(file) == pref.Path {
			for i, choice := range choices {
				if choice == pref.Mode {
					gtk_combo_box_set_active(agents, int32(i))
				}
			}
		}
	}
	selectMode()
	u.on(file, "changed", selectMode)
	note(b, "The window locks after five idle minutes. Agent access can continue after you close it. Lock now ends both.")
	buttons := add(b, box(0, 8, 0))
	action, other := "_Unlock", "_Create a file…"
	if create {
		action, other = "_Create", "_Open existing…"
	}
	open := func() {
		p, key := gtk_entry_get_text(file), gtk_entry_get_text(pass)
		if create && !strings.HasSuffix(strings.ToLower(p), ".kdbx") {
			u.say("Choose a filename ending in .kdbx.")
			return
		}
		if create && (key == "" || key != gtk_entry_get_text(confirm)) {
			u.say("Enter the same password twice.")
			return
		}
		mode := choices[max(0, gtk_combo_box_get_active(agents))]
		if create {
			if _, err := os.Lstat(p); err == nil {
				u.say("That file already exists. Choose another filename.")
				return
			}
		}
		if err := u.File.Open(p, key, create, mode); err != nil {
			u.say(err.Error())
			gtk_entry_set_text(pass, "")
			return
		}
		u.path = p
		u.unlocked = true
		u.agents = mode != kdbx.Off
		u.list()
		if !(preference{p, mode}).save() {
			u.say("Opened. Could not remember the file and access choice.")
		}
	}
	named(u.button(buttons, action, open), "primary")
	u.button(buttons, other, func() { u.fileForm(!create) })
	if create {
		u.on(confirm, "activate", open)
		u.on(pass, "activate", func() { gtk_widget_grab_focus(confirm) })
	} else {
		u.on(pass, "activate", open)
	}
	if path == "" {
		u.show(file)
	} else {
		u.show(pass)
	}
}
