package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/rules"
	"github.com/mh-anwar/yggdrasil/internal/site"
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

// A profile belongs to one installation and agent. Include the complete rule
// set so removing an allow (even for an intermediate login host) invalidates
// the old decision. An "ask" approval lasts only for the resulting session.
func (s *server) profile(c *conn, digest, host string) (*proto.Profile, error) {
	if s.privateOnly || c.hello.Browser != "agentsurf" || !connected(digest) {
		return nil, proto.NewError(proto.DeniedByRule)
	}
	set, err := s.rules()
	if err != nil {
		return nil, err
	}
	if set.DecideFor(c.hello.Agent, rules.SignIn, host, rules.Way{Through: "agentsurf", Connected: true}) == rules.Never {
		return nil, proto.NewError(proto.DeniedByRule)
	}
	sum := sha256.Sum256([]byte(digest + "\n" + s.window.File.Agents().ID() + "\n" + c.hello.Agent + "\n" + string(set.JSON())))
	dir := filepath.Join(paths.State(), "agentsurf-profiles")
	if paths.MakePrivate(dir) != nil {
		return nil, proto.NewError(proto.Internal)
	}
	return &proto.Profile{Directory: dir, Revision: hex.EncodeToString(sum[:])}, nil
}

func (s *server) surfaceAccess(c *conn, m proto.SurfaceAccess) (*proto.Profile, error) {
	page, err := site.Page(m.URL)
	raw, keyErr := hex.DecodeString(m.SurfaceKey)
	if err != nil || keyErr != nil {
		return nil, proto.NewError(proto.BadRequest)
	}
	hash := sha256.Sum256(raw)
	clear(raw)
	p, err := s.profile(c, hex.EncodeToString(hash[:]), page.Host())
	if err != nil {
		return nil, err
	}
	if p.Revision != m.Revision {
		return nil, proto.NewError(proto.DeniedByRule)
	}
	return p, nil
}
