// Package remote finds the browser behind a connection and tells whether it
// was started so that other programs control it. Such a program can speak as
// our extension, so the browser must not answer questions for the user.
package remote

import (
	"path/filepath"
	"regexp"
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
