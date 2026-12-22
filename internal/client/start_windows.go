package client

import (
	"syscall"

	"golang.org/x/sys/windows"
)

const own = windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP

// A browser kills the job of its native host, so the daemon has to leave it.
// Where that is refused, it starts without.
var detached = []*syscall.SysProcAttr{
	{CreationFlags: own | windows.CREATE_BREAKAWAY_FROM_JOB},
	{CreationFlags: own},
}
