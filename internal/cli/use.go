package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/client"
	"github.com/mh-anwar/yggdrasil/internal/history"
	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/program"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/rules"
	"github.com/mh-anwar/yggdrasil/internal/run"
	"github.com/mh-anwar/yggdrasil/internal/site"
)

const runHelp = `
Each NAME becomes a variable in the environment of the command. Its value is
the password of the entry for that site, or the field after the #. The values
are taken out of what the command prints.

  ygg run GH_TOKEN=github.com#api-key -- gh repo list
  ygg run KEY=work@example.com@api.example.com -- ./deploy.sh

The second form picks one of several accounts. The rules for agent "terminal"
apply, or for the one named with --agent. The exit code is that of the command,
or 125 if it was not started.

A rule can allow a program for good, but not a shell, an interpreter or a
program that starts others: those are asked about every time.`

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func runCmd(ctx context.Context, _ *command, args []string) error {
	refuse := func(err error) error { return exitError{exitRefused, err} }
	i := slices.Index(args, "--")
	argv := []string(nil)
	if i >= 0 {
		args, argv = args[:i], args[i+1:]
	}
	agent := "terminal"
	names, err := flags(args, func(f *flag.FlagSet) { f.StringVar(&agent, "agent", agent, "") })
	if err != nil {
		return err
	}
	if len(argv) == 0 || argv[0] == "" {
		return usageError{"The command to run is missing. Put it at the end, after two dashes."}
	}
	if !proto.ValidAgent(agent) {
		return refuse(errAgentName)
	}
	if len(names) == 0 {
		return usageError{"Name at least one variable, such as TOKEN=github.com."}
	}
	if len(names) > proto.MaxSecrets {
		return usageError{fmt.Sprintf("At most %d variables are possible.", proto.MaxSecrets)}
	}
	path, err := program.Resolve(argv[0], "")
	if err != nil { // before anybody is asked for a key
		r, _ := run.NotStarted(err, os.Stderr)
		return exitError{r.ExitCode, nil}
	}
	q := proto.SecretsRequest{Program: path, Inline: program.Inline(path), Replaceable: program.Replaceable(path), Secrets: map[string]proto.SecretRef{}}
	for _, n := range names {
		name, ref, err := parseRef(n)
		if err != nil {
			return err
		}
		if _, twice := q.Secrets[name]; twice {
			return usageError{fmt.Sprintf("%s is named twice.", name)}
		}
		q.Secrets[name] = ref
	}
	c, err := client.Dial(ctx, client.Options{Role: proto.RoleAgent, Agent: agent, Version: Version})
	if err != nil {
		return refuse(err)
	}
	secrets, err := c.Secrets(ctx, q)
	c.Close()
	if err != nil {
		var e *proto.Error
		if errors.As(err, &e) && e.Code == proto.AmbiguousAccount && len(e.Accounts) > 0 {
			return refuse(errors.New(pickAccount(e.Accounts)))
		}
		return refuse(err)
	}
	defer func() {
		for _, v := range secrets {
			v.Wipe()
		}
	}()
	r, err := run.Run(ctx, run.Spec{Program: path, Argv: argv, Stdin: os.Stdin, Secrets: secrets}, os.Stdout, os.Stderr)
	if ctx.Err() != nil {
		return errStopped
	}
	if err != nil {
		var e *proto.Error
		if !errors.As(err, &e) {
			err = fmt.Errorf("%s could not be started: check that the program exists and may be run", argv[0])
		}
		return refuse(err)
	}
	if r.ExitCode != 0 {
		return exitError{r.ExitCode, nil}
	}
	return nil
}

// pickAccount shows what to type before the site. Entries can have the same
// user name, and then only the id tells them apart.
func pickAccount(accounts []proto.Account) string {
	seen := map[string]int{}
	for _, a := range accounts {
		seen[strings.ToLower(a.Account)]++
	}
	text := forUser[proto.AmbiguousAccount] + " choose one by writing it before the site, like NAME=account@site."
	for _, a := range accounts {
		pick := a.Account
		if pick == "" || seen[strings.ToLower(pick)] > 1 || strings.ContainsAny(pick, "/#") {
			pick = a.ID
		}
		text += fmt.Sprintf("\n  %s@...  for entry %q in %s", line(pick), line(a.Name), line(a.Vault))
	}
	return text
}

