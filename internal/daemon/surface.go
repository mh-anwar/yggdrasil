package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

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

// The suffix carries the exact hosts checked during sign-in, including
// redirect steps. Bind it into the revision so dropping a host cannot work.
func (s *server) profile(c *conn, digest string, hosts []string, grant string) (*proto.Profile, error) {
	s.access.Lock()
	defer s.access.Unlock()
	gen, err := generation()
	if err != nil || gen == "" {
		return nil, proto.NewError(proto.DeniedByRule)
	}
	if s.privateOnly || c.hello.Browser != "agentsurf" || !connected(digest) || len(hosts) == 0 || len(hosts) > 2*proto.MaxSteps+1 {
		return nil, proto.NewError(proto.DeniedByRule)
	}
	set, err := s.rules()
	if err != nil {
		return nil, err
	}
	way := rules.Way{Through: "agentsurf", Connected: true}
	for _, host := range hosts {
		if !site.IsHost(host) || set.DecideFor(c.hello.Agent, rules.SignIn, host, way) == rules.Never {
			return nil, proto.NewError(proto.DeniedByRule)
		}
	}
	policy := set.ForSignIn(c.hello.Agent, hosts, way)
	suffix := base64.RawURLEncoding.EncodeToString([]byte(strings.Join(hosts, ",")))
	sum := sha256.Sum256([]byte(gen + "\n" + digest + "\n" + grant + "\n" + c.hello.Agent + "\n" + suffix + "\n" + string(policy.JSON())))
	dir := filepath.Join(profilesPath(), gen)
	if paths.MakePrivate(dir) != nil {
		return nil, proto.NewError(proto.Internal)
	}
	return &proto.Profile{Directory: dir, Revision: hex.EncodeToString(sum[:]) + "." + suffix}, nil
}

func (s *server) surfaceAccess(c *conn, m proto.SurfaceAccess) (*proto.Profile, error) {
	page, err := site.Page(m.URL)
	raw, keyErr := hex.DecodeString(m.SurfaceKey)
	_, suffix, _ := strings.Cut(m.Revision, ".")
	decoded, decodeErr := base64.RawURLEncoding.DecodeString(suffix)
	hosts := strings.Split(string(decoded), ",")
	if err != nil || keyErr != nil || decodeErr != nil || !slices.Contains(hosts, page.Host()) {
		return nil, proto.NewError(proto.BadRequest)
	}
	hash := sha256.Sum256(raw)
	clear(raw)
	digest := hex.EncodeToString(hash[:])
	// External providers never depend on the password window's grant.
	p, err := s.profile(c, digest, hosts, "")
	if err != nil {
		return nil, err
	}
	if p.Revision == m.Revision {
		return p, nil
	}
	if g := s.window.File.Agents(); g != nil {
		p, err = s.profile(c, digest, hosts, g.ID())
		if err == nil && p.Revision == m.Revision {
			return p, nil
		}
	}
	return nil, proto.NewError(proto.DeniedByRule)
}

// Sign-in defaults and automatic approval never decide an action.
func (s *server) surfaceAction(ctx context.Context, c *conn, m proto.SurfaceAction) (any, error) {
	ctx, finish, err := s.admit(ctx)
	if err != nil {
		return nil, err
	}
	defer finish()
	if _, err := s.surfaceAccess(c, m.SurfaceAccess); err != nil {
		return nil, err
	}
	page, _ := site.Page(m.URL)
	q := &question{Approval: proto.Approval{Use: "action", Through: "agentsurf", Agent: c.hello.Agent, Site: page.Host(), Detail: m.Detail}, answered: make(chan answer, 1)}
	if _, err := s.ask(ctx, c, nil, q); err != nil {
		return nil, err
	}
	if _, err := s.surfaceAccess(c, m.SurfaceAccess); err != nil {
		return nil, err
	}
	return struct {
		Approved bool `json:"approved"`
	}{true}, nil
}
