package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/mh-anwar/yggdrasil/internal/client"
	"github.com/mh-anwar/yggdrasil/internal/install"
	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/rules"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

const keepassAdvice = `Keep KeePassXC approval prompts on. Check the program and site before
allowing access. Leave "Never ask before accessing credentials" off.
It affects every connected program. Review connections under Database
Settings > Browser Integration.`

const installHelp = `
Without options it sets up the browsers and agents it finds. It needs no
administrator rights and is safe to run again.

  --browser LIST   firefox, chrome, chromium, edge, brave, or none
  --agent LIST     claude, codex, or none
  --local          install the Linux program in ~/.local/bin
  --dry-run        only show what would be done

Separate several names with commas.`

func installCmd(ctx context.Context, _ *command, args []string) error {
	var browsers, agents string
	var o install.Options
	others, err := flags(args, func(f *flag.FlagSet) {
		f.StringVar(&browsers, "browser", "", "")
		f.StringVar(&agents, "agent", "", "")
		f.BoolVar(&o.Local, "local", false, "")
		f.BoolVar(&o.DryRun, "dry-run", false, "")
	})
	if err != nil {
		return err
	}
	if len(others) > 0 {
		return usageError{fmt.Sprintf("There is nothing to do with %q here.", others[0])}
	}
	o.Browsers, o.Agents = list(browsers), list(agents)
	s, err := install.Current(say)
	if err != nil {
		return err
	}
	if err := s.Install(ctx, o); err != nil {
		if errors.Is(err, install.ErrPartly) {
			if o.DryRun {
				return errors.New("\nNothing was changed. Fix what is named above first.")
			}
			return errors.New("\nThe rest was done. Fix what is named above and run ygg install again.")
		}
		return err
	}
	if o.DryRun {
		fmt.Println("Nothing was changed.")
		return nil
	}
	if s.OS == "linux" {
		fmt.Println("Open Yggdrasil Passwords in the applications menu or run ygg open.")
		fmt.Println("Create or unlock a KeePass file. AgentSurf’s own Chromium needs no browser extension or KeePassXC.")
		if browsers != "none" {
			fmt.Println("For ordinary browser tabs only, add the extension as described in the README.")
		}
		if agents != "none" {
			fmt.Printf("For other MCP clients: %q mcp --agent NAME\n", s.Program)
		}
		return nil
	}
	fmt.Printf(`
What is left for you to do:

1. Add the Yggdrasil extension to your browser. It comes as a separate file;
   the README says how to add it.
2. Open and unlock KeePassXC, then run: ygg pair
   For 1Password or Bitwarden run instead: ygg unlock 1password, or
   ygg unlock bitwarden
3. %s

Another agent that knows MCP servers can use this command:
   "%s" mcp --agent NAME

To see how things stand, run: ygg status
`, strings.ReplaceAll(keepassAdvice, "\n", "\n   "), s.Program)
	return nil
}

func say(s string) { fmt.Println(clean(s)) }

func list(s string) []string {
	switch s {
	case "":
		return nil
	case "none":
		return []string{}
	}
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.ToLower(strings.TrimSpace(v)); v != "" {
			out = append(out, v)
		}
	}
	return out
}

const uninstallHelp = `
Your rules, the history and the connection to KeePassXC stay, for the next
time. With --purge they are deleted too, after a question.`

