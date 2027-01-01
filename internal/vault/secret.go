// Package vault holds the password manager interface and the type that keeps
// secrets from being printed by accident.
package vault

import (
	"errors"
	"fmt"
	"io"
	"time"
)

// Secret never prints itself. Copies share the same bytes, so Wipe on one
// empties all of them. The zero Secret is empty.
type Secret struct{ p *secret }

type secret struct {
	b      []byte
	period time.Duration
}

// NewSecret takes ownership of b.
func NewSecret(b []byte) Secret {
	if len(b) == 0 {
		return Secret{}
	}
	return Secret{&secret{b: b}}
}

// Reveal returns the bytes themselves, not a copy; nil if empty or wiped.
func (s Secret) Reveal() []byte {
	if s.p == nil {
		return nil
	}
	return s.p.b
}

// Wipe overwrites the bytes. Best effort: Go may have copied them before.
func (s Secret) Wipe() {
	if s.p != nil {
		clear(s.p.b)
		s.p.b = nil
	}
}

const hidden = "[secret]"

func (Secret) String() string             { return hidden }
func (Secret) GoString() string           { return hidden }
func (Secret) Format(f fmt.State, _ rune) { io.WriteString(f, hidden) }
func (Secret) MarshalJSON() ([]byte, error) {
	return nil, errors.New("vault: a secret cannot be written as JSON")
}
