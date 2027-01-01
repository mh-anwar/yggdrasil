package daemon

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/paths"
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
				digest := fmt.Sprintf("%x", sha256.Sum256(make([]byte, 32)))
				if err := paths.WriteFile(paths.AgentSurf(), []byte(digest)); err != nil {
					h.Fatal(err)
				}
				surf := &conn{hello: proto.Hello{Role: proto.RoleSurface, Agent: "codex", Browser: "agentsurf"}}
				profile, err := h.s.profile(surf, digest, []string{"github.com"}, grant.ID())
				if err != nil {
					h.Fatal(err)
				}
				access := proto.SurfaceAccess{SurfaceKey: strings.Repeat("0", 64), URL: gh, Revision: profile.Revision}
				external, err := h.s.profile(surf, digest, []string{"github.com"}, "")
				if err != nil {
					t.Fatal(err)
				}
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
				if _, err := h.s.surfaceAccess(surf, access); err != nil {
					h.Fatal("window lock revoked profile")
				}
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
				if _, err := h.s.surfaceAccess(surf, access); err == nil {
					h.Fatal("profile survived grant")
				}
				externalAccess := access
				externalAccess.Revision = external.Revision
				if _, err := h.s.surfaceAccess(surf, externalAccess); err != nil {
					h.Fatal("file lock revoked external profile")
				}
				want[proto.End](b)
				b.send(op, done("ended", ""))
				a.failsWith("2", proto.Cancelled)
				if end == "lock" {
					if err := w.File.Open(path, master, false, mode); err != nil {
						h.Fatal(err)
					}
					if _, err := h.s.surfaceAccess(surf, access); err == nil {
						h.Fatal("unlock revived old profile")
					}
					if grant.Deliver(func() { h.Fatal("stale request was delivered") }) {
						h.Fatal("stale grant reused")
					}
				}
			}, []vault.Provider{}...)
		})
	}
}
