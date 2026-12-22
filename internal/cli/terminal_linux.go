package cli

import (
	"os"

	"golang.org/x/sys/unix"
)

// discardInput forgets what was typed but not read yet.
func discardInput() { unix.IoctlSetInt(int(os.Stdin.Fd()), unix.TCFLSH, unix.TCIFLUSH) }
