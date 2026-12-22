//go:build unix

package harden

import (
	"sync"

	"golang.org/x/sys/unix"
)

var (
	mu  sync.Mutex
	old *unix.Rlimit // of core dumps, as we were started
)

// Process is called first in every process. What fails is left as it is:
// the program is useful without it.
func Process() {
	mu.Lock()
	defer mu.Unlock()
	var l unix.Rlimit
	if old == nil && unix.Getrlimit(unix.RLIMIT_CORE, &l) == nil {
		old = &l
		noCore()
	}
	unreadable()
}

func noCore() {
	l := *old
	l.Cur = 0 // not the hard limit, which could not be raised again for commands
	unix.Setrlimit(unix.RLIMIT_CORE, &l)
}

// Start runs start, which starts a command, with the limit we were started
// with, so that the command sees no difference. The rest of Process does not
// reach a new program.
func Start(start func() error) error {
	mu.Lock()
	defer mu.Unlock()
	if old != nil {
		unix.Setrlimit(unix.RLIMIT_CORE, old)
		defer noCore()
	}
	return start()
}
