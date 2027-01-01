package kdbx

import (
	"github.com/mh-anwar/yggdrasil/internal/vault"
	"testing"
	"testing/synctest"
	"time"
)

func TestWallClockRevokesGrant(t *testing.T) {
	for _, jump := range []time.Duration{13 * time.Hour, -time.Minute} {
		t.Run(jump.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var p Provider
				wall := time.Now()
				p.enable(TwelveHours, func() time.Time { return wall })
				g := p.Agents()
				synctest.Wait()
				wall = wall.Add(jump) // only wall time moves, the timer has not fired
				if g.State(t.Context()) != vault.Locked {
					t.Fatal("clock jump did not revoke access")
				}
				synctest.Wait()
				if p.grant != nil {
					t.Fatal("expired grant retained")
				}
			})
		})
	}
}
