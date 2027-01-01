package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/proto"
)

const approveHelp = `
When an agent asks for something that needs your answer, the question is open
for two minutes. It shows in the Yggdrasil extension and here. Use this where no
browser can answer: none is open, or it is under remote control, as the browsers
of some agent tools are.

If nothing is open yet, it waits for the next question, for up to ten minutes.
To stop it, press Ctrl-C.

It works only in a terminal window where you type yourself.`

const (
	approveWait = 10 * time.Minute
	approveLook = time.Second
)

func approveCmd(ctx context.Context, _ *command, args []string) error {
	if err := noArgs(args); err != nil {
		return err
	}
	if !atTerminal() {
		return errors.New("Only you can answer, so this works only in a terminal where you type yourself, without redirecting input or output.")
	}
	c, err := dialUser(ctx, true)
	if err != nil {
		return err
	}
	defer c.Close()
	began := time.Now()
	for n, waiting := 0, false; ; {
		open, err := c.Questions(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return errStopped
			}
			return err
		}
		if len(open) == 0 {
			if n > 0 {
				return nil
			}
			if !waiting {
				waiting = true
				fmt.Println("No question is open yet. This waits for the next one. To stop, press Ctrl-C.")
			}
			if time.Since(began) > approveWait {
				fmt.Println("No question came in ten minutes.")
				return nil
			}
			select {
			case <-time.After(approveLook):
			case <-ctx.Done():
				return errStopped
			}
			continue
		}
		if waiting && n == 0 {
			fmt.Println()
		}
		n++
		m, err := decide(ctx, open[0], len(open))
		if err != nil {
			return err
		}
		ruleError, err := c.Answer(ctx, open[0].ID, m)
		switch {
		case errors.Is(err, proto.NewError(proto.QuestionClosed)):
			fmt.Println(forUser[proto.QuestionClosed])
		case err != nil:
			return err
		case ruleError != "":
			fmt.Println("Your answer counts this once, but it could not be saved as a rule. " + explain(proto.NewError(ruleError)))
		default:
			fmt.Println("Done.")
		}
		fmt.Println()
	}
}

// decide shows one question in the words of the extension's popup.
func decide(ctx context.Context, q proto.Approval, waiting int) (proto.Answer, error) {
	if waiting > 1 {
		fmt.Printf("%d questions are waiting. This is the first.\n\n", waiting)
	}
	fmt.Print(describe(q))
	type choice struct{ text, decision string }
	choices := []choice{{"Allow once", "allow_once"}}
	if q.Always {
		always := "Always allow"
		if q.Use == "command" {
			always += " for " + line(q.Program)
		}
		choices = append(choices, choice{always, "allow_always"})
	}
	choices = append(choices, choice{"Not now", "refuse"}, choice{"Never", "never"})
	if q.Use == "connect" {
		choices = []choice{{"Connect", "connect"}, {"Not now", "refuse"}}
	}
	if q.Use == "action" {
		choices = []choice{{"Allow once", "allow_once"}, {"Refuse", "refuse"}}
	}
	var lines []string
	for _, c := range choices {
		lines = append(lines, c.text)
	}
	discardInput() // what was typed before the question showed is no answer to it
	n, err := choose(ctx, "\nYour answer:", lines)
	if err != nil {
		return proto.Answer{}, err
	}
	m := proto.Answer{Decision: choices[n].decision}
	if strings.HasPrefix(m.Decision, "allow") && len(q.Accounts) > 0 {
		pick := 0
		if len(q.Accounts) > 1 {
			lines = nil
			for _, a := range q.Accounts {
				lines = append(lines, accountName(a))
			}
			if pick, err = choose(ctx, "Which account?", lines); err != nil {
				return proto.Answer{}, err
			}
		}
		m.AccountID = q.Accounts[pick].ID
	}
	return m, nil
}

func accountName(a proto.Account) string {
	switch {
	case a.Account == "" && a.Name == "":
		return "no user name"
	case a.Account == "":
		return line(a.Name)
	case a.Name == "":
		return line(a.Account)
	}
	return line(a.Account) + " (" + line(a.Name) + ")"
}

func describe(q proto.Approval) string {
	if q.Use == "action" {
		return fmt.Sprintf("%s through AgentSurf requests one action while signed in to %s.\n%s\n", line(q.Agent), line(q.Site), line(q.Detail))
	}
	if q.Use == "connect" {
		return "Connect AgentSurf to Yggdrasil? It will be given passwords in order to fill them in.\nOnly connect if you just started AgentSurf. This installation will follow your browser sign-in setting for all agents.\n"
	}
	var b strings.Builder
	say := func(format string, v ...any) { fmt.Fprintf(&b, format+"\n", v...) }
	agent, host := line(q.Agent), line(q.Site)
	if q.Through != "" {
		agent += " through " + line(q.Through)
	}
	if q.Use == "command" {
		say("%s wants to use a key for %s", agent, host)
	} else {
		say("%s wants to sign in to %s", agent, host)
	}
	if len(q.Accounts) == 1 {
		say("Account: %s", accountName(q.Accounts[0]))
	}
	if q.Through != "" {
		say("%s shows pages itself and is handed the password and the code. Allow only if you trust it like a browser.", line(q.Through))
	}
	if q.Use == "command" {
		say("It gets:")
		for _, k := range q.Keys {
			what := map[string]string{"password": "the login password", "username": "the user name"}[k.Field]
			if what == "" {
				what = "the field " + line(k.Field)
			}
			say("  - %s as %s", what, line(k.Variable))
		}
		say("Program: %s", line(q.Program))
		say("The agent chose this command. A web page it read may have put it up to that.")
		say("This program can read the key. Allow only if you trust the agent with it.")
	}
	if q.Note != "" {
		say("Why you are asked in spite of the automatic check: %s", line(q.Note))
	}
	switch {
	case q.Always:
	case q.Inline:
		say("It runs code given on the spot, so it cannot be allowed for good.")
	case q.Replaceable:
		say("Other programs of yours can replace this one, so it cannot be allowed for good.")
	default:
		say("Another rule asks every time, or this address is shared by many owners, so it cannot be allowed for good.")
	}
	return b.String()
}
