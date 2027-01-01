//go:build linux

package main

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/cli"
	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

const (
	key   = "test-value-0123456789" // made up, as every secret here
	setup = "JBSWY3DPEHPK3PXP"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o700)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func values(names ...string) proto.Message {
	m := map[string]vault.Secret{}
	for _, n := range names {
		m[n] = vault.NewSecret([]byte(key))
	}
	return result(proto.SecretsResult{Values: m})
}

func TestMCPProcess(t *testing.T) {
	home(t)
	cancelled := make(chan bool, 1)
	d := startDaemon(t, func(h proto.Hello, f proto.Frame) proto.Message {
		switch q := f.Message.(type) {
		case proto.SignIn:
			if q.URL == "https://slow.example.com" {
				return nil
			}
			e := proto.NewError(proto.AmbiguousTab)
			e.Tabs = []proto.Tab{{TabID: 42, Browser: "firefox", Choice: "k3f9-42"}}
			return e
		case proto.SecretsRequest:
			if sh, _ := exec.LookPath("sh"); q.Program != sh || !q.Inline {
				t.Errorf("the question would show %q", q.Program)
			}
			return values("K")
		case proto.Cancel:
			cancelled <- true
			return proto.NewError(proto.Cancelled) // under the id of the call
		}
		return nil
	})
	cmd := exec.Command(ygg, "mcp", "--agent", "claude")
	in, _ := cmd.StdinPipe()
	outPipe, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	out := bufio.NewReader(outPipe)
	ask := func(s string) string {
		io.WriteString(in, s+"\n")
		l, err := out.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	if l := ask(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"sign_in","arguments":{"url":"https://a.example.com","choice":"x"}}}`); !strings.Contains(l, `"choice":"k3f9-42"`) || !strings.Contains(l, `"isError":true`) {
		t.Error(l)
	}
	l := ask(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"run_with_secrets","arguments":{"argv":["sh","-c","echo \"$K\"; printf %s \"$K\" | base64; echo \"$K\" >&2; exit 3"],"secrets":{"K":{"url":"a.example.com"}}}}}`)
	if strings.Contains(l, key) || strings.Contains(l, base64.StdEncoding.EncodeToString([]byte(key))) || !strings.Contains(l, `"exit_code":3`) || strings.Count(l, "[redacted by yggdrasil]") != 6 {
		t.Error(l)
	}
	io.WriteString(in, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"sign_in","arguments":{"url":"https://slow.example.com"}}}`+"\n")
	for len(d.requests()) < 3 {
		time.Sleep(time.Millisecond)
	}
	io.WriteString(in, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":3}}`+"\n")
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Error("the daemon did not hear of the cancel")
	}
	in.Close()
	if rest, _ := io.ReadAll(out); len(rest) > 0 {
		t.Errorf("more output: %s", rest)
	}
	if err := cmd.Wait(); err != nil {
		t.Error(err)
	}
	for _, h := range d.helloed() {
		if h.Role != proto.RoleAgent || h.Agent != "claude" {
			t.Errorf("%+v", h)
		}
	}
}

