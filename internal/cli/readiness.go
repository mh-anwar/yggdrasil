package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/proto"
)

// Hosts need a small set of reasons they can act on. Never pass through the
// raw status, local paths, provider names, browser strings or daemon errors.
type readiness struct {
	Schema           int      `json:"schema"`
	State            string   `json:"state"`
	Blockers         []string `json:"blockers"`
	PrivateOnly      bool     `json:"private_only"`
	BrowserCanAnswer bool     `json:"browser_can_answer"`
}

func classify(st *proto.Status) readiness {
	r := readiness{Schema: 1, State: "blocked", Blockers: []string{}}
	if st == nil {
		r.State = "idle"
		return r
	}
	r.PrivateOnly = st.PrivateOnly
	if st.Version != Version {
		r.Blockers = append(r.Blockers, "daemon_version")
	}
	if !st.Rules.OK {
		r.Blockers = append(r.Blockers, "invalid_rules")
	}
	current := false
	for _, b := range st.Browsers {
		if b.Version == Version {
			current = true
			r.BrowserCanAnswer = r.BrowserCanAnswer || b.MayAnswer
		}
	}
	switch {
	case len(st.Browsers) == 0:
		r.Blockers = append(r.Blockers, "browser_missing")
	case !current:
		r.Blockers = append(r.Blockers, "extension_version")
	}
	ready, locked, unpaired := false, false, false
	for _, p := range st.Providers {
		switch p.State {
		case "ready":
			ready = true
		case "locked":
			locked = true
		case "not_paired":
			unpaired = true
		}
	}
	if !ready {
		reason := "vault_unavailable"
		if locked {
			reason = "vault_locked"
		} else if unpaired {
			reason = "vault_unpaired"
		}
		r.Blockers = append(r.Blockers, reason)
	}
	if len(r.Blockers) == 0 {
		r.State = "ready"
	}
	return r
}

func writeReadiness(ctx context.Context, w io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	enc := json.NewEncoder(w)
	c, err := dialUser(ctx, false)
	if errors.Is(err, proto.NewError(proto.DaemonUnavailable)) {
		return enc.Encode(classify(nil))
	}
	if err != nil {
		return err
	}
	defer c.Close()
	st, err := c.Status(ctx)
	if err != nil {
		return err
	}
	return enc.Encode(classify(&st))
}
