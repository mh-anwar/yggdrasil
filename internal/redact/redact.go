// Package redact removes secrets from the output of commands.
package redact

import (
	"io"

	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

// NewWriter passes everything on to dst without the secrets. The last bytes
// are held back until Close, which does not close dst.
func NewWriter(dst io.Writer, secrets ...vault.Secret) io.WriteCloser { return refuse{} }

// refuse lets nothing through until the real writer exists.
type refuse struct{}

func (refuse) Write([]byte) (int, error) { return 0, proto.NewError(proto.Internal) }
func (refuse) Close() error              { return proto.NewError(proto.Internal) }
