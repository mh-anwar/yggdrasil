package install

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mh-anwar/yggdrasil/icon"
)

func TestIDsAreTheContract(t *testing.T) {
	want, err := os.ReadFile("../../testdata/protocol/extension-ids.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(want, idsJSON) {
		t.Error("extension-ids.json differs from testdata/protocol: copy it")
	}
}

// fakeRegistry holds keys with their default value; no value is nil.
type fakeRegistry map[string]*string

func (r fakeRegistry) Exists(k string) (bool, error) { _, ok := r[k]; return ok, nil }
func (r fakeRegistry) Create(k string) error {
	if i := strings.LastIndex(k, `\`); i >= 0 {
		if _, ok := r[k[:i]]; !ok {
			return errors.New("no parent of " + k)
		}
	}
	if _, ok := r[k]; !ok {
		r[k] = nil
	}
	return nil
}
func (r fakeRegistry) Get(k string) (string, bool, error) {
	if v := r[k]; v != nil {
		return *v, true, nil
	}
	return "", false, nil
}
func (r fakeRegistry) Set(k, v string) error {
	if _, ok := r[k]; !ok {
		return errors.New("no key " + k)
	}
	r[k] = &v
	return nil
}
func (r fakeRegistry) hasChild(k string) bool {
	for other := range r {
		if strings.HasPrefix(other, k+`\`) {
			return true
		}
	}
	return false
}
func (r fakeRegistry) Delete(k string) error {
	if r.hasChild(k) {
		return errors.New("has subkeys: " + k)
	}
	delete(r, k)
	return nil
}
func (r fakeRegistry) Empty(k string) (bool, error) { return r[k] == nil && !r.hasChild(k), nil }

// computer is a System in a throwaway folder with fake agents.
type computer struct {
	*System
	t        *testing.T
	env      map[string]string
	reg      fakeRegistry
	calls    []string // command lines of the agents
	said     []string
	programs map[string]bool
	stopped  int
}

func newComputer(t *testing.T, system string) *computer {
	home := t.TempDir()
	c := &computer{t: t, env: map[string]string{}, programs: map[string]bool{}, reg: fakeRegistry{`Software`: nil, `Software\Google`: nil}}
	state := filepath.Join(home, ".local", "state", "yggdrasil")
	config := filepath.Join(home, ".config", "yggdrasil")
	switch system {
	case "darwin":
		state = filepath.Join(home, "Library", "Application Support", "Yggdrasil")
		config = state
	case "windows":
		c.env["LOCALAPPDATA"] = filepath.Join(home, "AppData", "Local")
		c.env["APPDATA"] = filepath.Join(home, "AppData", "Roaming")
		state = filepath.Join(c.env["LOCALAPPDATA"], "Yggdrasil")
		config = state
	}
	c.System = &System{
		OS: system, Home: home, Config: config, State: state, Program: "/opt/ygg/ygg", Registry: c.reg,
		Getenv: func(k string) string { return c.env[k] },
		LookPath: func(name string) (string, error) {
			if c.programs[name] {
				return "/fake/" + name, nil
			}
			return "", errors.New("not found")
		},
		Command: c.agent,
		Say:     func(s string) { c.said = append(c.said, s) },
		Stop:    func(context.Context) error { c.stopped++; return nil },
	}
	for _, d := range []string{".config", ".local/state", "Library/Application Support", "AppData/Local", "AppData/Roaming"} {
		os.MkdirAll(filepath.Join(home, filepath.FromSlash(d)), 0o755)
	}
	return c
}

// agent plays claude and codex, with their settings in the files the real ones
// use. The formats were taken from claude 2 and codex 0.177.
func (c *computer) agent(_ context.Context, env []string, exe string, args ...string) ([]byte, error) {
	name := filepath.Base(exe)
	c.calls = append(c.calls, name+" "+strings.Join(args, " "))
	variable, home, _ := strings.Cut(env[0], "=")
	if len(env) != 1 || variable != map[string]string{"claude": "CLAUDE_CONFIG_DIR", "codex": "CODEX_HOME"}[name] {
		c.t.Errorf("%s got %q", name, env)
	}
	verb := args[1]
	args = slices.DeleteFunc(slices.Clone(args[2:]), func(a string) bool { return a == "--scope" || a == "user" })
	var line []string
	vars := map[string]string{}
	if verb == "add" {
		i := slices.Index(args, "--")
		line = args[i+1:]
		for j := 1; j < i; j += 2 {
			if args[j] != "--env" {
				c.t.Errorf("%q", args)
			}
			k, v, _ := strings.Cut(args[j+1], "=")
			vars[k] = v
		}
	}
	if name == "claude" {
		path := filepath.Join(c.Home, ".claude.json")
		if home != "" {
			path = filepath.Join(home, ".claude.json")
		}
		all := map[string]any{}
		if b, err := os.ReadFile(path); err == nil {
			json.Unmarshal(b, &all)
		}
		servers, _ := all["mcpServers"].(map[string]any)
		if servers == nil {
			servers = map[string]any{}
		}
		_, exists := servers[args[0]]
		switch verb {
		case "add":
			if exists {
				return nil, errors.New("MCP server yggdrasil already exists in user config")
			}
			servers[args[0]] = map[string]any{"type": "stdio", "command": line[0], "args": line[1:], "env": vars}
		case "remove":
			if !exists {
				return nil, errors.New("no such server")
			}
			delete(servers, args[0])
		}
		all["mcpServers"] = servers
		b, _ := json.Marshal(all)
		return nil, os.WriteFile(path, b, 0o600)
	}
	path := filepath.Join(c.Home, ".codex", "config.toml")
	if home != "" {
		path = filepath.Join(home, "config.toml")
	}
	const header = "[mcp_servers.yggdrasil]\n"
	b, _ := os.ReadFile(path)
	before, mine, exists := strings.Cut(string(b), header)
	switch verb {
	case "list":
		if !exists {
			return []byte("[]"), nil
		}
		var command, argv string
		vars := "null"
		for _, l := range strings.Split(mine, "\n") {
			if v, ok := strings.CutPrefix(l, "command = "); ok {
				command = v
			}
			if v, ok := strings.CutPrefix(l, "args = "); ok {
				argv = v
			}
			if v, ok := strings.CutPrefix(l, "env = "); ok {
				vars = v
			}
		}
		return fmt.Appendf(nil, `[{"name":"yggdrasil","transport":{"type":"stdio","command":%s,"args":%s,"env":%s}}]`, command, argv, vars), nil
	case "add":
		argv, _ := json.Marshal(line[1:])
		tail := ""
		if len(vars) > 0 {
			b, _ := json.Marshal(vars) // the real one writes a table; the reading side sees the same
			tail = "env = " + string(b) + "\n"
		}
		os.MkdirAll(filepath.Dir(path), 0o755)
		return nil, os.WriteFile(path, fmt.Appendf(b, "%scommand = %q\nargs = %s\n%s", header, line[0], argv, tail), 0o600)
	}
	return nil, os.WriteFile(path, []byte(before), 0o600)
}

func (c *computer) install(o Options) error { return c.Install(context.Background(), o) }

func (c *computer) mustInstall(o Options) {
	c.t.Helper()
	if err := c.install(o); err != nil {
		c.t.Fatalf("%v\n%s", err, strings.Join(c.said, "\n"))
	}
}

// tree is every folder, file with its content, and registry key.
func (c *computer) tree() map[string]string {
	m := map[string]string{}
	filepath.WalkDir(c.Home, func(p string, d fs.DirEntry, err error) error {
		m[p] = "folder"
		if !d.IsDir() {
			b, _ := os.ReadFile(p)
			m[p] = "file " + string(b)
		}
		return nil
	})
	for k, v := range c.reg {
		m["HKCU "+k] = "key"
		if v != nil {
			m["HKCU "+k] = "value " + *v
		}
	}
	return m
}

func same(t *testing.T, what string, before, after map[string]string) {
	t.Helper()
	for _, k := range slices.Sorted(maps.Keys(before)) {
		if after[k] != before[k] {
			t.Errorf("%s: %s was %q, is %q", what, k, before[k], after[k])
		}
	}
	for _, k := range slices.Sorted(maps.Keys(after)) {
		if _, ok := before[k]; !ok {
			t.Errorf("%s: %s is new: %q", what, k, after[k])
		}
	}
}

// Every browser on every system, from section 8 of the architecture.
var manifests = map[string]map[string][]string{
	"linux": {
		"firefox":  {".mozilla/native-messaging-hosts"},
		"chrome":   {".config/google-chrome/NativeMessagingHosts"},
		"chromium": {".config/chromium/NativeMessagingHosts"},
		"edge":     {".config/microsoft-edge/NativeMessagingHosts"},
		"brave":    {".config/BraveSoftware/Brave-Browser/NativeMessagingHosts"},
	},
	"darwin": {
		"firefox":  {"Library/Application Support/Mozilla/NativeMessagingHosts"},
		"chrome":   {"Library/Application Support/Google/Chrome/NativeMessagingHosts"},
		"chromium": {"Library/Application Support/Chromium/NativeMessagingHosts"},
		"edge":     {"Library/Application Support/Microsoft Edge/NativeMessagingHosts"},
		"brave":    {"Library/Application Support/BraveSoftware/Brave-Browser/NativeMessagingHosts", "Library/Application Support/Google/Chrome/NativeMessagingHosts"},
	},
	"windows": {
		"firefox":  {"AppData/Local/Yggdrasil/firefox", `Software\Mozilla\NativeMessagingHosts\yggdrasil_host`},
		"chrome":   {"AppData/Local/Yggdrasil/chromium", `Software\Google\Chrome\NativeMessagingHosts\yggdrasil_host`},
		"chromium": {"AppData/Local/Yggdrasil/chromium", `Software\Chromium\NativeMessagingHosts\yggdrasil_host`},
		"edge":     {"AppData/Local/Yggdrasil/chromium", `Software\Microsoft\Edge\NativeMessagingHosts\yggdrasil_host`},
		"brave":    {"AppData/Local/Yggdrasil/chromium", `Software\Google\Chrome\NativeMessagingHosts\yggdrasil_host`},
	},
}

func TestEveryBrowserOnEverySystem(t *testing.T) {
	for system, browsers := range manifests {
		for browser, places := range browsers {
			t.Run(system+"/"+browser, func(t *testing.T) {
				c := newComputer(t, system)
				before := c.tree()
				c.mustInstall(Options{Browsers: []string{browser}, Agents: []string{}})
				count := 0
				for p, v := range c.tree() {
					if strings.HasSuffix(p, ManifestFile) && strings.HasPrefix(v, "file") {
						count++
					}
				}
				files := places
				if system == "windows" {
					files = places[:1]
					want := filepath.Join(c.Home, filepath.FromSlash(places[0]), ManifestFile)
					if v := c.reg[places[1]]; v == nil || *v != want {
						t.Errorf("registry %s holds %v, not %s", places[1], v, want)
					}
				}
				if count != len(files) {
					t.Errorf("%d manifests, want %d", count, len(files))
				}
				for _, dir := range files {
					b, err := os.ReadFile(filepath.Join(c.Home, filepath.FromSlash(dir), ManifestFile))
					if err != nil {
						t.Fatal(err)
					}
					want := `{"name":"yggdrasil_host","description":"Yggdrasil","path":"/opt/ygg/ygg","type":"stdio","allowed_origins":["chrome-extension://migkhmnfcekklbgbjejiagpjiafcpdbh/"]}`
					if browser == "firefox" {
						want = `{"name":"yggdrasil_host","description":"Yggdrasil","path":"/opt/ygg/ygg","type":"stdio","allowed_extensions":["agent-sign-in@yggdrasil"]}`
					}
					var got bytes.Buffer
					if json.Compact(&got, b); got.String() != want {
						t.Errorf("got %s", got.String())
					}
				}
				installed := c.tree()
				c.mustInstall(Options{Browsers: []string{browser}, Agents: []string{}})
				same(t, "second install", installed, c.tree())
				if err := c.Uninstall(context.Background(), false); err != nil {
					t.Fatal(err)
				}
				same(t, "uninstall", before, c.tree())
			})
		}
	}
}

func TestEverythingAtOnce(t *testing.T) {
	for system := range manifests {
		t.Run(system, func(t *testing.T) {
			c := newComputer(t, system)
			c.programs = map[string]bool{"claude": true, "codex": true}
			os.WriteFile(filepath.Join(c.Home, ".claude.json"), []byte(`{"mcpServers":{"other":{"command":"x"}},"theme":"dark"}`), 0o600)
			for _, b := range Browsers {
				os.MkdirAll(c.place(b).profiles[0], 0o755)
			}
			before := c.tree()
			c.mustInstall(Options{Browsers: []string{}, Agents: []string{}, DryRun: true})
			c.mustInstall(Options{DryRun: true})
			same(t, "dry run", before, c.tree())

			c.mustInstall(Options{})
			installed := c.tree()
			names, troubles, err := c.Installed()
			if len(names) != len(Browsers)+2 || len(troubles) != 1 || err != nil { // there is no /opt/ygg/ygg
				t.Error(names, troubles, err)
			}
			toml, _ := os.ReadFile(filepath.Join(c.Home, ".codex", "config.toml"))
			if want := "[mcp_servers.yggdrasil]\ntool_timeout_sec = 300\ncommand = \"/opt/ygg/ygg\"\nargs = [\"mcp\",\"--agent\",\"codex\"]\n"; string(toml) != want {
				t.Errorf("%s", toml)
			}
			for _, want := range []string{
				"claude mcp add --scope user yggdrasil -- /opt/ygg/ygg mcp --agent claude",
				"codex mcp add yggdrasil -- /opt/ygg/ygg mcp --agent codex",
			} {
				if n := len(slices.DeleteFunc(slices.Clone(c.calls), func(s string) bool { return s != want })); n != 1 {
					t.Errorf("%q ran %d times", want, n)
				}
			}
			c.calls = nil
			c.mustInstall(Options{})
			same(t, "second install", installed, c.tree())
			for _, l := range c.calls {
				if !strings.Contains(l, " list ") {
					t.Errorf("second install ran %q", l)
				}
			}

			if err := c.Uninstall(context.Background(), false); err != nil {
				t.Fatal(err)
			}
			after := c.tree()
			delete(after, filepath.Join(c.Home, ".codex")) // empty, but the agent's own
			// The fake writes keys in another order than the test did.
			f := filepath.Join(c.Home, ".claude.json")
			var a, b any
			json.Unmarshal([]byte(strings.TrimPrefix(before[f], "file ")), &a)
			json.Unmarshal([]byte(strings.TrimPrefix(after[f], "file ")), &b)
			if fmt.Sprint(a) != fmt.Sprint(b) {
				t.Errorf("claude's settings: %v", b)
			}
			after[f] = before[f]
			same(t, "uninstall", before, after)
		})
	}
}

func TestForeignThingsAreKept(t *testing.T) {
	c := newComputer(t, "linux")
	c.programs = map[string]bool{"claude": true, "codex": true}
	dir := filepath.Join(c.Home, ".mozilla", "native-messaging-hosts")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, ManifestFile), []byte(`{"name":"yggdrasil_host","path":"/other"}`), 0o644)
	os.WriteFile(filepath.Join(c.Home, ".claude.json"), []byte(`{"mcpServers":{"yggdrasil":{"command":"/other","args":[]}}}`), 0o600)
	os.MkdirAll(filepath.Join(c.Home, ".codex"), 0o755)
	os.WriteFile(filepath.Join(c.Home, ".codex", "config.toml"), []byte("[mcp_servers.yggdrasil]\ncommand = \"/opt/ygg/ygg\"\nargs = [\"mcp\"]\n"), 0o600)
	link := filepath.Join(c.Home, ".config", "chromium", "NativeMessagingHosts", ManifestFile)
	os.MkdirAll(filepath.Dir(link), 0o755)
	os.Symlink(filepath.Join(dir, ManifestFile), link)
	before := c.tree()
	if err := c.install(Options{Browsers: []string{"firefox", "chromium"}, Agents: Agents}); !errors.Is(err, ErrPartly) {
		t.Errorf("%v", err)
	}
	same(t, "refused install", before, c.tree())
	for _, l := range c.calls {
		if !strings.Contains(l, " list ") {
			t.Errorf("ran %q", l)
		}
	}
	if len(c.said) != 4 {
		t.Errorf("%q", c.said)
	}

	// The rest is still done, and uninstall takes only that.
	if err := c.install(Options{Browsers: []string{"firefox", "chrome"}, Agents: []string{}}); !errors.Is(err, ErrPartly) {
		t.Error(err)
	}
	if err := c.Uninstall(context.Background(), true); err != nil {
		t.Error(err)
	}
	same(t, "uninstall", before, c.tree())
}

func TestForeignRegistryValueIsKept(t *testing.T) {
	c := newComputer(t, "windows")
	other := `C:\other.json`
	for _, k := range []string{`Software\Mozilla`, `Software\Mozilla\NativeMessagingHosts`, `Software\Mozilla\NativeMessagingHosts\yggdrasil_host`} {
		c.reg[k] = nil
	}
	c.reg[`Software\Mozilla\NativeMessagingHosts\yggdrasil_host`] = &other
	before := c.tree()
	if err := c.install(Options{Browsers: []string{"firefox"}, Agents: []string{}}); !errors.Is(err, ErrPartly) {
		t.Error(err)
	}
	if err := c.Uninstall(context.Background(), false); err != nil {
		t.Error(err)
	}
	same(t, "uninstall", before, c.tree())

	// One of ours that somebody changed later.
	c.mustInstall(Options{Browsers: []string{"edge"}, Agents: []string{}})
	c.reg[`Software\Microsoft\Edge\NativeMessagingHosts\yggdrasil_host`] = &other
	if err := c.Uninstall(context.Background(), false); err != nil {
		t.Error(err)
	}
	if v := c.reg[`Software\Microsoft\Edge\NativeMessagingHosts\yggdrasil_host`]; v == nil || *v != other {
		t.Error("a changed value was removed")
	}
}

func TestWhatOthersChangedIsKept(t *testing.T) {
	c := newComputer(t, "linux")
	c.programs["claude"] = true
	c.mustInstall(Options{Browsers: []string{"firefox", "chrome"}})
	edited := filepath.Join(c.Home, ".mozilla", "native-messaging-hosts", ManifestFile)
	os.WriteFile(edited, []byte("mine now"), 0o600)
	neighbour := filepath.Join(c.Home, ".config", "google-chrome", "NativeMessagingHosts", "other.json")
	os.WriteFile(neighbour, []byte("{}"), 0o600)
	os.WriteFile(filepath.Join(c.Home, ".claude.json"), []byte(`{"mcpServers":{"yggdrasil":{"command":"/new","args":[]}}}`), 0o600)
	c.calls = nil
	if err := c.Uninstall(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	tree := c.tree()
	if tree[edited] != "file mine now" || tree[neighbour] != "file {}" || len(c.calls) > 0 {
		t.Errorf("%v %q", tree, c.calls)
	}
	if _, ok := tree[filepath.Join(filepath.Dir(neighbour), ManifestFile)]; ok {
		t.Error("our own manifest is still there")
	}
	if _, ok := tree[c.State]; ok {
		t.Error("the record is still there")
	}
}

func TestMovedProgramIsUpdated(t *testing.T) {
	c := newComputer(t, "linux")
	c.programs = map[string]bool{"claude": true, "codex": true}
	os.MkdirAll(filepath.Join(c.Home, ".codex"), 0o755)
	before := c.tree()
	c.mustInstall(Options{Browsers: []string{"firefox"}})
	c.Program = "/new/ygg"
	c.mustInstall(Options{Browsers: []string{"firefox"}})
	for p, v := range c.tree() {
		if strings.Contains(v, "/opt/ygg/ygg") && filepath.Base(p) != recordFile {
			t.Errorf("%s: %s", p, v)
		}
	}
	c.Program = "/a/third/one" // uninstall does not depend on where it runs
	if err := c.Uninstall(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	after := c.tree()
	delete(after, filepath.Join(c.Home, ".claude.json")) // the agent's own file
	same(t, "uninstall", before, after)
}

func TestFailuresAreKeptForAnotherTry(t *testing.T) {
	c := newComputer(t, "linux")
	c.programs["claude"] = true
	c.mustInstall(Options{Browsers: []string{"firefox"}})
	works := c.Command
	c.Command = func(context.Context, []string, string, ...string) ([]byte, error) { return nil, errors.New("broken") }
	if err := c.Uninstall(context.Background(), false); !errors.Is(err, ErrPartly) {
		t.Fatal(err)
	}
	c.Command = works
	if err := c.Uninstall(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.tree()[c.State]; ok {
		t.Error("something is left")
	}
}

func TestPurge(t *testing.T) {
	c := newComputer(t, "linux")
	before := c.tree()
	c.mustInstall(Options{Browsers: []string{"firefox"}, Agents: []string{}})
	keep := filepath.Join(c.Config, "notes.txt")
	for _, f := range []string{filepath.Join(c.Config, "rules.json"), filepath.Join(c.Config, "config.json"), keep,
		filepath.Join(c.State, "history.jsonl"), filepath.Join(c.State, "history.old.jsonl"), filepath.Join(c.State, "keepassxc.json"),
		filepath.Join(c.State, "daemon.lock"), filepath.Join(c.State, "run", "ygg.sock")} {
		os.MkdirAll(filepath.Dir(f), 0o700)
		os.WriteFile(f, []byte("x"), 0o600)
	}
	if err := c.Uninstall(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if n := len(c.tree()) - len(before); n != 11 {
		t.Errorf("uninstall without purge left %d new things: %v", n, c.tree())
	}
	if err := c.Uninstall(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	after := c.tree()
	if after[keep] != "file x" {
		t.Error("a file of the user's was deleted")
	}
	delete(after, keep)
	delete(after, c.Config)
	same(t, "purge", before, after)
}

func TestRefusals(t *testing.T) {
	c := newComputer(t, "linux")
	before := c.tree()
	c.Temp = []string{filepath.Dir(c.Home)}
	c.Program = filepath.Join(c.Home, "ygg")
	if err := c.install(Options{}); err == nil || !strings.Contains(err.Error(), "temporary folder") {
		t.Error(err)
	}
	c.Temp = []string{c.Home + "-other"}
	c.Program = c.Home + "-others/ygg"
	if c.inTemp() {
		t.Error("a folder with a similar name counts as temporary")
	}
	if c.install(Options{Browsers: []string{"safari"}}) == nil || c.install(Options{Agents: []string{"gemini"}}) == nil {
		t.Error("unknown names are accepted")
	}
	same(t, "refusal", before, c.tree())
	os.MkdirAll(filepath.Join(c.Home, "snap", "firefox"), 0o755)
	c.said = nil
	c.mustInstall(Options{Agents: []string{}})
	if !strings.Contains(strings.Join(c.said, "\n"), "Firefox (Snap) was found but is not supported") {
		t.Errorf("%q", c.said)
	}
}

func TestDotfileLinkStaysALink(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "dotfiles.toml"), filepath.Join(dir, "config.toml")
	os.WriteFile(target, []byte("a = 1\r\n[mcp_servers.yggdrasil]\r\ncommand = \"x\"\r\n[b]\r\ntool_timeout_sec = 5\r\n"), 0o640)
	os.Symlink(target, link)
	for range 2 {
		if err := addTimeout(link); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(target)
	if string(b) != "a = 1\r\n[mcp_servers.yggdrasil]\r\ntool_timeout_sec = 300\r\ncommand = \"x\"\r\n[b]\r\ntool_timeout_sec = 5\r\n" {
		t.Errorf("%q", b)
	}
	if i, _ := os.Lstat(link); i.Mode()&fs.ModeSymlink == 0 {
		t.Error("the link was replaced")
	}
	if i, _ := os.Stat(target); runtime.GOOS != "windows" && i.Mode().Perm() != 0o640 {
		t.Error(i.Mode())
	}
}

// The real codex with an empty settings folder of its own.
func TestRealCodex(t *testing.T) {
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("NOT TESTED: the real codex is not installed here")
	}
	c := newComputer(t, "linux")
	home := filepath.Join(c.Home, ".codex")
	os.MkdirAll(home, 0o700)
	t.Setenv("HOME", c.Home)
	t.Setenv("CODEX_HOME", home)
	c.env["CODEX_HOME"], c.env["XDG_CONFIG_HOME"] = home, "/some where/conf"
	c.LookPath, c.Command = exec.LookPath, command
	config := filepath.Join(home, "config.toml")
	const user = "model = \"x\"\n\n[mcp_servers.other]\ncommand = \"y\"\n"
	os.WriteFile(config, []byte(user), 0o600)
	o := Options{Browsers: []string{}, Agents: []string{"codex"}}
	c.mustInstall(o)
	c.mustInstall(o)
	out, err := command(context.Background(), nil, "codex", "mcp", "get", "yggdrasil", "--json")
	var got struct {
		Transport struct {
			Command string
			Args    []string
			Env     map[string]string
		}
		Timeout float64 `json:"tool_timeout_sec"`
	}
	json.Unmarshal(out, &got)
	if err != nil || got.Timeout != 300 || got.Transport.Env["XDG_CONFIG_HOME"] != "/some where/conf" || got.Transport.Command != c.Program || !slices.Equal(got.Transport.Args, []string{"mcp", "--agent", "codex"}) {
		t.Fatalf("%v %s", err, out)
	}
	if err := c.Uninstall(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(config)
	if strings.TrimSpace(string(b)) != strings.TrimSpace(user) {
		t.Errorf("left: %s", b)
	}
}

// What install finds in the environment has to reach the ygg an agent starts:
// Codex passes on only a few variables.
func TestAgentsCarryOurFolders(t *testing.T) {
	c := newComputer(t, "linux")
	c.programs = map[string]bool{"claude": true, "codex": true}
	c.env["XDG_CONFIG_HOME"], c.env["XDG_RUNTIME_DIR"] = c.Home+"/conf", c.Home+"/run"
	o := Options{Browsers: []string{}}
	has := func(want map[string]string) {
		t.Helper()
		for _, a := range Agents {
			e, err := c.registered(context.Background(), a, "", "/fake/"+a)
			if err != nil || !maps.Equal(e.Env, want) {
				t.Errorf("%s: %+v %v, want %v", a, e, err, want)
			}
		}
	}
	c.mustInstall(o)
	has(map[string]string{"XDG_CONFIG_HOME": c.Home + "/conf", "XDG_RUNTIME_DIR": c.Home + "/run"})
	installed := c.tree()
	c.mustInstall(o)
	same(t, "second install", installed, c.tree())
	delete(c.env, "XDG_RUNTIME_DIR") // as over ssh
	c.mustInstall(o)
	same(t, "install without a session", installed, c.tree())
	c.env["XDG_CONFIG_HOME"], c.env["XDG_STATE_HOME"] = "", c.Home+"/state"
	c.mustInstall(o)
	has(map[string]string{"XDG_STATE_HOME": c.Home + "/state"})
}

func TestLostRecord(t *testing.T) {
	for system := range manifests {
		t.Run(system, func(t *testing.T) {
			c := newComputer(t, system)
			c.programs = map[string]bool{"claude": true, "codex": true}
			lose := func() { os.Remove(filepath.Join(c.State, recordFile)) }
			o := Options{Browsers: Browsers}
			c.mustInstall(o)
			lose()
			if err := c.Uninstall(context.Background(), false); err != nil {
				t.Fatal(err)
			}
			for p, v := range c.tree() {
				if strings.Contains(v, "/opt/ygg/ygg") || strings.HasSuffix(p, ManifestFile) || strings.HasSuffix(p, "yggdrasil_host") {
					t.Errorf("left: %s %s", p, v)
				}
			}
			// Another installation is named, not removed, and not passed over.
			c.mustInstall(o)
			lose()
			c.Program = "/other/ygg"
			before := c.tree()
			c.said = nil
			if err := c.Uninstall(context.Background(), false); err != nil {
				t.Fatal(err)
			}
			same(t, "uninstall of another ygg", before, c.tree())
			if said := strings.Join(c.said, "\n"); strings.Count(said, "left alone") < 4 || strings.Count(said, "chromium/yggdrasil_host") > 1 || strings.Contains(said, "no longer") {
				t.Error(said)
			}
			// Installing again takes what is ours back into the record.
			c.Program = "/opt/ygg/ygg"
			c.mustInstall(o)
			if r, _ := c.load(); len(r.Files) == 0 || len(r.Agents) != 2 {
				t.Errorf("%+v", r)
			}
		})
	}
}

func TestOtherSettingsFolders(t *testing.T) {
	c := newComputer(t, "linux")
	c.programs = map[string]bool{"claude": true, "codex": true}
	o := Options{Browsers: []string{}}
	c.mustInstall(o)
	c.env["CLAUDE_CONFIG_DIR"], c.env["CODEX_HOME"] = c.Home+"/c2", c.Home+"/x2"
	os.Mkdir(c.Home+"/c2", 0o700)
	os.Mkdir(c.Home+"/x2", 0o700)
	c.mustInstall(o)
	delete(c.env, "CLAUDE_CONFIG_DIR") // uninstall runs in another shell
	delete(c.env, "CODEX_HOME")
	if err := c.Uninstall(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	for p, v := range c.tree() {
		if strings.Contains(v, "/opt/ygg/ygg") {
			t.Errorf("left: %s %s", p, v)
		}
	}
}

func TestLinksOfTheUserStay(t *testing.T) {
	c := newComputer(t, "linux")
	c.mustInstall(Options{Browsers: []string{"firefox"}, Agents: []string{}})
	mozilla, moved := filepath.Join(c.Home, ".mozilla"), filepath.Join(c.Home, "elsewhere")
	os.Rename(mozilla, moved) // the user now keeps it elsewhere
	os.Symlink(moved, mozilla)
	if err := c.Uninstall(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if i, err := os.Lstat(mozilla); err != nil || i.Mode()&fs.ModeSymlink == 0 {
		t.Error("the link was deleted")
	}
	if _, err := os.Lstat(filepath.Join(moved, "native-messaging-hosts", ManifestFile)); err == nil {
		t.Error("our manifest is still there")
	}

	// A link that leads nowhere is not taken for a missing folder.
	c = newComputer(t, "linux")
	link := filepath.Join(c.Home, ".mozilla")
	os.Symlink(filepath.Join(c.Home, "nowhere"), link)
	if err := c.install(Options{Browsers: []string{"firefox"}, Agents: []string{}}); !errors.Is(err, ErrPartly) {
		t.Error(err)
	}
	c.Uninstall(context.Background(), true)
	if _, err := os.Lstat(link); err != nil {
		t.Error("the link was deleted")
	}
}

func TestPurgeFollowsTheLockFile(t *testing.T) {
	c := newComputer(t, "linux")
	c.mustInstall(Options{Browsers: []string{"firefox"}, Agents: []string{}})
	folder := filepath.Join(c.Home, "run", "yggdrasil")
	os.MkdirAll(folder, 0o700)
	os.WriteFile(filepath.Join(folder, "ygg.sock"), nil, 0o600)
	os.WriteFile(filepath.Join(c.State, "daemon.lock"), []byte(filepath.Join(folder, "ygg.sock")), 0o600)
	c.Stop = func(context.Context) error { return errors.New("busy") }
	if err := c.Uninstall(context.Background(), true); !errors.Is(err, ErrPartly) || !isDir(folder) {
		t.Error("purged beside a running daemon", err)
	}
	c.Stop = func(context.Context) error {
		if _, err := os.Lstat(filepath.Join(c.Home, ".mozilla", "native-messaging-hosts", ManifestFile)); err == nil {
			t.Error("a browser can still start another daemon")
		}
		return nil
	}
	if err := c.Uninstall(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if isDir(folder) || isDir(c.State) || !isDir(filepath.Dir(folder)) {
		t.Errorf("%v", c.tree())
	}
	// The lock file cannot name anything else.
	os.MkdirAll(c.State, 0o700)
	precious := filepath.Join(c.Home, "precious")
	os.WriteFile(precious, nil, 0o600)
	os.WriteFile(filepath.Join(c.State, "daemon.lock"), []byte(precious), 0o600)
	c.Uninstall(context.Background(), true)
	if _, err := os.Stat(precious); err != nil {
		t.Error("deleted")
	}
}

func TestInlineCodexSettings(t *testing.T) {
	c := newComputer(t, "linux")
	c.programs["codex"] = true
	works := c.Command
	c.Command = func(ctx context.Context, env []string, exe string, args ...string) ([]byte, error) {
		if args[1] == "add" { // the user writes all servers in one line
			os.MkdirAll(filepath.Join(c.Home, ".codex"), 0o700)
			return nil, os.WriteFile(filepath.Join(c.Home, ".codex", "config.toml"), []byte("mcp_servers = { yggdrasil = { command = \"/opt/ygg/ygg\" } }\n"), 0o600)
		}
		return works(ctx, env, exe, args...)
	}
	c.mustInstall(Options{Browsers: []string{}, Agents: []string{"codex"}})
	if said := strings.Join(c.said, "\n"); !strings.Contains(said, "tool_timeout_sec = 300") || !strings.Contains(said, "can use Yggdrasil") {
		t.Error(said)
	}
}

func TestProgramPath(t *testing.T) {
	dir := t.TempDir()
	program, link, other := filepath.Join(dir, "v1"), filepath.Join(dir, "ygg"), filepath.Join(dir, "other")
	os.WriteFile(program, []byte("#!/bin/sh"), 0o700)
	os.WriteFile(other, []byte("#!/bin/sh"), 0o700)
	os.Symlink(program, link)
	t.Setenv("PATH", dir)
	for arg, want := range map[string]string{"ygg": link, link: link, program: program, other: program, "gone": program, "": program} {
		if got := asCalled(program, arg); got != want {
			t.Errorf("%q: %s, want %s", arg, got, want)
		}
	}

	c := newComputer(t, "linux")
	c.Program = link
	c.mustInstall(Options{Browsers: []string{"firefox"}, Agents: []string{}})
	if _, troubles, err := c.Installed(); err != nil || len(troubles) > 0 {
		t.Error(troubles, err)
	}
	c.Program = other
	if _, troubles, _ := c.Installed(); len(troubles) != 1 || !strings.Contains(troubles[0], "another ygg") {
		t.Error(troubles)
	}
	os.Remove(link)
	if _, troubles, _ := c.Installed(); len(troubles) != 1 || !strings.Contains(troubles[0], "no longer is") {
		t.Error(troubles)
	}
	c.Program = "/opt/\xff/ygg"
	if err := c.install(Options{}); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Error(err)
	}
	c.Temp = []string{filepath.Join(c.Home, "tmp")}
	os.Mkdir(c.Temp[0], 0o700)
	c.Program = filepath.Join(c.Temp[0], "ygg")
	os.Symlink(other, c.Program)
	if !c.inTemp() {
		t.Error("a link in a temporary folder is accepted")
	}
}

func TestLocalProgramLifecycle(t *testing.T) {
	c := newComputer(t, "linux")
	source := filepath.Join(t.TempDir(), "ygg")
	target := filepath.Join(c.Home, ".local", "bin", "ygg")
	db := filepath.Join(c.Home, "Passwords.kdbx")
	if err := os.WriteFile(db, []byte("saved"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, release := range []string{"first", "updated"} {
		if err := os.WriteFile(source, []byte(release), 0o755); err != nil {
			t.Fatal(err)
		}
		c.Program = source
		c.mustInstall(Options{Local: true})
		b, err := os.ReadFile(target)
		if err != nil || string(b) != release {
			t.Fatalf("installed %q: %v", b, err)
		}
		if info, err := os.Stat(target); err != nil || info.Mode()&0o100 == 0 {
			t.Fatal("cannot execute installed program")
		}
	}
	if err := c.Uninstall(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("managed program remains")
	}
	if b, err := os.ReadFile(db); err != nil || string(b) != "saved" {
		t.Fatal("password file changed")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("unrelated"), 0o755); err != nil {
		t.Fatal(err)
	}
	c.Program = source
	if err := c.install(Options{Local: true}); err == nil {
		t.Fatal("replaced another program")
	}
}

func TestIconFollowsTheMenuEntry(t *testing.T) {
	c := newComputer(t, "linux")
	share := filepath.Join(c.Home, ".local", "share")
	theme := filepath.Join(share, "icons", "hicolor")
	// Somebody else's icon, and a cache made before ours came.
	other := filepath.Join(theme, "48x48", "apps", "yggdrasil.png")
	os.MkdirAll(filepath.Dir(other), 0o755)
	os.WriteFile(other, []byte("the mesh network"), 0o600)
	old := time.Now().Add(-time.Hour)
	os.Chtimes(theme, old, old)
	c.mustInstall(Options{Browsers: []string{}, Agents: []string{}})

	entry, err := os.ReadFile(filepath.Join(share, "applications", "yggdrasil.desktop"))
	if err != nil || !strings.Contains(string(entry), "\nIcon="+icon.Name+"\n") {
		t.Fatalf("%s %v", entry, err)
	}
	for _, size := range icon.Sizes {
		b, err := os.ReadFile(filepath.Join(theme, fmt.Sprintf("%dx%d", size, size), "apps", icon.Name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if m, err := png.DecodeConfig(bytes.NewReader(b)); err != nil || m.Width != size || m.Height != size {
			t.Errorf("%d: %dx%d %v", size, m.Width, m.Height, err)
		}
	}
	if i, _ := os.Stat(theme); !i.ModTime().After(old.Add(time.Minute)) {
		t.Error("desktops keep the old icon cache")
	}
	if err := c.Uninstall(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	for p, v := range c.tree() {
		if strings.Contains(p, icon.Name) {
			t.Errorf("left: %s", p)
		} else if p == other && v != "file the mesh network" {
			t.Errorf("changed: %s", v)
		}
	}
	if _, err := os.Stat(other); err != nil {
		t.Error(err)
	}
}
