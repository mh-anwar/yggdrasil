// Package notify tells the user on their desktop that a question is open, for
// when no browser with the extension can. On Linux only, with the programs of
// the desktop; elsewhere it does nothing.
package notify

import "context"

// Question shows a notification until ctx ends, or not at all. Its button
// opens the window or, in terminal-only mode, a terminal. text holds only names that Yggdrasil
// has checked, and no secret.
func Question(ctx context.Context, title, text, program string, terminalOnly bool) {
	question(ctx, title, text, program, terminalOnly)
}
