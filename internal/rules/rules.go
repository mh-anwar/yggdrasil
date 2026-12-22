// Package rules decides what an agent may do on a site.
package rules

import "github.com/mh-anwar/yggdrasil/internal/proto"

type Action string

const (
	Allow Action = "allow"
	Ask   Action = "ask"
	Never Action = "never"
)

// Set is a valid rules file.
type Set struct{}

// Load reads and validates the file; the error names the line or rule. A
// missing file is an empty set whose default is ask.
func Load(path string) (*Set, error) { return nil, proto.NewError(proto.Internal) }

// Decide answers for use sign_in, command or code.
func (s *Set) Decide(agent, use, host string) Action { return Never }

// JSON returns the set in the form of the file.
func (s *Set) JSON() []byte { return nil }