func TestMCPEndsOnASignal(t *testing.T) {
	home(t)
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		cmd := exec.Command(ygg, "mcp")
		in, _ := cmd.StdinPipe()
		out, _ := cmd.StdoutPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		io.WriteString(in, `{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n")
		bufio.NewReader(out).ReadString('\n')
		cmd.Process.Signal(sig)
		done := make(chan bool)
		go func() { cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			cmd.Process.Kill()
			t.Errorf("still there after %v", sig)
		}
	}
}

func TestMCPAgentName(t *testing.T) {
	home(t)
	for _, args := range [][]string{{"mcp", "--agent", "Claude Code"}, {"mcp", "--agent", "*"}, {"mcp", "extra"}, {"mcp", "--agent"}} {
		if o := do(t, "", args...); o.code != 2 || o.out != "" || o.errOut == "" {
			t.Errorf("%q: %+v", args, o)
		}
	}
}

func TestHostProcess(t *testing.T) {
	home(t)
	d := startDaemon(t, func(proto.Hello, proto.Frame) proto.Message { return nil })
	for _, args := range [][]string{
		{"chrome-extension://migkhmnfcekklbgbjejiagpjiafcpdbh/"},
		{"/x/.mozilla/native-messaging-hosts/yggdrasil_host.json", "agent-sign-in@yggdrasil"},
	} {
		cmd := exec.Command(ygg, args...)
		in, _ := cmd.StdinPipe()
		out, _ := cmd.StdoutPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer cmd.Process.Kill()
		hello := `{"type":"hello","protocol":1,"role":"browser","browser":"firefox","version":"0.1.0"}`
		in.Write(append(binary.NativeEndian.AppendUint32(nil, uint32(len(hello))), hello...))
		want := `{"type":"welcome","protocol":1,"version":"0.1.0"}`
		got := make([]byte, 4+len(want))
		if _, err := io.ReadFull(out, got); err != nil || string(got[4:]) != want || binary.NativeEndian.Uint32(got) != uint32(len(want)) {
			t.Fatalf("%q %v", got, err)
		}
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}
	if len(d.helloed()) != 2 {
		t.Error(d.helloed())
	}
}

func TestRun(t *testing.T) {
	home(t)
	d := startDaemon(t, func(h proto.Hello, f proto.Frame) proto.Message {
		q := f.Message.(proto.SecretsRequest)
		switch q.Secrets["K"].URL {
		case "never.example.com":
			return proto.NewError(proto.DeniedByRule)
		case "two.example.com":
			e := proto.NewError(proto.AmbiguousAccount)
			e.Accounts = []proto.Account{{ID: "keepassxc:01", Account: "mo", Name: "One", Vault: "keepassxc"}, {ID: "keepassxc:02", Account: "Mo", Name: "Two", Vault: "keepassxc"}, {ID: "keepassxc:03", Account: "work", Name: "Three", Vault: "keepassxc"}}
			return e
		}
		return values("K")
	})
	o := do(t, "from stdin", "run", "K=me@site.example.com#api-key", "--", "sh", "-c", `cat; echo " $K"; echo "$K" >&2; exit 7`)
	if o.code != 7 || o.out != "from stdin [redacted by yggdrasil]\n" || o.errOut != "[redacted by yggdrasil]\n" {
		t.Errorf("%+v", o)
	}
	q := d.requests()[0].Message.(proto.SecretsRequest)
	sh, _ := exec.LookPath("sh")
	if q.Program != sh || !q.Inline || q.Secrets["K"] != (proto.SecretRef{URL: "site.example.com", Account: "me", Field: "api-key"}) || d.helloed()[0].Agent != "terminal" {
		t.Errorf("%+v %+v", q, d.helloed())
	}
	do(t, "", "run", "--agent", "cron", "K=site.example.com", "--", "touch", "made")
	if q := d.requests()[1].Message.(proto.SecretsRequest); q.Inline || filepath.Base(q.Program) != "touch" {
		t.Errorf("%+v", q)
	}
	if h := d.helloed()[1]; h.Agent != "cron" || h.Role != proto.RoleAgent {
		t.Errorf("%+v", h)
	}
	asked := len(d.requests())
	for _, args := range [][]string{
		{"K=never.example.com", "--", "touch", "ran"},
		{"K=two.example.com", "--", "touch", "ran"},
	} {
		if o := do(t, "", append([]string{"run"}, args...)...); o.code != 125 || o.errOut == "" || o.out != "" {
			t.Errorf("%q: %+v", args, o)
		}
		asked++
	}
	o = do(t, "", "run", "K=two.example.com", "--", "true")
	for _, want := range []string{"keepassxc:01@", "keepassxc:02@", "work@"} {
		if !strings.Contains(o.errOut, want) {
			t.Errorf("%s is missing in %s", want, o.errOut)
		}
	}
	asked++
	for _, args := range [][]string{
		{}, {"K=site.example.com"}, {"--", "touch", "ran"}, {"K=site.example.com", "--"}, {"K", "--", "touch", "ran"}, {"1K=site.example.com", "--", "touch", "ran"},
		{"K=", "--", "touch", "ran"}, {"K=a#", "--", "touch", "ran"}, {"K=@a", "--", "touch", "ran"}, {"K=a", "K=b", "--", "touch", "ran"},
		{"--agent", "No Good", "K=a", "--", "touch", "ran"}, {"--what", "K=a", "--", "touch", "ran"},
	} {
		if o := do(t, "", append([]string{"run"}, args...)...); o.code != 125 || o.errOut == "" || o.out != "" {
			t.Errorf("%q: %+v", args, o)
		}
	}
	if o := do(t, "", "run", "K=site.example.com", "--", "no-such-command"); o.code != 127 || !strings.Contains(o.errOut, "not found") {
		t.Errorf("%+v", o)
	}
	if len(d.requests()) != asked {
		t.Error("a mistake reached the daemon")
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), "ran")); !errors.Is(err, fs.ErrNotExist) {
		t.Error("a refused command ran")
	}
}

// stop and status must not start a daemon.
func TestNotRunning(t *testing.T) {
	dir := home(t)
	if o := do(t, "", "stop"); o.code != 0 || !strings.Contains(o.out, "was not running") {
		t.Errorf("%+v", o)
	}
	o := do(t, "", "status")
	if o.code != 0 || strings.Contains(o.out, "ygg install") || !strings.Contains(o.out, "Run ygg open") || strings.Count(o.out, "Next ") != 1 {
		t.Errorf("%+v", o)
	}
	if _, err := os.Stat(filepath.Join(dir, "ygg")); !errors.Is(err, fs.ErrNotExist) {
		t.Error("something was started or written")
	}
}

// The live status fixture cannot tell us about broken files while the daemon
// sleeps. Exercise the shipped CLI, including what a host is allowed to log.
func TestOfflineSetup(t *testing.T) {
	dir := filepath.Join(home(t), "ygg")
	d := startDaemon(t, func(proto.Hello, proto.Frame) proto.Message { return result(nil) })
	check := func(issues string) {
		t.Helper()
		o := do(t, "", "doctor", "--json")
		if o.code != 0 || strings.TrimSpace(o.out) != `{"schema":1,"issues":[`+issues+`]}` || o.errOut != "" {
			t.Fatalf("%+v", o)
		}
	}
	check(`"install_missing"`)
	write(t, filepath.Join(dir, "install.json"), "broken record")
	check(`"install_unknown"`)
	write(t, filepath.Join(dir, "config.json"), `{"version":1,"private-example":true}`)
	write(t, filepath.Join(dir, "rules.json"), "bad rules")
	write(t, filepath.Join(dir, "install.json"), `{"version":1,"program":"/missing/private-example"}`)
	check(`"install_changed","config_invalid","invalid_rules"`)
	write(t, filepath.Join(dir, "install.json"), `{"version":1,"browsers":["firefox"]}`)
	write(t, filepath.Join(dir, "rules.json"), `{"version":1,"default":"never","rules":[]}`)
	write(t, filepath.Join(dir, "config.json"), `{"version":1,"providers":[]}`)
	check(`"providers_empty"`)
	write(t, filepath.Join(dir, "config.json"), `{"version":1,"answers":"terminal"}`)
	check("")
	if len(d.helloed()) != 0 {
		t.Fatal("offline diagnosis contacted the daemon")
	}
}

func TestStatus(t *testing.T) {
	dir := home(t)
	write(t, filepath.Join(dir, "ygg", "rules.json"), `{"version":1,"default":"never","rules":[]}`)
	os.Chmod(filepath.Join(dir, "ygg"), 0o700)
	d := startDaemon(t, func(h proto.Hello, f proto.Frame) proto.Message {
		if f.Type == "stop" {
			return result(nil)
		}
		return result(proto.Status{Version: cli.Version, PID: 4242, Browsers: []proto.Browser{{Browser: "firefox", Version: "0.0.9"}},
			Providers: []proto.ProviderState{{Name: "keepassxc", State: "not_paired"}, {Name: "bitwarden", State: "locked"}}})
	})
	o := do(t, "", "status")
	for _, want := range []string{"process 4242", "firefox connected, extension 0.0.9. The program is " + cli.Version, "keepassxc: not connected yet. Run: ygg pair", "ygg unlock bitwarden", "otherwise: never", "ygg check-code SITE"} {
		if !strings.Contains(o.out, want) {
			t.Errorf("%q is missing in\n%s", want, o.out)
		}
	}
	if o := do(t, "", "stop"); o.code != 0 || !strings.Contains(o.out, "has stopped") {
		t.Errorf("%+v", o)
	}
	for _, h := range d.helloed() {
		if h.Role != proto.RoleUser {
			t.Errorf("%+v", h)
		}
	}
}

func TestRules(t *testing.T) {
	dir := home(t)
	file := filepath.Join(dir, "ygg", "rules.json")
	if o := do(t, "", "rules"); o.code != 0 || !strings.Contains(o.out, "you are asked about in the browser") {
		t.Errorf("%+v", o)
	}
	const text = `{"version":1,"default":"ask","rules":[{"agent":"*","site":"bank.example","use":"*","action":"never"}]}`
	write(t, file, text)
	if o := do(t, "", "rules"); o.code != 0 || !strings.Contains(o.out, "every agent  bank.example  everything  never") {
		t.Errorf("%+v", o)
	}
	for _, args := range [][]string{{"rules", "add"}, {"rules", "--allow", "x"}, {"rules", "clear"}} {
		if o := do(t, "", args...); o.code != 2 {
			t.Errorf("%q: %+v", args, o)
		}
	}
	if b, _ := os.ReadFile(file); string(b) != text {
		t.Error("the rules were changed")
	}
	write(t, file, `{"version":1,"default":"allow","rules":[]}`)
	if o := do(t, "", "rules"); o.code != 1 || !strings.Contains(o.errOut, file) {
		t.Errorf("%+v", o)
	}
}

func TestHistory(t *testing.T) {
	dir := home(t)
	if o := do(t, "", "history"); o.code != 0 || !strings.Contains(o.out, "No agent has used anything yet") {
		t.Errorf("%+v", o)
	}
	b, err := os.ReadFile("../../testdata/protocol/history.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "ygg", "history.jsonl")
	write(t, file, string(b)+`{"v":1,"time":"2026-01-01T00:05:00.000Z","agent":"claude","use":"sign_in","site":"a.example.com","entry":"\u001b[2Jx\ny","outcome":"no_entry"}
{"v":1,"time":"2026-01-01T00:06:00.000Z","use":"pair","vault":"keepassxc","outcome":"paired"}
{"v":1,"time":"2026-01-01T00:07:00.000Z","use":"rules","outcome":"changed","via":"file"}
{"v":1,"time":"2026-01-01T00:08:00.000Z","agent":"claude","use":"sign_in","site":"a.example.com","browser":"agentsurf","decision":"asked","outcome":"failed","reason":"browser_gone"}
{"v":1,"time":"2026-01-01T00:08:00.000Z","agent":"claude","use":"sign_in","site":"a.example.com","browser":"agentsurf","decision":"asked","waited":90,"check":"Claude: not sure","outcome":"no_answer"}
{"v":1,"time":"2026-01-01T00:08:00.000Z","agent":"claude","use":"sign_in","site":"a.example.com","decision":"asked","answer":"yes","outcome":"signed_in"}
{"v":1,"time":"2026-01-01T00:08:00.000Z","agent":"claude","use":"sign_in","site":"a.example.com","decision":"model","check":"Claude: harmless","outcome":"signed_in"}
{"v":1,"time":"2026-01-01T00:08:00.000Z","use":"auto","outcome":"on","via":"terminal"}
{"v":1,"time":"2026-01-01T00:09:00.000Z","use":"check_code","site":"x.example","vault":"bitwarden","outcome":"ready"}
{broken
`)
	o := do(t, "", "history")
	lines := strings.Split(strings.TrimSpace(o.out), "\n")
	if o.code != 0 || len(lines) != 15 || strings.Contains(o.out, "\x1b") {
		t.Errorf("%+v", o)
	}
	for i, want := range []string{
		"claude     sign in to github.com as mo@example.com (GitHub) in firefox: signed in, with a code",
		"codex      sign in to mybank.example in chrome: refused by a rule",
		"claude     run /usr/bin/curl with API_TOKEN from api.example.com as svc (Example API): allowed, you were asked",
		"you        rules: allow claude on github.com (sign_in): changed",
		"you        authenticator code for github.com (GitHub): stored",
		"claude     sign in to a.example.com (\uFFFD[2Jx y): no entry",
		"you        pair keepassxc: connected",
		"someone    rules file: changed",
		"claude     sign in to a.example.com in agentsurf: failed (browser gone), you were asked",
		"claude     sign in to a.example.com in agentsurf: refused, because you did not answer in time (the question was open for 90 seconds) [Claude: not sure]",
		"claude     sign in to a.example.com: signed in, you said yes",
		"claude     sign in to a.example.com: signed in, allowed by the automatic check [Claude: harmless]",
		"you        automatic check: turned on",
		"you        check authenticator for x.example in bitwarden: ready",
		"(a line that cannot be read)",
	} {
		if !strings.HasSuffix(lines[i], want) {
			t.Errorf("got  %s\nwant %s", lines[i], want)
		}
	}

	// Without a person at a terminal nothing is deleted.
	for _, args := range [][]string{{"history", "--clear"}, {"uninstall", "--purge"}} {
		if o := do(t, "yes\n", args...); o.code != 1 || !strings.Contains(o.errOut, "terminal") {
			t.Errorf("%q: %+v", args, o)
		}
	}
	p := atTerminal(t, ygg, "history", "--clear")
	p.waitFor("Type yes")
	p.types("no\n")
	if p.end() != 1 {
		t.Error(p.screen())
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("the history was deleted")
	}
	p = atTerminal(t, ygg, "history", "--clear")
	p.waitFor("Type yes")
	p.types("yes\n")
	if p.end() != 0 {
		t.Error(p.screen())
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("the history is still there")
	}
}

func TestUnlock(t *testing.T) {
	home(t)
	d := startDaemon(t, func(_ proto.Hello, f proto.Frame) proto.Message {
		if string(f.Message.(proto.Unlock).Secret.Reveal()) != "test master password" {
			return proto.NewError(proto.VaultError)
		}
		return result(nil)
	})
	p := atTerminal(t, ygg, "unlock", "bitwarden")
	p.waitFor("not shown")
	time.Sleep(50 * time.Millisecond) // until echo is off
	p.types("test master password\n")
	if p.end() != 0 || strings.Contains(p.screen(), "test master") {
		t.Error(p.screen())
	}
	// The output may go elsewhere; what counts is who types.
	p = atTerminal(t, "sh", "-c", `"$0" unlock bitwarden | cat >out`, ygg)
	p.waitFor("not shown")
	time.Sleep(50 * time.Millisecond)
	p.types("test master password\n")
	if p.end() != 0 || strings.Contains(p.screen(), "test master") {
		t.Error(p.screen())
	}
	if b, _ := os.ReadFile(filepath.Join(os.Getenv("HOME"), "out")); !strings.Contains(string(b), "Unlocked") {
		t.Errorf("%s", b)
	}
	if o := do(t, "test master password\n", "unlock", "bitwarden"); o.code != 0 {
		t.Errorf("%+v", o)
	}
	if o := do(t, "wrong secret\n", "unlock", "bitwarden"); o.code != 1 || strings.Contains(o.out+o.errOut, "wrong secret") {
		t.Errorf("%+v", o)
	}
	n := len(d.requests())
	for _, args := range [][]string{{"unlock"}, {"unlock", "keepassxc"}, {"unlock", "lastpass"}} {
		if o := do(t, "x", args...); o.code == 0 {
			t.Errorf("%q: %+v", args, o)
		}
	}
	if o := do(t, "", "unlock", "bitwarden"); o.code != 1 || len(d.requests()) != n {
		t.Errorf("%+v", o)
	}
}

func TestCheckCode(t *testing.T) {
	home(t)
	d := startDaemon(t, func(h proto.Hello, f proto.Frame) proto.Message {
		r, ok := f.Message.(proto.CheckCode)
		if !ok || h.Role != proto.RoleUser || r.URL != "https://example.com" {
			return proto.NewError(proto.BadRequest)
		}
		switch r.Account {
		case "":
			e := proto.NewError(proto.AmbiguousAccount)
			e.Accounts = []proto.Account{{ID: "bitwarden:01", Name: "One"}, {ID: "bitwarden:02", Name: "Two"}}
			return e
		case "bitwarden:02":
			return result(nil)
		default:
			return proto.NewError(proto.NoField)
		}
	})
	if o := do(t, "", "check-code", "example.com"); o.code != 1 || !strings.Contains(o.errOut, "terminal") || len(d.requests()) != 0 {
		t.Fatal("redirected input must not check the vault")
	}
	p := atTerminal(t, ygg, "check-code", "example.com/accounts?demo=1")
	p.waitFor("Which one?")
	p.types("2\n")
	if p.end() != 0 || !strings.Contains(p.screen(), "Nothing was sent to the site") {
		t.Error(p.screen())
	}
	p = atTerminal(t, ygg, "check-code", "example.com", "--account", "one")
	if p.end() != 1 || !strings.Contains(p.screen(), "ygg add-code") {
		t.Error(p.screen())
	}
	n := len(d.requests())
	for _, action := range []string{"add-code", "check-code"} {
		o := do(t, "", action, "http://example.com")
		if o.code != 2 || len(d.requests()) != n {
			t.Error("insecure origin was not rejected before checking the terminal")
		}
	}
}

func TestAddCodeNeedsATerminal(t *testing.T) {
	home(t)
	d := startDaemon(t, func(proto.Hello, proto.Frame) proto.Message { return result(nil) })
	o := do(t, setup+"\n", "add-code", "github.com")
	if o.code != 1 || !strings.Contains(o.errOut, "terminal") || strings.Contains(o.out+o.errOut, setup) || len(d.requests()) > 0 {
		t.Errorf("%+v", o)
	}
}

func TestAddCode(t *testing.T) {
	home(t)
	d := startDaemon(t, func(_ proto.Hello, f proto.Frame) proto.Message {
		q := f.Message.(proto.AddCode)
		switch {
		case q.URL == "two.example.com" && q.Account == "":
			e := proto.NewError(proto.AmbiguousAccount)
			e.Accounts = []proto.Account{{ID: "bitwarden:01", Account: "mo", Name: "One", Vault: "bitwarden"}, {ID: "bitwarden:02", Account: "mo", Name: "Two", Vault: "bitwarden"}}
			return e
		case q.URL == "keepass.example.com":
			e := proto.NewError(proto.ManualStep)
			e.Vault, e.Name = "keepassxc", "GitHub"
			return e
		case q.URL == "onepassword.example.com":
			e := proto.NewError(proto.ManualStep)
			e.Vault, e.Name = "1password", "GitHub"
			return e
		}
		return result(nil)
	})
	enter := func(site, text string) *person {
		p := atTerminal(t, ygg, "add-code", site)
		p.waitFor("not shown")
		if !strings.Contains(p.screen(), "whoever opens it has both") {
			t.Error("the note about the second factor is missing")
		}
		time.Sleep(50 * time.Millisecond)
		p.types(text + "\n")
		return p
	}
	last := func() proto.AddCode { r := d.requests(); return r[len(r)-1].Message.(proto.AddCode) }

	p := enter("github.com", "jbsw y3dp ehpk 3pxp")
	if p.end() != 0 || !strings.Contains(p.screen(), "is stored") || strings.Contains(strings.ToUpper(p.screen()), "JBSW") {
		t.Error(p.screen())
	}
	if got := string(last().OTPAuth.Reveal()); got != "otpauth://totp/account?secret="+setup {
		t.Error(got)
	}

	p = enter("two.example.com", setup)
	p.waitFor("Which one?")
	p.types("5\n")
	p.waitFor("one of the numbers")
	p.types("2\n")
	if p.end() != 0 || last().Account != "bitwarden:02" {
		t.Error(p.screen(), last().Account)
	}

	p = enter("keepass.example.com", "otpauth://totp/x?secret="+setup+"&digits=8&algorithm=SHA256")
	p.waitFor("Press Enter")
	s := p.screen()
	open, close := strings.Index(s, "\x1b[?1049h"), strings.LastIndex(s, setup)
	if open < 0 || close < open || !strings.Contains(s, "SHA-256") || !strings.Contains(s, "8 digits") {
		t.Errorf("%q", s)
	}
	p.types("\n")
	if p.end() != 0 {
		t.Error(p.screen())
	}
	after := p.screen()[close+len(setup):]
	if !strings.Contains(after, "\x1b[2J") || !strings.Contains(after, "\x1b[?1049l") || strings.Contains(after, setup) {
		t.Errorf("%q", after)
	}

	// Ctrl+C on that page wipes it too.
	p = enter("keepass.example.com", setup)
	p.waitFor("Press Enter")
	p.types("\x03")
	if p.end() != 130 || !strings.HasSuffix(strings.TrimSpace(p.screen()), "\x1b[?1049l") {
		t.Errorf("%q", p.screen())
	}

	p = enter("onepassword.example.com", setup)
	if p.end() != 0 || !strings.Contains(p.screen(), "One-Time Password") || strings.Contains(p.screen(), setup) {
		t.Error(p.screen())
	}

	n := len(d.requests())
	p = enter("github.com", "otpauth://hotp/x?secret="+setup)
	if p.end() != 1 || !strings.Contains(p.screen(), "counter") || len(d.requests()) != n {
		t.Error(p.screen())
	}
}

func TestInstallRefusesATemporaryFolder(t *testing.T) {
	dir := home(t)
	os.MkdirAll(filepath.Join(dir, ".mozilla", "firefox"), 0o700)
	for _, args := range [][]string{{"install"}, {"install", "--dry-run"}, {"install", "--browser", "firefox", "--agent", "none"}} {
		if o := do(t, "", args...); o.code != 1 || !strings.Contains(o.errOut, "temporary folder") {
			t.Errorf("%+v", o)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".mozilla", "native-messaging-hosts")); err == nil {
		t.Error("it wrote something")
	}
	// Called through a link, the link is what counts.
	link := filepath.Join(dir, "linked")
	os.Symlink(ygg, link)
	if b, _ := exec.Command(link, "install").CombinedOutput(); !strings.Contains(string(b), "("+link+")") {
		t.Errorf("%s", b)
	}
}

func TestWords(t *testing.T) {
	home(t)
	if o := do(t, ""); o.code != 0 || !strings.Contains(o.out, "ygg install") {
		t.Errorf("%+v", o)
	}
	if o := do(t, "", "frobnicate"); o.code != 2 || !strings.Contains(o.errOut, "ygg help") {
		t.Errorf("%+v", o)
	}
	for _, name := range []string{"install", "uninstall", "status", "pair", "unlock", "add-code", "run", "rules", "history", "stop", "version"} {
		a, b := do(t, "", "help", name), do(t, "", name, "--help")
		if name != "version" && (a.code != 0 || a != b || !strings.HasPrefix(a.out, "ygg "+name)) {
			t.Errorf("%s: %+v %+v", name, a, b)
		}
	}
}

// Other programs of the user cannot read the memory of ygg, and a command that
// it runs does not notice.
func TestHardened(t *testing.T) {
	if runtime.GOOS != "linux" || os.Getuid() == 0 {
		t.Skip("needs /proc, and root may read everything")
	}
	home(t)
	reached := make(chan bool, 1)
	startDaemon(t, func(h proto.Hello, f proto.Frame) proto.Message {
		if f.Message.(proto.SecretsRequest).Secrets["K"].URL == "wait.example.com" {
			reached <- true
			return nil
		}
		return values("K")
	})
	readable := func(pid int) string {
		out := ""
		for _, name := range []string{"environ", "mem", "maps"} {
			if f, err := os.Open(fmt.Sprintf("/proc/%d/%s", pid, name)); err == nil {
				out += name + " "
				f.Close()
			}
		}
		return out
	}
	cmd := exec.Command(ygg, "run", "K=wait.example.com", "--", "touch", "x")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	<-reached
	if got := readable(cmd.Process.Pid); got != "" {
		t.Errorf("others can read %s", got)
	}
	if b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/limits", cmd.Process.Pid)); !regexp.MustCompile(`Max core file size +0 `).Match(b) {
		t.Errorf("%s", b)
	}
	other := exec.Command("sleep", "10")
	other.Start()
	defer func() { other.Process.Kill(); other.Wait() }()
	if readable(other.Process.Pid) == "" {
		t.Skip("this system lets nobody read any other process, so there is nothing to compare with")
	}

	// head is another process than the shell whose memory it asks for.
	const look = `ulimit -Sc; ulimit -Hc; head -c 1 /proc/$$/environ | wc -c`
	for _, limit := range []string{"0", "7", "$(ulimit -Hc)"} {
		plain, _ := exec.Command("sh", "-c", "ulimit -Sc "+limit+"; exec sh -c '"+look+"'").Output()
		through := exec.Command("sh", "-c", "ulimit -Sc "+limit+`; exec "$0" run K=site.example.com -- sh -c '`+look+"'", ygg)
		got, err := through.Output()
		if string(got) != string(plain) || !strings.HasSuffix(string(got), "1\n") {
			t.Errorf("limit %s: %q, without ygg %q %v", limit, got, plain, err)
		}
	}
}

// Questions at a terminal: the words of the popup, and the four answers.
// A numeric prefix must never turn an unclear answer into "Allow once".
func TestApproveNeedsAWholeChoice(t *testing.T) {
	home(t)
	d := startDaemon(t, func(_ proto.Hello, f proto.Frame) proto.Message {
		if _, ok := f.Message.(proto.Questions); ok {
			return result(proto.Approvals{Items: []proto.Approval{{
				ID: "q", Agent: "codex", Use: "sign_in", Site: "example.org",
			}}})
		}
		return result(nil)
	})
	for _, input := range []string{"", "1.5", "1 2", "1x", "4", "+1", "01"} {
		p := atTerminal(t, ygg, "approve")
		p.waitFor("Which one? (1-3)")
		p.types(input + "\n")
		p.waitFor("one of the numbers")
		p.types("\x04") // end of input
		if p.end() == 0 {
			t.Fatalf("accepted %q or end of input: %s", input, p.screen())
		}
	}
	for _, f := range d.requests() {
		if _, ok := f.Message.(proto.Answer); ok {
			t.Fatal("sent an answer without a choice")
		}
	}
}

func TestApprove(t *testing.T) {
	home(t)
	if o := do(t, "1\n", "approve"); o.code != 1 || !strings.Contains(o.errOut, "terminal") {
		t.Errorf("without a terminal: %+v", o)
	}
	accounts := []proto.Account{{ID: "keepassxc:1", Account: "mo", Name: "One"}, {ID: "keepassxc:2", Account: "", Name: "T\x1b[2Jwo"}}
	open := []proto.Approval{
		{ID: "a1", Agent: "claude", Through: "agentsurf", Use: "sign_in", Site: "github.com", Accounts: accounts, Always: true},
		{ID: "a2", Agent: "codex", Use: "command", Site: "x.example", Program: "/usr/bin/gh", Accounts: accounts[:1], Always: true,
			Keys: []proto.Key{{Variable: "TOKEN", Field: "api-key"}, {Variable: "PW", Field: "password"}}},
		{ID: "a3", Agent: "codex", Use: "command", Site: "x.example", Program: "/usr/bin/sh", Inline: true, Accounts: accounts[:1], Keys: []proto.Key{{Variable: "U", Field: "username"}}},
		{ID: "a4", Agent: "codex", Use: "command", Site: "x.example", Program: "/home/mo/x", Replaceable: true, Accounts: accounts[:1]},
		{ID: "a5", Agent: "codex", Use: "sign_in", Site: "netlify.app", Accounts: accounts[:1]},
	}
	var mu sync.Mutex
	d := startDaemon(t, func(h proto.Hello, f proto.Frame) proto.Message {
		mu.Lock()
		defer mu.Unlock()
		switch f.Message.(type) {
		case proto.Questions:
			return result(proto.Approvals{Items: open})
		case proto.Answer:
			q := open[0]
			open = open[1:]
			switch q.ID {
			case "a4":
				return proto.NewError(proto.QuestionClosed)
			case "a5":
				return result(proto.AnswerResult{RuleError: proto.Internal})
			}
			return result(nil)
		}
		return nil
	})
	p := atTerminal(t, ygg, "approve")
	p.waitFor("claude through agentsurf wants to sign in to github.com")
	p.waitFor("agentsurf shows pages itself and is handed the password and the code.")
	p.waitFor("2  Always allow\r\n")
	p.waitFor("4  Never")
	p.waitFor("(1-4)")
	p.types("2\n")
	p.waitFor("Which account?")
	p.waitFor("1  mo (One)")
	p.types("2\n3\n") // the 3 is too early to be an answer to the next question
	for _, s := range []string{
		"codex wants to use a key for x.example", "Account: mo (One)", "- the field api-key as TOKEN", "- the login password as PW", "Program: /usr/bin/gh",
		"The agent chose this command. A web page it read may have put it up to that.", "This program can read the key. Allow only if you trust the agent with it.",
		"2  Always allow for /usr/bin/gh", "4  Never",
	} {
		p.waitFor(s)
	}
	time.Sleep(300 * time.Millisecond)
	if strings.Contains(p.screen(), "/usr/bin/sh") {
		t.Fatal("an answer typed ahead counted")
	}
	p.types("1\n")
	p.waitFor("It runs code given on the spot, so it cannot be allowed for good.")
	p.waitFor("- the user name as U")
	p.waitFor("3  Never")
	time.Sleep(100 * time.Millisecond)
	p.types("2\n")
	p.waitFor("Other programs of yours can replace this one")
	time.Sleep(100 * time.Millisecond)
	p.types("1\n")
	p.waitFor("not open any more")
	p.waitFor("shared by many owners")
	time.Sleep(100 * time.Millisecond)
	p.types("3\n")
	p.waitFor("counts this once, but it could not be saved")
	if p.end() != 0 || strings.Contains(p.screen(), "\x1b[2J") || strings.Contains(p.screen(), "Nothing is waiting") {
		t.Error(p.screen())
	}
	var got []string
	for _, f := range d.requests() {
		if a, ok := f.Message.(proto.Answer); ok {
			got = append(got, f.ID+" "+a.Decision+" "+a.AccountID)
		}
	}
	if s := strings.Join(got, ", "); s != "a1 allow_always keepassxc:2, a2 allow_once keepassxc:1, a3 refuse , a4 allow_once keepassxc:1, a5 never " {
		t.Error(s)
	}
	// Started too early, it waits.
	p = atTerminal(t, ygg, "approve")
	p.waitFor("No question is open yet. This waits for the next one.")
	mu.Lock()
	open = []proto.Approval{{ID: "a6", Agent: "claude", Use: "sign_in", Site: "late.example", Accounts: accounts[:1], Note: "Claude: not \x1bsure"}}
	mu.Unlock()
	p.waitFor("claude wants to sign in to late.example")
	p.waitFor("in spite of the automatic check: Claude: not \uFFFDsure")
	p.waitFor("(1-3)")
	time.Sleep(100 * time.Millisecond)
	p.types("1\n")
	p.waitFor("Done.")
	if p.end() != 0 {
		t.Error(p.screen())
	}
	for _, h := range d.helloed() {
		if h.Role != proto.RoleUser {
			t.Error(h)
		}
	}
}

// The real daemon and a real host under processes that have the names and
// arguments of browsers.
func TestWhichBrowserMayAnswer(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("copies bash")
	}
	dir := home(t)
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip(err)
	}
	code, _ := os.ReadFile(bash)
	for _, n := range []string{"chrome", "firefox", "somethingelse"} {
		os.WriteFile(filepath.Join(dir, n), code, 0o700)
	}
	host := `"$YGG" chrome-extension://x/`
	defer do(t, "", "stop")
	for _, c := range []struct {
		name, argv string
		env        string
		want       string
	}{
		{"ordinary", "chrome", "", `"may_answer":true`},
		{"DevTools", "chrome --remote-debugging-port=0", "", `"reason":"remote_controlled"`},
		{"pipe", "chrome --remote-debugging-pipe", "", `"reason":"remote_controlled"`},
		{"ordinary Firefox", "firefox https://x.test/--marionette", "", `"may_answer":true`},
		{"Marionette", "firefox -marionette", "", `"reason":"remote_controlled"`},
		{"environment", "firefox", "MOZ_HEADLESS=1", `"reason":"remote_controlled"`},
		{"no browser", "somethingelse", "", `"reason":"remote_controlled"`},
	} {
		words := strings.Fields(c.argv)
		// "; true" keeps bash there as the parent.
		cmd := exec.Command(filepath.Join(dir, words[0]), append([]string{"-c", host + "; true", "x"}, words[1:]...)...)
		cmd.Env = append(os.Environ(), "YGG="+ygg)
		if c.env != "" {
			cmd.Env = append(cmd.Env, c.env)
		}
		in, _ := cmd.StdinPipe()
		out, _ := cmd.StdoutPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		say := func(s string) { in.Write(append(binary.NativeEndian.AppendUint32(nil, uint32(len(s))), s...)) }
		hear := func() string {
			var n [4]byte
			io.ReadFull(out, n[:])
			b := make([]byte, binary.NativeEndian.Uint32(n[:]))
			io.ReadFull(out, b)
			return string(b)
		}
		say(`{"type":"hello","protocol":1,"role":"browser","browser":"chrome","version":"0.1.0"}`)
		welcome := hear()
		if !strings.Contains(welcome, c.want) {
			t.Errorf("%s: %s", c.name, welcome)
		}
		hear() // approvals
		say(`{"type":"put_rule","id":"r1","rule":{"agent":"claude","site":"x.example","use":"sign_in","action":"allow"}}`)
		if got := hear(); strings.Contains(got, `"rules":[{`) != strings.Contains(c.want, "true") {
			t.Errorf("%s: %s", c.name, got)
		}
		say(`{"type":"delete_rule","id":"r2","rule":{"agent":"claude","site":"x.example","use":"sign_in","action":"allow"}}`)
		hear()
		in.Close()
		cmd.Wait()
	}

	os.MkdirAll(paths.Config(), 0o700)
	os.WriteFile(filepath.Join(paths.Config(), "config.json"), []byte(`{"version":1,"answers":"terminal"}`), 0o600)
	do(t, "", "stop")
	cmd := exec.Command(filepath.Join(dir, "firefox"), "-c", host+"; true")
	cmd.Env = append(os.Environ(), "YGG="+ygg)
	hello := `{"type":"hello","protocol":1,"role":"browser","browser":"firefox","version":"0.1.0"}`
	cmd.Stdin = io.MultiReader(strings.NewReader(string(binary.NativeEndian.AppendUint32(nil, uint32(len(hello))))+hello), slowEnd{})
	if out, _ := cmd.Output(); !strings.Contains(string(out), `"reason":"terminal_only"`) {
		t.Errorf("%q", out)
	}
}

