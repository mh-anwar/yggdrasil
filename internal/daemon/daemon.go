// Package daemon holds the rules, the providers, running sign-ins and open
// questions of one user.
package daemon

import (
	"context"

	"github.com/mh-anwar/yggdrasil/internal/proto"
)

// Run serves until ctx ends, a stop message arrives or nobody needs it.
func Run(ctx context.Context, version string) error { return proto.NewError(proto.Internal) }
