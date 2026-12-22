// Package remote finds the browser behind a connection and tells whether it
// was started so that other programs control it. Such a program can speak as
// our extension, so the browser must not answer questions for the user.
package remote

import (
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

type process struct {
	parent int
	exe    string // empty if it cannot be read
	args   []string
	env    []string // Linux only
}

// MayAnswer goes from the process pid, the native host, up through its parents
// to the browser that started it. It reports false if that is under remote
// control, and also if no browser is found or it cannot be read.
func MayAnswer(pid int) bool { return judge(pid, read) }

func judge(pid int, read func(int) (process, error)) bool {
	found := false
	// A browser can be its own parent, as Firefox on Windows, so go on after
	// the first one.
	for range 40 {
		if pid <= 1 {
			break
		}
		p, err := read(pid)
		if err != nil {
			break
		}
		if isBrowser(p) {
			if len(p.args) == 0 || controlled(p) {
				return false
			}
			found = true
		}
		pid = p.parent
	}
	return found
}

// The browsers that ygg install knows, and close relatives, by the names their
// programs have on any system.
var browsers = regexp.MustCompile(`^\.?(firefox|librewolf|waterfox|floorp|zen|chrome|chromium|google[- ]chrome|msedge|microsoft[- ]edge|brave|vivaldi|opera)([-_. ].*)?$`)

func isBrowser(p process) bool {
	exe := strings.TrimSuffix(p.exe, " (deleted)") // Linux, after an update
	if exe == "" && len(p.args) > 0 {
		exe, _, _ = strings.Cut(p.args[0], " -")
	}
	return browsers.MatchString(strings.ToLower(filepath.Base(exe)))
}

var switches = map[string]bool{
	// Chromium. The debugger ones let other extensions into ours.
	"enable-automation": true, "headless": true, "test-type": true, "remote-allow-origins": true,
	"silent-debugger-extension-api": true, "extensions-on-chrome-urls": true, "extensions-on-extension-urls": true,
	// Firefox.
	"marionette": true, "start-debugger-server": true, "remote-allow-hosts": true, "remote-allow-system-access": true,
	"juggler": true, "juggler-pipe": true, "foxdriver": true, // Playwright and Puppeteer builds
	"jsdebugger": true, "wait-for-jsdebugger": true, "screenshot": true,
}

func controlled(p process) bool {
	// Chromium on Linux rewrites its own command line, sooner or later, to one
	// text with spaces in it. So every word counts, wherever it stands.
	for _, a := range strings.Fields(strings.Join(p.args, " ")) {
		name, ok := strings.CutPrefix(a, "-")
		if !ok {
			if name, ok = strings.CutPrefix(a, "/"); !ok { // on Windows
				continue
			}
		}
		name, _, _ = strings.Cut(strings.ToLower(strings.TrimPrefix(name, "-")), "=")
		if switches[name] || strings.HasPrefix(name, "remote-debugging") {
			return true
		}
	}
	for _, kv := range p.env {
		if name, v, _ := strings.Cut(kv, "="); v != "" && (name == "MOZ_MARIONETTE" || name == "MOZ_HEADLESS") {
			return true
		}
	}
	return false
}

// Programs that may stand between ygg and the window it was typed in.
var shells = regexp.MustCompile(`^(sh|bash|rbash|dash|ash|zsh|ksh|mksh|fish|nu|elvish|xonsh|csh|tcsh)$`)

// Terminal windows, and the login on a text console. tmux and screen are not
// among them: whoever can start one can type into it. Nor are the terminals
// inside editors, which their agents use as well.
var windowNames = regexp.MustCompile(`^(gnome-terminal-(server)?|kgx|gnome-console|ptyxis(-agent)?|konsole|yakuake|xterm|uxterm|lxterm|u?rxvt[a-z-]*|st|alacritty|kitty|foot|footclient|wezterm-gui|ghostty|tilix|xfce4-terminal|mate-terminal(-server)?|lxterminal|qterminal|deepin-terminal|terminology|contour|rio|blackbox(-terminal)?|cosmic-term|login)$`)

var faraway = regexp.MustCompile(`^sshd(-session)?$`)

// Agents, by the names of their programs or the folders these are in.
var agents = regexp.MustCompile(`(^|/)(claude|codex|gemini|aider|goose|opencode|cursor|cursor-agent|windsurf|t3code|t3)([-./]|$)`)

// ByHand reports whether the ygg with this pid was started in a terminal
// window, with nothing but shells in between and no agent above. An agent that
// makes a terminal of its own is refused. ssh counts only if far is true. It
// is read on Linux only; elsewhere the check of ygg itself has to do, that
// there is a terminal at all.
func ByHand(pid int, far bool) bool { return runtime.GOOS != "linux" || byHand(pid, far, read) }

func byHand(pid int, far bool, read func(int) (process, error)) bool {
	p, err := read(pid)
	if err != nil {
		return false
	}
	found := false
	for range 40 {
		if pid = p.parent; pid <= 1 {
			break
		}
		if p, err = read(pid); err != nil {
			return false
		}
		arg := ""
		if len(p.args) > 0 {
			arg = strings.ToLower(p.args[0])
		}
		if agents.MatchString(strings.ToLower(p.exe)) || agents.MatchString(arg) {
			return false
		}
		if found {
			continue // above the window only agents matter
		}
		// Of a program of another user, such as sshd, only the arguments show.
		name := strings.TrimSuffix(p.exe, " (deleted)")
		if name == "" {
			name, _, _ = strings.Cut(strings.TrimPrefix(arg, "-"), " ")
			name = strings.TrimSuffix(name, ":")
		}
		switch name = strings.ToLower(filepath.Base(name)); {
		case windowNames.MatchString(name), far && faraway.MatchString(name):
			found = true
		case !shells.MatchString(name):
			return false
		}
	}
	return found
}