// slowEnd is an input that ends after a while.
type slowEnd struct{}

func (slowEnd) Read([]byte) (int, error) { time.Sleep(3 * time.Second); return 0, io.EOF }

// Turning the automatic check on: what it says first, and that only yes counts.
func TestAuto(t *testing.T) {
	dir := home(t)
	if o := do(t, "yes\n", "auto", "on"); o.code != 1 || !strings.Contains(o.errOut, "terminal") {
		t.Errorf("without a terminal: %+v", o)
	}
	if o := do(t, "", "auto"); o.code != 0 || !strings.Contains(o.out, "Browser sign-ins: Ask me") {
		t.Errorf("%+v", o)
	}
	for _, mode := range []string{"off", "allow", "ask"} {
		if o := do(t, "yes\n", "auto", mode); o.code != 1 || !strings.Contains(o.errOut, "terminal") {
			t.Errorf("%s without a terminal: %+v", mode, o)
		}
	}
	write(t, filepath.Join(dir, "ygg", "rules.json"), `{"version":1,"default":"ask","allow_browser_sign_ins":true}`)
	for _, cmd := range []string{"auto", "status", "rules"} {
		if o := do(t, "", cmd); o.code != 0 || !strings.Contains(o.out, "Don't ask") && !strings.Contains(o.out, "browser sign-ins are allowed") {
			t.Errorf("%s while stopped: %+v", cmd, o)
		}
	}
	claude := filepath.Join(dir, "bin", "claude")
	write(t, claude, "#!/bin/sh\n")
	os.Chmod(claude, 0o700)
	t.Setenv("PATH", filepath.Dir(claude)+":"+os.Getenv("PATH"))
	refuse := true
	d := startDaemon(t, func(h proto.Hello, f proto.Frame) proto.Message {
		if _, ok := f.Message.(proto.Auto); ok && refuse {
			return proto.NewError(proto.NotByHand)
		}
		return result(nil)
	})
	p := atTerminal(t, ygg, "auto", "on")
	p.waitFor("THIS SENDS DATA TO ANTHROPIC")
	p.waitFor("Type yes to turn it on: ")
	p.types("y\n")
	p.waitFor("Nothing was changed.")
	if p.end() != 1 || len(d.requests()) != 0 {
		t.Error(d.requests())
	}
	p = atTerminal(t, ygg, "auto", "on")
	p.waitFor("Type yes to turn it on: ")
	p.types("yes\n")
	p.waitFor("in an ordinary terminal window on this computer")
	p.end()
	refuse = false
	p = atTerminal(t, ygg, "auto", "on")
	p.waitFor("Type yes to turn it on: ")
	p.types("yes\n")
	p.waitFor("Browser sign-ins: Ask only when unsure")
	p.end()
	if m := d.requests()[1].Message; m != (proto.Auto{On: true, Command: claude}) {
		t.Errorf("%+v", m)
	}
	p = atTerminal(t, ygg, "auto", "allow")
	p.waitFor("Type yes to continue: ")
	p.types("yes\n")
	p.waitFor("Browser sign-ins: Don't ask")
	if p.end() != 0 || d.requests()[2].Message != (proto.SignIns{Mode: "allow"}) {
		t.Error(d.requests())
	}
}

