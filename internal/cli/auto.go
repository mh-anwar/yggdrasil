package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/program"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/rules"
)

const autoHelp = `
Choose what happens when no rule covers a browser sign-in.
  ask    Ask me (default)
  allow  Don't ask (saved until you change it)
  check  Ask only when unsure (until the daemon stops)

With "check" (formerly "on"), a sign-in that no rule covers first goes to Claude Haiku, through
Claude Code and your own subscription. It allows it once, or you are asked as
usual. You are always asked:

  - the first time an agent wants anything, also through another program such as
    agentsurf. After that yes, ordinary sites that are new may be allowed, too
  - for money, government and security sites, each time
  - for email, Google and the like, health and servers, until you have said yes
    there once
  - if one of your rules says to ask, or your last answer for the site was no
  - when a command wants an API key
  - when Claude is unsure, slow, offline or out of usage

THIS SENDS DATA TO ANTHROPIC: the name of the agent, the name of the site, what
kind of browser it is in, and how often and when you said yes before. Never a
password, code, key or account name. Without this, Yggdrasil sends nothing.

KeePassXC may still ask by itself for each new entry: see its setting "Never ask
before accessing credentials". Leave it off for all connected programs.

The model stays on until "ygg auto ask", "ygg stop" or a restart of the computer.
"ygg history" shows each automatic yes with its reason. Only you can turn it on,
in a terminal window.`

func autoCmd(ctx context.Context, c *command, args []string) error {
	others, err := flags(args, func(*flag.FlagSet) {})
	if err != nil {
		return err
	}
	if len(others) > 1 {
		return usageError{"Choose ask, check or allow."}
	}
	if len(others) == 0 {
		set, err := rules.Load(paths.Rules())
		if err != nil {
			return err
		}
		on, err := autoOn(ctx)
		if err != nil {
			return err
		}
		fmt.Println("Browser sign-ins:", signInLabel(set.BrowserAllow, on))
		return nil
	}
	switch others[0] {
	case "on", "check":
	case "ask", "off", "allow":
		mode := "ask"
		if others[0] == "allow" {
			mode = "allow"
		}
		if !atTerminal() {
			return errors.New("Change browser sign-ins in your own terminal window.")
		}
		if mode == "allow" {
			fmt.Println("Any agent can sign in to any saved site in your browser, including sensitive accounts. Ask and never rules still apply. This stays on after restart.")
			discardInput()
			answer, err := ask(ctx, "Type yes to continue: ")
			if err != nil {
				return err
			}
			if answer != "yes" {
				return errors.New("Nothing was changed.")
			}
		}
		d, err := dialUser(ctx, true)
		if err != nil {
			return err
		}
		defer d.Close()
		if err = d.SignIns(ctx, mode); err != nil {
			return err
		}
		fmt.Println("Browser sign-ins:", signInLabel(mode == "allow", false))
		return nil
	default:
		return usageError{"Choose ask, check or allow."}
	}
	if !atTerminal() {
		return errors.New("Only you can turn this on, so it works only in a terminal where you type yourself, without redirecting input or output.")
	}
	claude, err := program.Resolve("claude", "")
	if err != nil {
		return errors.New("Claude Code is not installed, or not in your PATH. The automatic check needs it.")
	}
	c.help(os.Stdout)
	fmt.Printf("\nProgram: %s\n\n", line(claude))
	discardInput()
	answer, err := ask(ctx, "Type yes to turn it on: ")
	if err != nil {
		return err
	}
	if answer != "yes" {
		return errors.New("Nothing was changed. The automatic check is as it was.")
	}
	fmt.Println("Trying it once with a made-up site...")
	d, err := dialUser(ctx, true)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := d.Auto(ctx, claude); err != nil {
		return err
	}
	fmt.Println("Browser sign-ins: Ask only when unsure. To switch back, run: ygg auto ask")
	return nil
}

func autoOn(ctx context.Context) (bool, error) {
	d, err := dialUser(ctx, false)
	if errors.Is(err, proto.NewError(proto.DaemonUnavailable)) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer d.Close()
	st, err := d.Status(ctx)
	return st.Auto, err
}

func signInLabel(allow, check bool) string {
	if allow {
		return "Don't ask"
	}
	if check {
		return "Ask only when unsure"
	}
	return "Ask me"
}
