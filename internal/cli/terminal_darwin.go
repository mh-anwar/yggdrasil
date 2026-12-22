package cli

import (
	"os"

	"golang.org/x/sys/unix"
)

// discardInput forgets what was typed but not read yet. The 1 is FREAD.
func discardInput() { unix.IoctlSetPointerInt(int(os.Stdin.Fd()), unix.TIOCFLUSH, 1) }
