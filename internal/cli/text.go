package cli

import (
	"errors"
	"strings"
	"unicode"

	"github.com/mh-anwar/yggdrasil/internal/proto"
)

// clean takes out control characters, so that a name from a password manager
// or a site cannot play tricks with the terminal.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || unicode.IsPrint(r) {
			return r
		}
		return '\uFFFD'
	}, s)
}

// line is clean for text that has to stay on its line.
func line(s string) string {
	return strings.NewReplacer("\n", " ", "\t", " ").Replace(clean(s))
}

// forUser says to a person what the texts in package proto say to an agent,
// and what to do next.
var forUser = map[string]string{
	proto.BadRequest:        "Yggdrasil did not understand this. Check what you typed; ygg help shows how each command is used.",
	proto.VersionMismatch:   "An older or newer Yggdrasil is still running in the background. Run: ygg stop. Then try again.",
	proto.DaemonUnavailable: "The background process of Yggdrasil could not be reached or started. Run ygg stop and try again. If that does not help, ygg daemon in a second terminal shows whether it can run at all.",
	proto.Internal:          "Something went wrong inside Yggdrasil. Run ygg stop, then try again.",
	proto.Cancelled:         "Cancelled.",
	proto.NoSiteAccess:      "The extension may not use this site. Click its button in the browser to allow it.",
	proto.NotHTTPS:          "Only addresses with https, or on this computer (localhost), can be used.",
	proto.NoEntry:           "Your password manager has no entry for this site. Make one with this address first, and check the spelling of the site.",
	proto.NoField:           "The entry has no such field. In KeePassXC, an extra field must be an additional attribute whose name starts with \"KPH: \". Codes cannot be used here.",
	proto.DeniedByRule:      "Your rules do not allow this. To see them, run: ygg rules",
	proto.RefusedByUser:     "You refused this in the browser.",
	proto.NoAnswer:          "Nobody answered the question, so this was refused. Questions appear in the Yggdrasil extension in your browser, and in a second terminal with: ygg approve, which waits for the next one",
	proto.RemoteControlled:  "This browser is under remote control, so it cannot answer questions. Run: ygg approve",
	proto.TerminalOnly:      "Your settings allow answers only in a terminal. Run: ygg approve",
	proto.QuestionClosed:    "This question is not open any more. The agent gave up, or two minutes have passed.",
	proto.NotByHand:         "This works only where you type yourself: in an ordinary terminal window on this computer. It does not work inside an agent, tmux, screen or the terminal of an editor, since an agent could type there. Answers also work over ssh.",
	proto.NoJudge:           "Claude Code gave no usable answer, so the automatic check stays off. It has to be installed and signed in with your Claude subscription. To see that, run: claude auth status",
	proto.RulesInvalid:      "The rules file has a mistake, so everything is refused until it is fixed. To see the mistake, run: ygg rules",
	proto.VaultNotRunning:   "The password manager is not running, or it does not let other programs connect. For KeePassXC: open it, then turn on Tools > Settings > Browser Integration > Enable browser integration.",
	proto.VaultNotPaired:    "Yggdrasil is not connected to KeePassXC yet. Run: ygg pair",
	proto.VaultLocked:       "The password manager is locked. Unlock KeePassXC in its window. For 1Password or Bitwarden run: ygg unlock 1password, or ygg unlock bitwarden",
	proto.VaultTimeout:      "The password manager did not answer in 30 seconds. Look for a question in its own window, answer it, then try again.",
	proto.VaultError:        "The password manager refused. If this was a password or token, check that it is right and try again.",
	proto.SecretTooShort:    "This value has fewer than 4 characters. It could not be hidden safely in the output, so the command was not run.",
	proto.CodeExists:        "The entry already has an authenticator code, and Yggdrasil does not replace it. If you want a new one, delete the old one in your password manager first.",
	proto.AmbiguousAccount:  "Several accounts fit this site:",
}

// explain turns any error into words for the person at the terminal.
func explain(err error) string {
	var exit exitError
	if errors.As(err, &exit) {
		if exit.err == nil {
			return ""
		}
		err = exit.err
	}
	var e *proto.Error
	if !errors.As(err, &e) {
		return clean(err.Error())
	}
	text := forUser[e.Code]
	if text == "" {
		text = e.Message
	}
	for _, a := range e.Accounts {
		text += "\n  " + accountLine(a)
	}
	return clean(text)
}

func accountLine(a proto.Account) string {
	s := line(a.Account)
	if s == "" {
		s = "(no user name)"
	}
	return s + "  in entry \"" + line(a.Name) + "\", " + line(a.Vault)
}