// parseRef reads NAME=[account@]site[#field].
func parseRef(s string) (string, proto.SecretRef, error) {
	name, value, ok := strings.Cut(s, "=")
	if !ok || !envName.MatchString(name) {
		return "", proto.SecretRef{}, usageError{"One of the variables is not of the form NAME=site. A name has letters, digits and underscores."}
	}
	var r proto.SecretRef
	r.URL = value
	if i := strings.LastIndexByte(value, '#'); i >= 0 {
		r.URL, r.Field = value[:i], value[i+1:]
	}
	// An @ after a slash belongs to the address.
	if i := strings.LastIndexByte(r.URL, '@'); i >= 0 && !strings.Contains(r.URL[:i], "/") {
		r.Account, r.URL = r.URL[:i], r.URL[i+1:]
		if r.Account == "" {
			r.URL = ""
		}
	}
	if r.URL == "" || strings.HasSuffix(value, "#") {
		return "", proto.SecretRef{}, usageError{fmt.Sprintf("%s names no site or an empty field.", name)}
	}
	// What does not look like a site may be the key itself, so the message
	// does not repeat it.
	if page, err := site.Named(r.URL); err == nil && !page.Known() || err == site.ErrInvalid {
		return "", proto.SecretRef{}, usageError{fmt.Sprintf("What %s stands for is not a site, such as github.com. Type the site the key belongs to, never the key itself.", name)}
	}
	return name, r, nil
}

const rulesHelp = `
Rules are changed in the Yggdrasil extension: click its button in the browser.
"Always allow" and "Never" in ygg approve make rules, too. Use ygg auto to change the
default for browser sign-ins. You can also edit the file
yourself, for example to take a rule back.

Of all rules that fit, the strictest wins: never, then ask, then allow.`

type ruleFile struct {
	Default string       `json:"default"`
	Rules   []proto.Rule `json:"rules"`
}

func ruleList(s *rules.Set) (f ruleFile) {
	json.Unmarshal(s.JSON(), &f) // just written by the same program
	return f
}

func rulesCmd(_ context.Context, _ *command, args []string) error {
	if err := noArgs(args); err != nil {
		return err
	}
	path := paths.Rules()
	set, err := rules.Load(path)
	if err != nil {
		return fmt.Errorf("The rules file has a mistake, so everything is refused until it is fixed.\n  File: %s\n  %v", path, detail(err))
	}
	f := ruleList(set)
	if len(f.Rules) > 0 {
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "AGENT\tSITE\tFOR\tRULE")
		loose := false
		for _, r := range f.Rules {
			use := map[string]string{"sign_in": "signing in", "command": "commands", "code": "authenticator codes", "*": "everything"}[r.Use]
			if r.Program != "" {
				use = "the command " + line(r.Program)
				if r.Action == "allow" && program.Replaceable(r.Program) {
					use += " (!)"
					loose = true
				}
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", through(r), star(r.Site, "every site"), use, r.Action)
		}
		w.Flush()
		if loose {
			fmt.Println("\n(!) Any program of yours, and so any agent that can write files, can put\nsomething else in the place of this one and get the key that way.")
		}
		fmt.Println("\nIf several rules fit, the strictest wins: never, then ask, then allow.")
	}
	if f.Default == "never" {
		fmt.Println("Whatever no rule covers is refused.")
	} else if set.BrowserAllow {
		fmt.Println("Without a rule, browser sign-ins are allowed. Other requests still ask.")
	} else {
		fmt.Println("Whatever no rule covers, you are asked about in the browser.")
	}
	fmt.Printf("To change rules, click the Yggdrasil button in your browser, or edit %s\n", clean(path))
	return nil
}

func through(r proto.Rule) string {
	who := star(r.Agent, "every agent")
	if r.Through != "" {
		who += " through " + line(r.Through)
	}
	return who
}

func star(s, all string) string {
	if s == "*" {
		return all
	}
	return line(s)
}

// detail keeps what a non-proto error says; a coded one has a text of its own.
func detail(err error) string {
	var e *proto.Error
	if errors.As(err, &e) {
		return e.Message
	}
	return err.Error()
}

const historyHelp = `
The newest use is at the bottom. It is kept only on this computer and holds no
passwords. With --clear all of it is deleted, after a question.`

