package vault

import (
	"bytes"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const DefaultCodePeriod = 30 * time.Second

// NewAuthenticator takes ownership of a password manager's response. Only a
// code can go to the browser. A setup link, diagnostic or multiple
// lines of output must never be treated as one.
func NewAuthenticator(raw []byte, setup string) (Secret, error) {
	defer clear(raw)
	code := bytes.TrimSpace(raw)
	if len(code) == 5 {
		for _, b := range code {
			if !strings.ContainsRune("23456789BCDFGHJKMNPQRTVWXY", rune(b)) {
				return Secret{}, ErrRefused
			}
		}
	} else {
		if len(code) < 6 || len(code) > 10 {
			return Secret{}, ErrRefused
		}
		for _, b := range code {
			if b < '0' || b > '9' {
				return Secret{}, ErrRefused
			}
		}
	}
	// A manager may expose only the code (KeePassXC), or mask the setup.
	// Never request the seed to learn this optional detail.
	period := DefaultCodePeriod
	if scheme, _, ok := strings.Cut(setup, "://"); ok && strings.EqualFold(scheme, "otpauth") {
		link, err := url.Parse(setup)
		if err != nil || !(strings.EqualFold(link.Host, "totp") || strings.EqualFold(link.Host, "steam")) {
			return Secret{}, ErrRefused
		}
		q, err := url.ParseQuery(link.RawQuery)
		if err != nil || len(q["period"]) > 1 || len(q["digits"]) > 1 {
			return Secret{}, ErrRefused
		}
		if q.Has("digits") && q.Get("digits") != strconv.Itoa(len(code)) {
			return Secret{}, ErrRefused
		}
		if q.Has("period") {
			seconds, err := strconv.Atoi(q.Get("period"))
			if err != nil || seconds < 1 || seconds > 3600 {
				return Secret{}, ErrRefused
			}
			period = time.Duration(seconds) * time.Second
		}
	}
	s := NewSecret(bytes.Clone(code))
	s.p.period = period
	return s, nil
}

// CodePeriod is the time step for this code, or the default for a provider
// that supplies no timing information. It never includes the setup key.
func (s Secret) CodePeriod() time.Duration {
	if s.p != nil && s.p.period != 0 {
		return s.p.period
	}
	return DefaultCodePeriod
}
