package remote

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestJudge(t *testing.T) {
	host := process{parent: 20, args: []string{"/home/mo/bin/ygg", "chrome-extension://x/"}}
	shell := process{parent: 1, exe: "/usr/bin/zsh", args: []string{"zsh", "--headless"}} // not a browser's
	for args, want := range map[string]bool{
		"/usr/lib/firefox/firefox":                                     true,
		"/usr/lib/firefox/firefox https://x.test/?--marionette":        true,
		"/usr/lib/firefox/firefox --profile /tmp/headless":             true,
		"/usr/lib/firefox/firefox (deleted)":                           true,
		"/opt/google/chrome/chrome --profile-directory=Default":        true,
		"/Applications/Brave_Browser.app/Contents/MacOS/Brave_Browser": true,
		"/Applications/Chrome.app/Contents/MacOS/Google_Chrome":        true,
		"msedge.exe": true, "/nix/store/x/.firefox-wrapped": true, "/usr/bin/firefox-esr": true,
		"/usr/lib/firefox/firefox --marionette":                         false,
		"/usr/lib/firefox/firefox -marionette":                          false,
		"/opt/pw/firefox/firefox -no-remote -headless=no -juggler-pipe": false,
		"/usr/lib/firefox/firefox --remote-debugging-port":              false,
		"/usr/lib/firefox/firefox -start-debugger-server 6000":          false,
		"/usr/lib/firefox/firefox --HEADLESS":                           false,
		"/opt/google/chrome/chrome --remote-debugging-port=0":           false,
		"/opt/google/chrome/chrome --remote-debugging-pipe about:blank": false,
		"/opt/google/chrome/chrome --remote-debugging-address=0.0.0.0":  false,
		"/opt/google/chrome/chrome --enable-automation":                 false,
		"/opt/google/chrome/chrome --headless=new":                      false,
		"chrome.exe /remote-debugging-port=9222":                        false,
		"/usr/bin/python3 pretend.py":                                   false,
		"/usr/bin/firefoxy":                                             false,
	} {
		exe := strings.ReplaceAll(strings.Split(strings.Replace(args, " (deleted)", "#", 1), " ")[0], "_", " ")
		b := process{parent: 30, exe: strings.Replace(exe, "#", " (deleted)", 1), args: strings.Fields(args)}
		all := map[int]process{10: host, 20: b, 30: shell}
		// Started straight, through a wrapper, and without a readable path.
		wrapped := map[int]process{10: host, 20: {parent: 25, exe: "/usr/bin/dash", args: []string{"sh"}}, 25: b, 30: shell}
		for name, m := range map[string]map[int]process{"straight": all, "wrapped": wrapped} {
			if got := judge(10, reader(m)); got != want {
				t.Errorf("%s, %s: %v", args, name, got)
			}
		}
	}
	firefox := process{parent: 1, exe: "/usr/bin/firefox", args: []string{"firefox"}}
	for name, c := range map[string]struct {
		b    process
		want bool
	}{
		"one text":          {process{parent: 1, exe: "/opt/chrome", args: []string{"/opt/chrome --no-first-run --remote-debugging-port=0 about:blank"}}, false},
		"one harmless text": {process{parent: 1, args: []string{"/opt/chrome --no-first-run about:blank"}}, true},
		"environment":       {process{parent: 1, exe: "/usr/bin/firefox", args: []string{"firefox"}, env: []string{"A=b", "MOZ_MARIONETTE=1"}}, false},
		"empty variable":    {process{parent: 1, exe: "/usr/bin/firefox", args: []string{"firefox"}, env: []string{"MOZ_HEADLESS="}}, true},
		"no arguments":      {process{parent: 1, exe: "/usr/bin/firefox"}, false},
		"no path":           {process{parent: 1, args: []string{"/usr/lib/firefox/firefox"}}, true},
		"its own launcher":  {process{parent: 40, exe: "/usr/bin/firefox", args: []string{"firefox"}}, false},
		"parent of its own": {process{parent: 20, exe: "/usr/bin/firefox", args: []string{"firefox"}}, true},
	} {
		m := map[int]process{10: host, 20: c.b, 40: {parent: 1, exe: "firefox.exe", args: []string{"firefox.exe", "--marionette"}}}
		if got := judge(10, reader(m)); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	if judge(10, reader(map[int]process{10: host})) || judge(0, reader(nil)) || !judge(20, reader(map[int]process{20: firefox})) {
		t.Error("ends of the chain")
	}
}

func reader(m map[int]process) func(int) (process, error) {
	return func(pid int) (process, error) {
		if p, ok := m[pid]; ok {
			return p, nil
		}
		return process{}, errors.New("gone")
	}
}

func TestReadOurselves(t *testing.T) {
	p, err := read(os.Getpid())
	if err != nil || p.parent != os.Getppid() || len(p.args) != len(os.Args) || p.args[0] != os.Args[0] {
		t.Errorf("%+v %v", p, err)
	}
	if MayAnswer(os.Getpid()) {
		t.Error("a test is no browser")
	}
}

func TestByHand(t *testing.T) {
	p := func(exe string, args ...string) process { return process{exe: exe, args: args} }
	zsh, window, session := p("/usr/bin/zsh", "zsh"), p("/usr/libexec/gnome-terminal-server", "x"), p("/usr/lib/systemd/systemd", "systemd", "--user")
	sshd := p("", "sshd-session: mo@pts/3")
	for name, c := range map[string]struct {
		above     []process
		near, far bool
	}{
		"typed":                       {[]process{zsh, window, session}, true, true},
		"typed in a shell in a shell": {[]process{p("/usr/bin/dash", "sh"), zsh, window}, true, true},
		"opened by the notification":  {[]process{p("/usr/bin/xterm", "xterm"), session}, true, true},
		"text console":                {[]process{zsh, p("", "/bin/login -p --")}, true, true},
		"ssh":                         {[]process{zsh, sshd, p("", "sshd: mo [priv]")}, false, true},
		"no window":                   {[]process{zsh, session}, false, false},
		"nothing above":               {nil, false, false},
		"an agent":                    {[]process{zsh, p("/home/mo/.local/share/claude/versions/2.1.3", "/home/mo/.local/bin/claude"), zsh, window}, false, false},
		"an agent with node":          {[]process{zsh, p("/usr/bin/node", "node", "/usr/bin/codex"), window}, false, false},
		"an agent opened the window":  {[]process{zsh, p("/usr/bin/xterm", "xterm"), p("/opt/codex/bin/codex", "codex")}, false, false},
		"script":                      {[]process{zsh, p("/usr/bin/script", "script"), zsh, window}, false, false},
		"python":                      {[]process{p("/usr/bin/python3.12", "xterm"), window}, false, false},
		"tmux":                        {[]process{zsh, p("/usr/bin/tmux", "tmux: server"), session}, false, false},
		"an editor":                   {[]process{zsh, p("/usr/share/code/code", "code")}, false, false},
	} {
		all := map[int]process{100: {parent: 101}}
		for i, a := range c.above {
			a.parent = 102 + i
			if i == len(c.above)-1 {
				a.parent = 1
			}
			all[101+i] = a
		}
		if c.above == nil {
			all[100] = process{parent: 1}
		}
		if near, far := byHand(100, false, reader(all)), byHand(100, true, reader(all)); near != c.near || far != c.far {
			t.Errorf("%s: %v %v", name, near, far)
		}
	}
}
