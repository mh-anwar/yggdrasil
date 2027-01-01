package daemon

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/ipc"
	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/rules"
	"github.com/mh-anwar/yggdrasil/internal/site"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

// The wait only lives in the native window. No client can approve it.
type phoneWait struct {
	view   proto.Approval
	cancel context.CancelFunc
}
type phoneRequest struct {
	Agent   string `json:"agent"`
	Site    string `json:"site"`
	Service string `json:"service"`
	Login   string `json:"login"`
	After   int64  `json:"after"`
}
type phoneReply struct {
	code    vault.Secret
	expires int64
	failure string
}

func requestPhoneCode(ctx context.Context, r phoneRequest) phoneReply {
	fail := phoneReply{failure: "unavailable"}
	if ctx.Err() != nil {
		return fail
	}
	c, err := ipc.DialTether()
	if err != nil {
		return phoneReply{failure: "connection"}
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	if ctx.Err() != nil || json.NewEncoder(c).Encode(r) != nil {
		return fail
	}
	raw, err := bufio.NewReaderSize(c, 512).ReadSlice('\n')
	defer clear(raw)
	if err != nil {
		return fail
	}
	var reply struct {
		Code    json.RawMessage `json:"code"`
		Expires int64           `json:"expires"`
		Error   string          `json:"error"`
	}
	err = json.Unmarshal(raw, &reply)
	defer clear(reply.Code)
	if err != nil {
		return fail
	}
	if reply.Error != "" {
		return phoneReply{failure: reply.Error}
	}
	b := reply.Code
	if len(b) < 6 || len(b) > 10 || b[0] != '"' || b[len(b)-1] != '"' {
		return fail
	}
	b = b[1 : len(b)-1]
	for _, d := range b {
		if d < '0' || d > '9' {
			return fail
		}
	}
	return phoneReply{code: vault.NewSecret(append([]byte(nil), b...)), expires: reply.Expires}
}

func (f *filling) phoneFailure(reason string) *verdict {
	message := map[string]string{
		"connection": paths.TetherStatus(),
		"disabled":   "Phone codes are off in Tether. Check Settings and Features.",
		"offline":    "The phone is offline. Finish signing in yourself.",
		"cancelled":  "Phone code cancelled. Finish signing in yourself.",
		"expired":    "The phone code timed out. Finish signing in yourself.",
		"rejected":   "The site did not accept the phone code. Finish signing in yourself.",
		"busy":       "Another phone request is open. Finish signing in yourself.",
		"ambiguous":  "Tether could not choose safely. Finish signing in yourself.",
	}[reason]
	if message == "" || message == "Tether is connected" {
		message = "No phone code was available. Finish signing in yourself."
	}
	go func() {
		ctx, stop := context.WithTimeout(context.Background(), 8*time.Second)
		defer stop()
		f.s.tell(ctx, "Yggdrasil", message)
	}()
	return result("needs_code", "none_in_vault")
}

func (f *filling) phoneCode(ctx context.Context, here, to site.Site, out *fill, page <-chan proto.Message, ineligible bool) *verdict {
	unavailable := result("needs_code", "none_in_vault")
	deadline := f.passwordAt.Add(90 * time.Second)
	if ineligible || f.step != f.passwordStep+1 || !f.sentPassword || f.sentCode || f.phoneAttempt || !paths.TetherEnabled() ||
		!time.Now().Before(deadline) || f.passwordOrigin != here.Origin() || here.Origin() != to.Origin() ||
		!strings.HasPrefix(here.Origin(), "https://") || !here.Known() || (f.way.Through != "" && !connected(f.digest)) {
		return unavailable
	}
	f.phoneAttempt = true
	wait, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	s := f.s
	s.mu.Lock()
	if s.phone != nil {
		s.mu.Unlock()
		return f.phoneFailure("busy")
	}
	s.phone = &phoneWait{view: proto.Approval{Use: "phone", Agent: f.agent, Site: here.Host(), Through: f.way.Through, ID: s.nextLocked("phone"), ExpiresAt: deadline.UnixMilli()}, cancel: cancel}
	s.window.Alert.Store(true)
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.phone = nil; s.mu.Unlock() }()

	service, _, _ := strings.Cut(here.Domain(), ".")
	digest := sha256.Sum256([]byte(here.Origin() + "\x00" + f.p.entry.fullID() + "\x00" + f.p.entry.Username))
	request := phoneRequest{Agent: f.agent, Site: here.Host(), Service: service, Login: hex.EncodeToString(digest[:]), After: f.passwordAt.UnixMilli()}
	// The page can navigate while Tether is waiting. Close its socket immediately
	// and drain any response so even a simultaneous reply is wiped.
	ch := make(chan phoneReply, 1)
	resume := reportWait(ctx, time.Until(deadline))
	go func() { ch <- s.requestCode(wait, request) }()
	var got phoneReply
	select {
	case m := <-page:
		resume()
		cancel()
		got = <-ch
		got.code.Wipe()
		return &verdict{err: &interrupted{m}}
	case got = <-ch:
		resume()
	}
	defer func() { got.code.Wipe() }()
	if ctx.Err() != nil {
		return unavailable
	}
	if wait.Err() == context.DeadlineExceeded || (got.failure == "expired" && time.Until(deadline) < time.Second) {
		f.phoneFailure("expired")
		return result("needs_code", "owner_timeout")
	}
	if wait.Err() != nil {
		return f.phoneFailure("cancelled")
	}
	if got.failure != "" {
		return f.phoneFailure(got.failure)
	}
	expires := time.UnixMilli(got.expires)
	if got.code == (vault.Secret{}) || time.Until(expires) < time.Second || time.Until(expires) > 90*time.Second {
		return f.phoneFailure("expired")
	}
	if err := f.checkEntry(wait, here); err != nil {
		if wait.Err() != nil {
			return unavailable
		}
		return &verdict{err: err}
	}
	set, err := s.rules()
	if err != nil {
		return &verdict{err: err}
	}
	if time.Until(expires) < time.Second {
		return f.phoneFailure("expired")
	}
	if wait.Err() != nil || !paths.TetherEnabled() || (f.way.Through != "" && !connected(f.digest)) {
		return unavailable
	}
	if set.DecideFor(f.agent, rules.Code, here.Host(), f.way) == rules.Never {
		return result("needs_code", "forbidden_by_rule")
	}
	// form rechecks sign-in permission and run checks queued page changes before sending.
	out.Values.Code, out.ExpiresAt = got.code, got.expires
	got.code = vault.Secret{}
	f.phoneSent = true
	return nil
}