func uninstallCmd(ctx context.Context, _ *command, args []string) error {
	var purge bool
	others, err := flags(args, func(f *flag.FlagSet) { f.BoolVar(&purge, "purge", false, "") })
	if err != nil {
		return err
	}
	if len(others) > 0 {
		return usageError{fmt.Sprintf("There is nothing to do with %q here.", others[0])}
	}
	if purge {
		if err := confirm(ctx, "This also deletes your rules, the history and the connection to KeePassXC."); err != nil {
			return err
		}
	}
	s, err := install.Current(say)
	if err != nil {
		return err
	}
	s.Stop = stopForGood
	if err := s.Uninstall(ctx, purge); err != nil {
		if errors.Is(err, install.ErrPartly) {
			return errors.New("\nNot everything was removed. Fix what is named above and run ygg uninstall again.")
		}
		return err
	}
	fmt.Printf(`
If you used these optional connections, remove them separately:
- the extension, in your browser's list of extensions
- the connection in KeePassXC: Database > Database Settings > Browser Integration

`)
	exe, _ := os.Executable()
	nix := strings.HasPrefix(exe, "/nix/store/") && strings.Contains(exe, "-yggdrasil-passwords-") && strings.HasSuffix(exe, "/bin/ygg")
	if _, err := os.Lstat(s.Program); err == nil && !nix {
		fmt.Printf("If you installed the program manually, remove it from %s\n", clean(s.Program))
	}
	if !purge {
		fmt.Println("Your rules and history were kept. To delete them too, run: ygg uninstall --purge")
	}
	if nix {
		fmt.Println("To remove the profile package, run: nix --extra-experimental-features 'nix-command flakes' profile remove yggdrasil")
	}
	return nil
}

func stopDaemon(ctx context.Context) error {
	c, err := dialUser(ctx, false)
	if err != nil {
		return err
	}
	defer c.Close()
	return c.Stop(ctx)
}

// stopForGood returns once the daemon is gone.
func stopForGood(ctx context.Context) error {
	gone := proto.NewError(proto.DaemonUnavailable)
	err := stopDaemon(ctx)
	for range 100 {
		if errors.Is(err, gone) {
			return nil
		}
		if err != nil {
			return err
		}
		time.Sleep(50 * time.Millisecond)
		var c *client.Client
		if c, err = dialUser(ctx, false); err == nil {
			c.Close()
		}
	}
	return errors.New("it is still running")
}

const stopHelp = `
It starts again by itself when a browser or an agent needs it. 1Password and
Bitwarden then have to be unlocked again.`

func stopCmd(ctx context.Context, _ *command, args []string) error {
	if err := noArgs(args); err != nil {
		return err
	}
	err := stopDaemon(ctx)
	if errors.Is(err, proto.NewError(proto.DaemonUnavailable)) {
		fmt.Println("Yggdrasil was not running.")
		return nil
	}
	if err == nil {
		fmt.Println("Yggdrasil has stopped. It starts again when a browser or an agent needs it.")
	}
	return err
}

