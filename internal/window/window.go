// Package window opens the vault in the daemon. Only a request to present
// the window crosses IPC, never the file path, master password or editor.
package window

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/vault/kdbx"
)

type Window struct {
	Controls Controls
	Alert    atomic.Bool
	File     kdbx.Provider
	Visible  atomic.Bool
	once     sync.Once
	requests chan chan bool
}

// CloseView and Idle remove the editor's access without changing an
// independent agent grant. The GTK thread also destroys all draft widgets.
func (w *Window) CloseView() { w.File.Hide(); w.Visible.Store(false) }
func (w *Window) Idle(last time.Time) bool {
	if elapsed := time.Now().Round(0).Sub(last.Round(0)); elapsed >= 0 && elapsed < 5*time.Minute {
		return false
	}
	w.File.Hide()
	return true
}
