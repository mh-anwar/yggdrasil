// Package window opens the vault in the daemon. Only a request to present
// the window crosses IPC, never the file path, master password or editor.
package window

import (
	"sync"
	"sync/atomic"

	"github.com/mh-anwar/yggdrasil/internal/vault/kdbx"
)

type Window struct {
	File     kdbx.Provider
	Visible  atomic.Bool
	once     sync.Once
	requests chan chan bool
}