// The real daemon looks at who types: a terminal that a program has made is
// refused, one of a terminal window is not.
func TestOnlyAWindowCounts(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	dir := home(t)
	defer do(t, "", "stop")
	claude := filepath.Join(dir, "bin", "claude")
	write(t, claude, `#!/bin/sh
cat > /dev/null
case "$1" in
auth) echo '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty"}';;
*) echo '{"type":"result","subtype":"success","is_error":false,"structured_output":{"kind":"ordinary","decision":"allow","reason":"x"}}';;
esac
`)
	os.Chmod(claude, 0o700)
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip(err)
	}
	code, _ := os.ReadFile(bash)
	xterm := filepath.Join(dir, "xterm") // a program with the name of a window, which is as good as one here
	os.WriteFile(xterm, code, 0o700)
	t.Setenv("PATH", filepath.Dir(claude)+":"+os.Getenv("PATH"))
	p := atTerminal(t, ygg, "auto", "on")
	p.waitFor("Type yes to turn it on: ")
	p.types("yes\n")
	p.waitFor("in an ordinary terminal window on this computer")
	p.end()
	if o := do(t, "", "auto"); !strings.Contains(o.out, "Browser sign-ins: Ask me") {
		t.Errorf("%+v", o)
	}
	t.Run("trusted window", func(t *testing.T) {
		p := atTerminal(t, xterm, "-c", `"$0" auto on; exit $?`, ygg)
		p.waitFor("Type yes to turn it on: ")
		p.types("yes\n")
		code := p.end()
		// A window launched by an agent is still an agent's window. The clean
		// CI runner must always exercise the successful path.
		if code == 1 && strings.Contains(p.screen(), "in an ordinary terminal window on this computer") && os.Getenv("CI") == "" {
			if o := do(t, "", "auto"); !strings.Contains(o.out, "Browser sign-ins: Ask me") {
				t.Fatal(o)
			}
			t.Skip("the process tree above the test window is not trusted")
		}
		if code != 0 || !strings.Contains(p.screen(), "Browser sign-ins: Ask only when unsure") {
			t.Fatal(p.screen())
		}
		if o := do(t, "", "auto"); !strings.Contains(o.out, "Browser sign-ins: Ask only when unsure") {
			t.Errorf("%+v", o)
		}
		do(t, "", "stop")
		if o := do(t, "", "auto"); !strings.Contains(o.out, "Browser sign-ins: Ask me") {
			t.Errorf("a new daemon has it on: %+v", o)
		}
	})
}
