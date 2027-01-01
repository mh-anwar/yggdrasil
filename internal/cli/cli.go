// Package cli chooses the role of the process and holds the commands a person
// types: docs/ARCHITECTURE.md sections 1 and 11.4.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/mh-anwar/yggdrasil/internal/client"
	"github.com/mh-anwar/yggdrasil/internal/daemon"
	"github.com/mh-anwar/yggdrasil/internal/harden"
	"github.com/mh-anwar/yggdrasil/internal/mcpserver"
	"github.com/mh-anwar/yggdrasil/internal/nativehost"
	"github.com/mh-anwar/yggdrasil/internal/proto"
)

// Version of the program and of the extension built with it.
const Version = "0.1.0"

// Exit codes besides those of a command under ygg run.
const (
	exitFailed  = 1
	exitUsage   = 2
	exitRefused = 125 // ygg run did not start the command
)

type command struct {
	name, args, short string
	long              string
	run               func(ctx context.Context, c *command, args []string) error
}

// usageError is a mistake in the command line.
type usageError struct{ text string }

func (e usageError) Error() string { return e.text }

// exitError carries an exit code; its text is empty if all was said.
type exitError struct {
	code int
	err  error
}

func (e exitError) Error() string {
	if e.err == nil {
		return ""
	}
	return explain(e.err)
}

var commands []*command

func init() { // not a literal, since help refers back to the list
	commands = []*command{
		{"open", "", "open the password window on Linux", "Open or create a KeePass 4 file on the desktop.", openWindow},
		{"install", "[--browser LIST] [--agent LIST] [--dry-run]", "connect your browsers and agents with Yggdrasil", installHelp, installCmd},
		{"uninstall", "[--purge]", "take back what install did", uninstallHelp, uninstallCmd},
		{"doctor", "[--json]", "check setup files offline and suggest repairs", "Checks installation records, configuration and rules. Starts no services and changes no settings. Use status for live connections.", doctorCmd},
		{"status", "[--json]", "show what works and what to do next", "Use --json for a local sign-in readiness check. It does not start the background process.", statusCmd},
		{"agents", "status|stop|allow", "stop agent sign-ins and key requests and clear AgentSurf profiles, or allow new requests", "", agentsCmd},
		{"tether", "connect|disconnect", "ask in Tether for each phone code", "", tetherCmd},
		{"disconnect", "agentsurf", "forget the approved AgentSurf installation", "", disconnectCmd},
		{"pair", "[keepassxc]", "connect to KeePassXC, once", pairHelp, pairCmd},
		{"unlock", "<1password|bitwarden>", "unlock 1Password or Bitwarden until the computer restarts", unlockHelp, unlockCmd},
		{"add-code", "<site> [--account NAME] [--image FILE]", "move an authenticator code from your phone", addCodeHelp, addCodeCmd},
		{"check-code", "<site> [--account NAME]", "check whether your password manager can supply a code", checkCodeHelp, checkCodeCmd},
		{"run", "[--agent NAME] NAME=<site>[#field] ... -- command", "run a command with API keys", runHelp, runCmd},
		{"approve", "", "answer the questions of agents here instead of in the browser", approveHelp, approveCmd},
		{"auto", "[ask|check|allow]", "choose when to ask about browser sign-ins", autoHelp, autoCmd},
		{"rules", "", "show what agents may do, and check the rules file", rulesHelp, rulesCmd},
		{"history", "[--clear]", "show what agents did", historyHelp, historyCmd},
		{"stop", "", "stop the background process", stopHelp, stopCmd},
		{"version", "", "show the version", "", func(context.Context, *command, []string) error {
			fmt.Println("ygg " + Version)
			return nil
		}},
	}
}

// Main runs one process of any role and returns its exit code.
func Main(args []string) int {
	harden.Process()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if nativehost.Started(args) {
		if nativehost.Run(ctx, os.Stdin, os.Stdout, client.DialRaw) != nil {
			return exitFailed
		}
		return 0
	}
	if len(args) == 0 {
		usage(os.Stdout)
		return 0
	}
	name, rest := args[0], args[1:]
	var err error
	switch name {
	case "surface":
		return surface(ctx, rest)
	case "daemon":
		err = daemon.Run(ctx, Version)
	case "mcp":
		err = mcpCmd(ctx, rest)
	case "help", "-h", "--help":
		if len(rest) == 1 && find(rest[0]) != nil {
			find(rest[0]).help(os.Stdout)
		} else {
			usage(os.Stdout)
		}
	case "--version", "-v":
		fmt.Println("ygg " + Version)
	default:
		c := find(name)
		if c == nil {
			fmt.Fprintf(os.Stderr, "ygg has no command %q. To see all of them, run: ygg help\n", clean(name))
			return exitUsage
		}
		err = c.run(ctx, c, rest)
		if errors.Is(err, flag.ErrHelp) {
			c.help(os.Stdout)
			return 0
		}
		var u usageError
		if errors.As(err, &u) {
			fmt.Fprintf(os.Stderr, "%s\nUse it like this: ygg %s %s\nMore: ygg help %s\n", clean(u.text), c.name, c.args, c.name)
			if c.name == "run" {
				return exitRefused
			}
			return exitUsage
		}
	}
	if err == nil {
		return 0
	}
	code := exitFailed
	var e exitError
	if errors.As(err, &e) {
		code = e.code
	}
	if text := explain(err); text != "" {
		fmt.Fprintln(os.Stderr, text)
	}
	return code
}

