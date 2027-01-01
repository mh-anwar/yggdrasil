package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"golang.org/x/term"

	"github.com/mh-anwar/yggdrasil/internal/vault"
)

// atTerminal reports whether a person sees and types this.
func atTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

var errStopped = exitError{130, nil}

// guard restores the terminal if the context ends during f, which goes on
// waiting for input that no longer matters.
func guard(ctx context.Context, f func() error) error {
	state, err := term.GetState(int(os.Stdin.Fd()))
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		term.Restore(int(os.Stdin.Fd()), state)
		fmt.Fprintln(os.Stderr)
		return errStopped
	}
}

// askHidden reads a line that does not show on the screen.
func askHidden(ctx context.Context, prompt string) (vault.Secret, error) {
	// Not on the standard output, which may go to a file.
	fmt.Fprint(os.Stderr, prompt)
	var b []byte
	err := guard(ctx, func() (err error) {
		b, err = term.ReadPassword(int(os.Stdin.Fd()))
		return err
	})
	if errors.Is(err, errStopped) {
		return vault.Secret{}, err
	}
	fmt.Fprintln(os.Stderr)
	if err == io.EOF {
		return vault.Secret{}, errNothing
	}
	return secretLine(b, err)
}

var errNothing = errors.New("Nothing was entered, so nothing was done.")

func secretLine(b []byte, err error) (vault.Secret, error) {
	if err != nil {
		return vault.Secret{}, err
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return vault.Secret{}, errNothing
	}
	return vault.NewSecret(b), nil
}

// ask reads a visible line.
func ask(ctx context.Context, prompt string) (string, error) {
	fmt.Print(prompt)
	var s string
	err := guard(ctx, func() (err error) {
		s, err = bufio.NewReader(os.Stdin).ReadString('\n')
		return err
	})
	if err == io.EOF {
		fmt.Println()
		return "", errNothing
	}
	return strings.TrimSpace(s), err
}

// confirm is for steps that cannot be undone. An agent running commands has no
// terminal, so it cannot get past this by accident.
func confirm(ctx context.Context, what string) error {
	if !atTerminal() {
		return errors.New("This cannot be undone, so it needs your answer: run it yourself in a terminal, without redirecting input or output.")
	}
	answer, err := ask(ctx, what+" Type yes to go on: ")
	if err != nil {
		return err
	}
	if !strings.EqualFold(answer, "yes") {
		return errors.New("Nothing was changed.")
	}
	return nil
}

// choose lets the user pick one line of a list.
func choose(ctx context.Context, title string, lines []string) (int, error) {
	fmt.Println(title)
	for i, l := range lines {
		fmt.Printf("  %d  %s\n", i+1, line(l))
	}
	for {
		answer, err := ask(ctx, fmt.Sprintf("Which one? (1-%d) ", len(lines)))
		if err != nil {
			return 0, err
		}
		if n, err := strconv.Atoi(answer); err == nil && n >= 1 && n <= len(lines) && answer == strconv.Itoa(n) {
			return n - 1, nil
		}
		fmt.Println("Please type one of the numbers.")
	}
}

// showOnce shows text on the terminal's second screen until Enter, and leaves
// nothing of it behind.
func showOnce(ctx context.Context, text func(w io.Writer)) error {
	defer enableEscapes()()
	var b bytes.Buffer
	b.WriteString("\x1b[?1049h\x1b[2J\x1b[H")
	text(&b)
	os.Stdout.Write(b.Bytes())
	clear(b.Bytes())
	defer os.Stdout.WriteString("\x1b[2J\x1b[3J\x1b[H\x1b[?1049l")
	_, err := ask(ctx, "\nPress Enter when you are done. This page is then wiped. ")
	return err
}
