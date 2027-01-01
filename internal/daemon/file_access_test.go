package daemon

import (
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/vault"
	"github.com/mh-anwar/yggdrasil/internal/vault/kdbx"
)

func TestFileAccess(t *testing.T) {
	for _, end := range []string{"expiry", "lock", "stop"} {
		t.Run(end, func(t *testing.T) {
			bubble(t, func(h *harness) {
				w := &h.s.window
				path := filepath.Join(h.home, "test.kdbx")
				mode := kdbx.UntilLock
				if end == "expiry" {
					mode = kdbx.TwelveHours
				}
				if err := w.File.Open(path, master, true, mode); err != nil {
					h.Fatal(err)
				}
				if err := w.File.Save([]kdbx.Login{{Title: "Example", Username: "example", URL: gh, Password: password}}); err != nil {
					h.Fatal(err)
				}
				grant := w.File.Agents()
				if end == "expiry" {
					w.Visible.Store(true)
					time.Sleep(5 * time.Minute)
					if !w.Idle(start) {
						h.Fatal("window stayed unlocked")
					}
				} else {
					w.CloseView()
				}
				if w.File.WindowOpen() || len(w.File.List()) > 0 || w.File.Save(nil) == nil {
					h.Fatal("locked editor accessible")
				}
				time.Sleep(2 * idleTime)
				if h.quit.Load() {
					h.Fatal("daemon idled with active grant")
				}
				if end == "expiry" {
					time.Sleep(time.Until(start.Add(12*time.Hour - time.Second)))
				}
				a, b := h.agent("codex"), h.browser("firefox")
				op := h.begin(a, b, "1")
				if end == "lock" {
					if _, _, err := w.Controls.Settings(); err == nil {
						h.Fatal("access settings visible while locked")
					}
					if err := w.File.Open(path, master, false, mode); err != nil || w.File.Agents() != grant {
						h.Fatal("reopening interrupted the pending request", err)
					}
				}
				b.send(op, form(1, "password"))
				_, fill := want[proto.Fill](b)
				if values(fill) != password {
					h.Fatal("missing field")
				}
				b.send(op, done("signed_in", ""))
				a.result("1", "signed_in", "")
				op = h.begin(a, b, "2")
				switch end {
				case "expiry":
					time.Sleep(time.Second)
				case "lock":
					w.File.Lock()
				case "stop":
					u := h.user()
					u.send("1", proto.Stop{})
					want[proto.Result](u)
				}
				synctest.Wait()
				if grant.State(h.Context()) != vault.Locked || w.File.Agents() != nil {
					h.Fatal("grant survived revocation")
				}
				want[proto.End](b)
				b.send(op, done("ended", ""))
				a.failsWith("2", proto.Cancelled)
				if end == "lock" {
					if err := w.File.Open(path, master, false, mode); err != nil {
						h.Fatal(err)
					}
					if grant.Deliver(func() { h.Fatal("stale request was delivered") }) {
						h.Fatal("stale grant reused")
					}
				}
			}, []vault.Provider{}...)
		})
	}
}