func find(name string) *command {
	i := slices.IndexFunc(commands, func(c *command) bool { return c.name == name })
	if i < 0 {
		return nil
	}
	return commands[i]
}

func usage(w io.Writer) {
	fmt.Fprint(w, "Yggdrasil lets AI agents sign in and use API keys from your password manager\nwithout seeing them.\n\n")
	for _, c := range commands {
		fmt.Fprintf(w, "  ygg %-10s %s\n", c.name, c.short)
	}
	fmt.Fprint(w, "\nNew here? Run: ygg install\nMore about one command: ygg help <command>\n")
}

func (c *command) help(w io.Writer) {
	fmt.Fprintf(w, "ygg %s %s\n\n%s.\n", c.name, c.args, strings.ToUpper(c.short[:1])+c.short[1:])
	if c.long != "" {
		fmt.Fprintf(w, "\n%s\n", strings.TrimSpace(c.long))
	}
}

// flags parses options that may stand before or after the other arguments,
// and returns those.
func flags(args []string, define func(*flag.FlagSet)) ([]string, error) {
	f := flag.NewFlagSet("", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	define(f)
	var others []string
	for {
		if err := f.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, usageError{"This option is not right: " + err.Error()}
		}
		if f.NArg() == 0 {
			return others, nil
		}
		others = append(others, f.Arg(0))
		args = f.Args()[1:]
	}
}

func noArgs(args []string) error {
	others, err := flags(args, func(*flag.FlagSet) {})
	if err == nil && len(others) > 0 {
		err = usageError{fmt.Sprintf("There is nothing to do with %q here.", others[0])}
	}
	return err
}

func mcpCmd(ctx context.Context, args []string) error {
	agent := "unnamed"
	others, err := flags(args, func(f *flag.FlagSet) { f.StringVar(&agent, "agent", agent, "") })
	if err != nil || len(others) > 0 {
		return exitError{exitUsage, errors.New("Use it like this: ygg mcp [--agent NAME]")}
	}
	if !proto.ValidAgent(agent) {
		return exitError{exitUsage, errAgentName}
	}
	s := mcpserver.Server{Version: Version, Dial: func(ctx context.Context) (mcpserver.Daemon, error) {
		c, err := client.Dial(ctx, client.Options{Role: proto.RoleAgent, Agent: agent, Version: Version})
		if err != nil {
			return nil, err // not c, which would be a nil inside an interface
		}
		return c, nil
	}}
	if err := s.Serve(ctx, os.Stdin, os.Stdout); ctx.Err() == nil {
		return err
	}
	return errStopped
}

var errAgentName = errors.New("The name of an agent may have small letters, digits, dots, dashes and underscores, at most 64, and starts with a letter or digit.")

func dialUser(ctx context.Context, start bool) (*client.Client, error) {
	return client.Dial(ctx, client.Options{Role: proto.RoleUser, Version: Version, NoStart: !start})
}

func openWindow(ctx context.Context, _ *command, args []string) error {
	if len(args) != 0 {
		return usageError{"open takes no arguments"}
	}
	c, err := dialUser(ctx, true)
	if err != nil {
		return err
	}
	defer c.Close()
	if err = c.OpenWindow(ctx); err != nil {
		return errors.New("Could not open the password window. Use a Linux desktop with GTK 3 and start the daemon in that session.")
	}
	return nil
}

func agentsCmd(ctx context.Context, _ *command, args []string) error {
	if len(args) != 1 || args[0] != "stop" && args[0] != "allow" && args[0] != "status" {
		return usageError{"Use ygg agents status, stop or allow."}
	}
	c, err := dialUser(ctx, true)
	if err != nil {
		return err
	}
	defer c.Close()
	state, err := c.AgentAccess(ctx, args[0])
	if err != nil {
		return err
	}
	if state.Stopped {
		fmt.Println("Agent sign-ins and key requests stopped. Websites may still have active sessions. Use ygg agents allow to allow new requests.")
	} else {
		fmt.Println("Agent sign-ins and key requests are enabled. Site rules still apply.")
	}
	return nil
}
