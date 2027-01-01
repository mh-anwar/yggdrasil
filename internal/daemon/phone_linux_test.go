package daemon

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

func TestPhoneHandoff(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	for _, scenario := range []string{"signed in", "wrong", "stop", "cancel", "permission changed", "no password", "stale form", "unconnected", "disconnect", "navigation", "late"} {
		t.Run(scenario, func(t *testing.T) {
			bubble(t, func(h *harness) {
				h.s.tell = func(context.Context, string, string) {}
				a, u, b := h.agent("reader"), h.user(), h.browser("firefox")
				if scenario == "unconnected" {
					h.notByHand = true
					u.send("script", proto.AgentAccess{Mode: "tether_on"})
					u.failsWith("script", proto.NotByHand)
					if paths.TetherEnabled() {
						h.Fatal("untrusted connection")
					}
				} else {
					u.send("connect", proto.AgentAccess{Mode: "tether_on"})
					want[proto.Result](u)
				}
				delete(h.v.fields["gh"], vault.Code)
				release := make(chan struct{})
				requested := make(chan phoneRequest, 2)
				cancelled := false
				h.s.requestCode = func(ctx context.Context, r phoneRequest) phoneReply {
					requested <- r
					select {
					case <-ctx.Done():
						cancelled = true
						return phoneReply{failure: "cancelled"}
					case <-release:
						return phoneReply{code: vault.NewSecret([]byte(code1)), expires: time.Now().Add(25 * time.Second).UnixMilli()}
					}
				}
				op := h.begin(a, b, "one")
				reason := "none_in_vault"
				if scenario == "no password" {
					b.send(op, form(1, "code"))
				} else {
					b.send(op, form(1, "password"))
					want[proto.Fill](b)
					next := form(2, "code")
					next.Stale = scenario == "stale form"
					b.send(op, next)
				}
				if scenario != "no password" && scenario != "stale form" && scenario != "unconnected" {
					synctest.Wait()
					if len(requested) != 1 {
						h.Fatal("missing request")
					}
					req := <-requested
					if req.Agent != "reader" || req.Site != "github.com" || req.Service != "github" || req.After != start.UnixMilli() {
						h.Fatal("wrong request scope")
					}
					w := h.s.window.Controls
					qs := w.Pending()
					if len(qs) != 1 || qs[0].Use != "phone" || w.Answer(qs[0].ID, proto.Answer{Decision: "allow_once"}) == nil {
						h.Fatal("the window must only cancel")
					}
					switch scenario {
					case "stop":
						u.send("stop", proto.AgentAccess{Mode: "stop"})
						want[proto.Result](u)
					case "disconnect":
						u.send("off", proto.AgentAccess{Mode: "tether_off"})
						want[proto.Result](u)
					case "cancel":
						if err := w.Answer(qs[0].ID, proto.Answer{Decision: "refuse"}); err != nil {
							h.Fatal(err)
						}
					case "navigation":
						b.send(op, done("needs_user", "unknown"))
						a.result("one", "needs_user", "unknown")
						if !cancelled {
							h.Fatal("request survived navigation")
						}
						return
					case "late":
						reason = "owner_timeout"
						time.Sleep(90 * time.Second)
					case "permission changed":
						h.setRules(`{"version":1,"default":"ask","rules":[{"agent":"*","site":"github.com","use":"code","action":"never"},{"agent":"*","site":"*","use":"sign_in","action":"allow"}]}`)
						reason = "forbidden_by_rule"
						close(release)
					default:
						close(release)
						_, fill := want[proto.Fill](b)
						if string(fill.Values.Code.Reveal()) != code1 {
							h.Fatal("missing code")
						}
						if scenario == "signed in" {
							b.send(op, done("signed_in", ""))
							a.result("one", "signed_in", "")
							return
						}
						again := form(3, "code")
						again.Rejected = true
						b.send(op, again)
					}
				}
				want[proto.End](b)
				b.send(op, done("ended", ""))
				if scenario == "stop" {
					a.failsWith("one", proto.Cancelled)
				} else {
					a.result("one", "needs_code", reason)
				}
				if len(requested) != 0 || len(h.s.window.Controls.Pending()) != 0 {
					h.Fatal("unexpected request or retry")
				}
				if (scenario == "stop" || scenario == "disconnect" || scenario == "cancel" || scenario == "late") && !cancelled {
					h.Fatal("wait not cancelled")
				}
			})
		})
	}
}