func disconnectCmd(_ context.Context, _ *command, args []string) error {
	if len(args) != 1 || args[0] != "agentsurf" {
		return usageError{"use ygg disconnect agentsurf"}
	}
	if err := os.Remove(paths.AgentSurf()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	fmt.Println("AgentSurf disconnected. Site-specific rules and signed-in sessions are unchanged.")
	return nil
}

func statusCmd(ctx context.Context, _ *command, args []string) error {
	if len(args) == 1 && args[0] == "--json" {
		return writeReadiness(ctx, os.Stdout)
	}
	if err := noArgs(args); err != nil {
		return err
	}
	row := func(name, format string, v ...any) { fmt.Printf("%-13s%s\n", name, clean(fmt.Sprintf(format, v...))) }
	row("Yggdrasil", "%s", Version)

	if s, err := install.Current(say); err == nil {
		names, troubles, err := s.Installed()
		switch {
		case err != nil:
			row("Installed", "%v", err)
		case len(names) == 0:
			row("Integrations", "no browser or MCP registrations")
		default:
			row("Installed", "for %s", strings.Join(names, ", "))
		}
		for _, t := range troubles {
			row("", "%s Run: ygg install", t)
		}
	}

	set, rulesErr := rules.Load(paths.Rules())
	if rulesErr != nil {
		row("Rules", "the file has a mistake, so everything is refused. Run: ygg rules")
	} else {
		v := ruleList(set)
		if v.Default == "never" {
			row("Rules", "%d, otherwise: never. Run: ygg rules", len(v.Rules))
		} else {
			row("Rules", "%d. To see them, run: ygg rules", len(v.Rules))
		}
	}

	b, err := os.ReadFile(paths.AgentSurf())
	connected := err == nil && len(b) == 64
	row("Codes", "Check an entry with ygg check-code SITE or set it up with ygg add-code SITE.")
	if connected {
		row("Connected", "AgentSurf (ygg disconnect agentsurf to forget it)")
	}
	next := func(st proto.Status) {
		access, _ := os.ReadFile(filepath.Join(paths.State(), "agent-access"))
		ready := false
		for _, p := range st.Providers {
			ready = ready || p.State == "ready"
		}
		switch {
		case st.Version != "" && st.Version != Version:
			row("Next", "Run ygg stop to retire the older background process.")
		case rulesErr != nil:
			row("Next", "Run ygg rules to find the error.")
		case string(access) == "stop":
			row("Next", "Agents are stopped. Review Access in ygg open before resuming.")
		case st.PrivateOnly:
			row("Next", "Use the extension in a private window.")
		case runtime.GOOS != "linux" || len(st.Browsers) > 0:
			row("Next", "Open the sign-in page in a connected browser and ask your agent to sign in.")
		case !ready && (st.FileAccess == "" || st.FileAccess == "off"):
			row("Next", "Run ygg open to create or unlock a KeePass file and choose agent access.")
		case !connected:
			row("Next", "Ask your agent to sign in with AgentSurf’s Chromium. Review Connect in ygg open → Requests.")
		default:
			row("Next", "Ask your agent to sign in with AgentSurf and review Requests in ygg open.")
		}
	}
	if paths.TetherEnabled() {
		row("Tether", "%s", paths.TetherStatus())
	} else {
		row("Tether", "off")
	}
	c, err := dialUser(ctx, false)
	if errors.Is(err, proto.NewError(proto.DaemonUnavailable)) {
		if set != nil && set.Default != "never" {
			row("Sign-ins", "%s (browser)", signInLabel(set.BrowserAllow, false))
		}
		row("Running", "idle. Starts on demand.")
		next(proto.Status{})
		return nil
	}
	if err != nil {
		return err
	}
	defer c.Close()
	st, err := c.Status(ctx)
	if err != nil {
		return err
	}
	if st.FileAccess != "" {
		state := "locked"
		if st.WindowOpen {
			state = "unlocked"
		}
		row("File window", "%s", state)
		row("File agents", "%s", st.FileAccess)
	}
	if st.Version != Version {
		row("Running", "yes, but as version %s. Run: ygg stop", st.Version)
	} else {
		row("Running", "yes (process %d)", st.PID)
	}
	if st.PrivateOnly {
		row("Sign-in tabs", "private only. Allow the extension in private windows and open the site there.")
	}
	if len(st.Browsers) == 0 {
		row("Browsers", "no extension connected. AgentSurf can sign in independently.")
	}
	for _, b := range st.Browsers {
		note := ""
		if b.Version != Version {
			note = ". The program is " + Version + ": update the older one"
		}
		if !b.MayAnswer {
			note += ". It cannot answer questions, by your settings or because it is under remote control: use ygg approve"
		}
		row("Browser", "%s connected, extension %s%s", b.Browser, b.Version, note)
	}
	if st.Rules.OK && set != nil && set.Default != "never" {
		row("Sign-ins", "%s (browser)", signInLabel(st.Rules.BrowserAllow, st.Auto))
	}
	for _, p := range st.Providers {
		if p.Name != "keepassxc" || len(st.Browsers) != 0 || p.State != "not_running" || runtime.GOOS != "linux" {
			row("Passwords", "%s: %s", p.Name, providerState(p))
		}
	}
	next(st)
	return nil
}

func providerState(p proto.ProviderState) string {
	keepass := p.Name == "keepassxc"
	switch p.State {
	case "ready":
		return "ready"
	case "locked":
		if keepass {
			return "locked. Unlock it in its window."
		}
		return "locked. Run: ygg unlock " + p.Name
	case "not_running":
		if keepass {
			return "not reachable. Open KeePassXC and turn on Tools > Settings > Browser Integration > Enable browser integration."
		}
		return "its program was not found. Check \"command\" in " + strings.TrimSuffix(paths.Rules(), "rules.json") + "config.json"
	case "not_paired":
		return "not connected yet. Run: ygg pair"
	}
	if p.Name == "config.json" {
		return "has a mistake, so no password manager is used. Compare it with the example in the README, then run: ygg stop"
	}
	return "does not answer as expected. Open it and check that it works by itself."
}

const pairHelp = `
Open and unlock KeePassXC first. It asks you for a name for the connection;
any name will do, for example: yggdrasil.`

func pairCmd(ctx context.Context, _ *command, args []string) error {
	others, err := flags(args, func(*flag.FlagSet) {})
	if err != nil {
		return err
	}
	provider := "keepassxc"
	if len(others) == 1 {
		provider = strings.ToLower(others[0])
	}
	if len(others) > 1 || provider != "keepassxc" {
		return usageError{"Only KeePassXC is connected this way. For 1Password or Bitwarden run: ygg unlock 1password, or ygg unlock bitwarden"}
	}
	c, err := dialUser(ctx, true)
	if err != nil {
		return err
	}
	defer c.Close()
	fmt.Println("KeePassXC now asks for a name for this connection. Type any name there, for example yggdrasil, and confirm.")
	if err := c.Pair(ctx, provider); err != nil {
		return err
	}
	fmt.Println("Connected.\n\n" + keepassAdvice)
	return nil
}

const unlockHelp = `
1Password: paste the token of a service account, which you make on
1password.com under Developer > Service accounts. It cannot open your Personal
or Private vault, so keep the agents' logins in another one.

Bitwarden: run "bw login" once before. Then enter your master password here.

What you type is not shown, not stored on disk, and forgotten when the
background process stops.`

func unlockCmd(ctx context.Context, _ *command, args []string) error {
	others, err := flags(args, func(*flag.FlagSet) {})
	if err != nil {
		return err
	}
	if len(others) != 1 {
		return usageError{"Say what to unlock: 1password or bitwarden."}
	}
	provider := strings.ToLower(others[0])
	prompt := map[string]string{
		"1password": "Service account token for 1Password (not shown): ",
		"bitwarden": "Master password of Bitwarden (not shown): ",
	}[provider]
	if prompt == "" {
		if provider == "keepassxc" {
			return errors.New("KeePassXC is unlocked in its own window.")
		}
		return usageError{"Say what to unlock: 1password or bitwarden."}
	}
	var secret vault.Secret
	if term.IsTerminal(int(os.Stdin.Fd())) { // whatever the output is
		secret, err = askHidden(ctx, prompt)
	} else {
		var b []byte
		b, err = io.ReadAll(io.LimitReader(os.Stdin, proto.MaxSecret+2))
		secret, err = secretLine([]byte(strings.TrimRight(string(b), "\r\n")), err)
	}
	if err != nil {
		return err
	}
	defer secret.Wipe()
	c, err := dialUser(ctx, true)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Unlock(ctx, provider, secret); err != nil {
		if errors.Is(err, proto.NewError(proto.BadRequest)) {
			return fmt.Errorf("%s is not set up. Add it under \"providers\" in %sconfig.json; the README shows how", provider, strings.TrimSuffix(paths.Rules(), "rules.json"))
		}
		return err
	}
	fmt.Println("Unlocked until the background process stops, at the latest when the computer restarts.")
	return nil
}

func tetherCmd(ctx context.Context, _ *command, args []string) error {
	if len(args) != 1 || args[0] != "connect" && args[0] != "disconnect" {
		return usageError{"Use ygg tether connect or ygg tether disconnect."}
	}
	if !paths.TetherSupported() {
		return errors.New("Tether needs a Linux desktop session.")
	}
	if !atTerminal() {
		return proto.NewError(proto.NotByHand)
	}
	c, err := dialUser(ctx, true)
	if err != nil {
		return err
	}
	defer c.Close()
	mode := "tether_on"
	if args[0] == "disconnect" {
		mode = "tether_off"
	}
	if _, err = c.AgentAccess(ctx, mode); err != nil {
		return err
	}
	fmt.Println(paths.TetherStatus())
	if mode == "tether_on" {
		fmt.Println("Turn on Approve codes for Yggdrasil in Tether settings. Tether asks every time.")
	}
	return nil
}
