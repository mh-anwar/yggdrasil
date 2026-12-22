package vault

import (
	"context"
	"errors"

	"github.com/mh-anwar/yggdrasil/internal/site"
)

type Entry struct {
	ID       string // stable, unique within the provider
	Name     string
	Username string
	URLs     []string // empty if the provider does not tell
}

// Field is a custom field's name, or one of these.
type Field string

const (
	Password Field = "password"
	Username Field = "username"
	Code     Field = "code" // the current authenticator code, never the seed
)

type State string

const (
	Ready      State = "ready"
	Locked     State = "locked"
	NotRunning State = "not_running"
	NotPaired  State = "not_paired"
	Broken     State = "error"
)

// Provider is one password manager. Its methods may run at the same time. An
// error is one of those below or the error of ctx; nothing else tells the
// caller more, and the program's own text is never passed on.
type Provider interface {
	Name() string
	// State never unlocks anything or opens a dialog.
	State(ctx context.Context) State
	// Find lists the entries for a site, without secrets, best match group
	// only. None is no error.
	Find(ctx context.Context, s site.Site) ([]Entry, error)
	// Get reads one value now. s is the site it is for.
	Get(ctx context.Context, s site.Site, id string, f Field) (Secret, error)
}

// Pairer connects once to a program that asks the user in its own dialog.
type Pairer interface {
	Pair(ctx context.Context) error
}

type Unlocker interface {
	// Unlock keeps its own copy of what it needs from secret.
	Unlock(ctx context.Context, secret Secret) error
	HoldsKey() bool // keeps the daemon alive
}

type CodeStore interface {
	// StoreCode adds an otpauth:// or steam:// address to an entry that has
	// none.
	StoreCode(ctx context.Context, s site.Site, id string, otpauth Secret) error
}

var (
	ErrNotRunning = errors.New("vault: not running or not found")
	ErrNotPaired  = errors.New("vault: not paired")
	ErrLocked     = errors.New("vault: locked")
	ErrNoField    = errors.New("vault: no such field")
	ErrRefused    = errors.New("vault: refused")
	ErrTooOld     = errors.New("vault: the program is too old")
	ErrCodeExists = errors.New("vault: the entry has a code")
)

// Best returns the entries of the best match group, for providers that do not
// match themselves.
func Best(all []Entry, s site.Site) []Entry {
	var out []Entry
	best := 1
	for _, e := range all {
		m := 0
		for _, u := range e.URLs {
			m = max(m, site.Match(u, s))
		}
		if m > best {
			best, out = m, nil
		}
		if m == best {
			out = append(out, e)
		}
	}
	return out
}
