package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/mh-anwar/yggdrasil/internal/program"
	"github.com/mh-anwar/yggdrasil/internal/proto"
)

const autoHelp = `
With "on", a sign-in that no rule covers first goes to Claude Haiku, through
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
before accessing credentials". That setting counts for every program connected to
KeePassXC, so turn it on only if you trust them all.

It stays on until "ygg auto off", "ygg stop" or a restart of the computer.
"ygg history" shows each automatic yes with its reason. Only you can turn it on,
in a terminal window.`

func autoCmd(ctx context.Context, c *command, args []string) error {
	others, err := flags(args, func(*flag.FlagSet) {})
	if err != nil {
		return err
	}
	if len(others) > 1 || len(others) == 1 && others[0] != "on" && others[0] != "off" {
		return usageError{"Say on or off, or nothing to see which it is."}
	}
	if len(others) == 0 {
		on, err := autoOn(ctx)
		if err != nil {
			return err
		}
		if on {
			fmt.Println("The automatic check is on. To turn it off, run: ygg auto off")
		} else {
			fmt.Println("The automatic check is off. To turn it on, run: ygg auto on")
		}
		return nil
	}
	if others[0] == "off" {
		d, err := dialUser(ctx, false)
		if err == nil {
			defer d.Close()
			err = d.Auto(ctx, "")
		}
		if err != nil && !errors.Is(err, proto.NewError(proto.DaemonUnavailable)) {
			return err
		}
		fmt.Println("The automatic check is off. You are asked about everything that no rule covers.")
		return nil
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
	fmt.Println("It works, and is on now. To turn it off, run: ygg auto off")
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