func historyCmd(ctx context.Context, _ *command, args []string) error {
	var wipe bool
	others, err := flags(args, func(f *flag.FlagSet) { f.BoolVar(&wipe, "clear", false, "") })
	if err != nil {
		return err
	}
	if len(others) > 0 {
		return usageError{fmt.Sprintf("There is nothing to do with %q here.", others[0])}
	}
	if wipe {
		if err := confirm(ctx, "This deletes the whole history."); err != nil {
			return err
		}
		if err := history.Clear(); err != nil {
			return err
		}
		fmt.Println("The history is empty now.")
		return nil
	}
	n := 0
	err = history.Read(func(b []byte) bool {
		n++
		_, err := fmt.Println(historyLine(b))
		return err == nil && ctx.Err() == nil
	})
	if err == nil && n == 0 {
		fmt.Println("No agent has used anything yet.")
	}
	return err
}

var outcomes = map[string]string{
	"signed_in": "signed in", "needs_code": "stopped, you had to enter the code", "needs_user": "stopped, you had to go on",
	"failed": "failed", "released": "allowed", "changed": "changed", "stored": "stored", "paired": "connected", "unlocked": "unlocked",
	proto.DeniedByRule: "refused by a rule", proto.RefusedByUser: "refused by you", proto.NoAnswer: "refused, because you did not answer in time",
	proto.RulesInvalid: "refused, the rules file has a mistake",
}

func historyLine(b []byte) string {
	var u history.Entry
	json.Unmarshal(b, &u) // checked by the time, which every line has
	when, err := time.Parse(time.RFC3339, u.Time)
	if err != nil {
		return "(a line that cannot be read)"
	}
	who, what, out := u.Agent, "", outcomes[u.Outcome]
	switch u.Use {
	case "sign_in":
		what = "sign in to " + u.Site
	case "command":
		what = "run " + u.Program
		if u.Inline {
			what += ", which runs what it is given,"
		}
		what += " with " + strings.Join(u.Names, ", ") + " from " + u.Site
	case "rules":
		who, what = "you", "rules"
		if u.Rule != nil {
			what += ": " + u.Rule.Action + " " + through(*u.Rule) + " on " + star(u.Rule.Site, "every site") + " (" + strings.TrimSpace(u.Rule.Use+" "+u.Rule.Program) + ")"
		}
		if u.Via != "browser" {
			who, what = "someone", "rules file" // the daemon sees that, but not who
		} else if u.Removed {
			out = "deleted"
		}
	case "sign_ins":
		who, what, out = "you", "browser sign-ins", signInLabel(u.Outcome == "allow", false)
	case "auto":
		who, what, out = "you", "automatic check", "turned "+u.Outcome
	case "add_code":
		who, what = "you", "authenticator code for "+u.Site
	case "check_code":
		who, what = "you", "check authenticator for "+u.Site
		if u.Vault != "" {
			what += " in " + u.Vault
		}
	default:
		if who == "" {
			who = "you"
		}
		what = u.Use + " " + u.Vault // pair and unlock
	}
	if u.Account != "" {
		what += " as " + u.Account
	}
	if u.Entry != "" {
		what += " (" + u.Entry + ")"
	}
	if u.Browser != "" {
		what += " in " + u.Browser
	}
	if out == "" {
		out = strings.ReplaceAll(u.Outcome, "_", " ")
	}
	if u.Reason != "" {
		out += " (" + strings.ReplaceAll(u.Reason, "_", " ") + ")"
	}
	if u.CodeUsed {
		out += ", with a code"
	}
	switch {
	case u.Decision == "model":
		out += ", allowed by the automatic check"
	case u.Decision != "asked" || u.Outcome == proto.RefusedByUser:
	case u.Answer == "yes":
		out += ", you said yes"
	case u.Waited > 0:
		out += fmt.Sprintf(" (the question was open for %d seconds)", u.Waited)
	case u.Outcome != proto.NoAnswer: // written by an older version
		out += ", you were asked"
	}
	if u.Check != "" {
		out += " [" + u.Check + "]"
	}
	return line(fmt.Sprintf("%s  %-10s %s: %s", when.Local().Format("2006-01-02 15:04"), who, strings.TrimSpace(what), out))
}
