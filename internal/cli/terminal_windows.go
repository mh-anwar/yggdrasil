package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

// enableEscapes turns on the escape sequences that other terminals always know.
func enableEscapes() (restore func()) {
	h := windows.Handle(os.Stdout.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil {
		return func() {}
	}
	windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING|windows.ENABLE_PROCESSED_OUTPUT)
	return func() { windows.SetConsoleMode(h, mode) }
}

// discardInput forgets what was typed but not read yet.
func discardInput() { windows.FlushConsoleInputBuffer(windows.Handle(os.Stdin.Fd())) }
