package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"

	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/proto"
)

// A name alone is never a connection. Keep only the digest on this side.
// Read it again before every fill, including on an already open tab.
func connected(digest string) bool {
	if digest == "" {
		return false
	}
	b, err := os.ReadFile(paths.AgentSurf())
	return err == nil && string(b) == digest
}

func (s *server) connectSurface(ctx context.Context, c *conn, key string) (string, error) {
	if c.hello.Role != proto.RoleSurface || c.hello.Browser != "agentsurf" || key == "" {
		return "", nil
	}
	if len(key) != 64 {
		return "", proto.NewError(proto.BadRequest)
	}
	raw, err := hex.DecodeString(key)
	if err != nil {
		return "", proto.NewError(proto.BadRequest)
	}
	hash := sha256.Sum256(raw)
	clear(raw)
	digest := hex.EncodeToString(hash[:])
	if connected(digest) {
		return digest, nil
	}
	if !s.pairing.CompareAndSwap(false, true) {
		return "", proto.NewError(proto.TabBusy)
	}
	defer s.pairing.Store(false)
	if connected(digest) {
		return digest, nil
	}
	// A different installation cannot silently replace one already connected.
	if _, err := os.Stat(paths.AgentSurf()); !errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	q := &question{Approval: proto.Approval{Use: "connect", Through: "agentsurf", Agent: c.hello.Agent}, answered: make(chan answer, 1)}
	if _, err := s.ask(ctx, c, nil, q); err != nil {
		return "", err
	}
	if err := paths.WriteFile(paths.AgentSurf(), []byte(digest)); err != nil {
		return "", proto.NewError(proto.Internal)
	}
	return digest, nil
}
