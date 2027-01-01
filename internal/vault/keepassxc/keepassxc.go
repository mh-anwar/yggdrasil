// Package keepassxc speaks KeePassXC's browser protocol, the one its own
// browser extension uses (keepassxc src/browser/BrowserAction.cpp).
//
// get-logins is the only lookup. KeePassXC 2.8.0 crashes when an entry without
// an address is fetched by uuid or path (keepassxreboot/keepassxc#13865), so
// entries are never fetched that way and never listed.
package keepassxc

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/nacl/box"

	"github.com/mh-anwar/yggdrasil/internal/ipc"
	"github.com/mh-anwar/yggdrasil/internal/paths"
	"github.com/mh-anwar/yggdrasil/internal/site"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

const maxReply = 16 << 20

type Provider struct {
	dial func() (io.ReadWriteCloser, error)
	file string // the pairing
}

func New() *Provider {
	return &Provider{
		dial: func() (io.ReadWriteCloser, error) { return ipc.DialKeePassXC(socketFolder()) },
		file: filepath.Join(paths.State(), "keepassxc.json"),
	}
}

func (*Provider) Name() string { return "keepassxc" }

type pairing struct {
	ID    string `json:"id"`
	IDKey string `json:"idKey"`
}

func (p *Provider) pairing() (pairing, error) {
	var a pairing
	b, err := os.ReadFile(p.file)
	if err != nil || json.Unmarshal(b, &a) != nil || a.ID == "" || a.IDKey == "" {
		return a, vault.ErrNotPaired
	}
	return a, nil
}

func (p *Provider) State(ctx context.Context) vault.State {
	c, _, err := p.open(ctx)
	if err == nil {
		c.close()
		return vault.Ready
	}
	switch {
	case errors.Is(err, vault.ErrNotRunning):
		return vault.NotRunning
	case errors.Is(err, vault.ErrNotPaired):
		return vault.NotPaired
	case errors.Is(err, vault.ErrLocked):
		return vault.Locked
	}
	return vault.Broken
}

// Pair makes KeePassXC ask the user for a name for this connection.
func (p *Provider) Pair(ctx context.Context) error {
	c, err := p.connect(ctx)
	if err != nil {
		return err
	}
	defer c.close()
	pub, _, err := box.GenerateKey(rand.Reader)
	if err != nil {
		return vault.ErrRefused
	}
	a := pairing{IDKey: b64(pub[:])}
	r, err := c.request("associate", map[string]any{"key": b64(c.pub[:]), "idKey": a.IDKey}, true)
	if err != nil {
		return err
	}
	if a.ID = r.ID; a.ID == "" {
		return vault.ErrRefused
	}
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return paths.WriteFile(p.file, b)
}

func (p *Provider) Find(ctx context.Context, s site.Site) ([]vault.Entry, error) {
	logins, err := p.logins(ctx, s)
	if err != nil {
		return nil, err
	}
	var out []vault.Entry
	for _, l := range logins {
		out = append(out, vault.Entry{ID: l.UUID, Name: l.Name, Username: l.Login})
	}
	return out, nil
}

func (p *Provider) Get(ctx context.Context, s site.Site, id string, f vault.Field) (vault.Secret, error) {
	logins, err := p.logins(ctx, s)
	if err != nil {
		return vault.Secret{}, err
	}
	for _, l := range logins {
		if l.UUID != id {
			continue
		}
		v := ""
		switch f {
		case vault.Password:
			v = l.Password
		case vault.Username:
			v = l.Login
		case vault.Code:
			if l.TOTP == "" {
				return vault.Secret{}, vault.ErrNoField
			}
			return vault.NewAuthenticator([]byte(l.TOTP), "")
		default:
			for _, fields := range l.StringFields {
				if x, ok := fields["KPH: "+string(f)]; ok {
					v = x
				}
			}
		}
		if v == "" {
			return vault.Secret{}, vault.ErrNoField
		}
		return vault.NewSecret([]byte(v)), nil
	}
	return vault.Secret{}, vault.ErrRefused
}

type login struct {
	UUID         string              `json:"uuid"`
	Name         string              `json:"name"`
	Login        string              `json:"login"`
	Password     string              `json:"password"`
	TOTP         string              `json:"totp"`
	StringFields []map[string]string `json:"stringFields"`
}

func (p *Provider) logins(ctx context.Context, s site.Site) ([]login, error) {
	origin := s.Origin()
	if !strings.HasPrefix(origin, "https://") && !strings.HasPrefix(origin, "http://") {
		return nil, vault.ErrRefused // never anything that could be a keepassxc:// address
	}
	c, a, err := p.open(ctx)
	if err != nil {
		return nil, err
	}
	defer c.close()
	r, err := c.request("get-logins", map[string]any{
		"id": a.ID, "url": origin, "submitUrl": "", "keys": []any{map[string]string{"id": a.ID, "key": a.IDKey}},
	}, false)
	if errors.Is(err, errNoLogins) {
		return nil, nil
	}
	return r.Entries, err
}

// open connects and shows that we are paired. It fails if the database is
// locked.
func (p *Provider) open(ctx context.Context) (*conn, pairing, error) {
	c, err := p.connect(ctx)
	if err != nil {
		return nil, pairing{}, err
	}
	a, err := p.pairing()
	if err == nil {
		_, err = c.request("test-associate", map[string]any{"id": a.ID, "key": a.IDKey}, false)
	}
	if err != nil {
		c.close()
		return nil, a, err
	}
	return c, a, nil
}

// conn is one connection, used for one call.
type conn struct {
	ctx       context.Context
	rw        io.ReadWriteCloser
	unwatch   func() bool
	in        *json.Decoder // the replies follow each other without a separator
	clientID  string
	pub, priv *[32]byte
	server    [32]byte
}

func (p *Provider) connect(ctx context.Context) (*conn, error) {
	rw, err := p.dial()
	if err != nil {
		return nil, vault.ErrNotRunning
	}
	c := &conn{ctx: ctx, rw: rw, in: json.NewDecoder(io.LimitReader(rw, maxReply))}
	c.unwatch = context.AfterFunc(ctx, func() { rw.Close() })
	if err := c.handshake(); err != nil {
		c.close()
		return nil, err
	}
	return c, nil
}

func (c *conn) close() {
	c.unwatch()
	c.rw.Close()
}

func (c *conn) handshake() error {
	var err error
	if c.pub, c.priv, err = box.GenerateKey(rand.Reader); err != nil {
		return vault.ErrRefused
	}
	var id [24]byte
	rand.Read(id[:])
	c.clientID = b64(id[:])
	nonce := newNonce()
	r, err := c.exchange(message{Action: "change-public-keys", PublicKey: b64(c.pub[:]), Nonce: b64(nonce[:]), ClientID: c.clientID}, nonce)
	if err != nil {
		return err
	}
	key, err := base64.StdEncoding.DecodeString(r.PublicKey)
	if err != nil || len(key) != len(c.server) {
		return vault.ErrRefused
	}
	copy(c.server[:], key)
	return nil
}

type message struct {
	Action        string `json:"action"`
	Message       string `json:"message,omitempty"`
	PublicKey     string `json:"publicKey,omitempty"`
	Nonce         string `json:"nonce"`
	ClientID      string `json:"clientID"`
	TriggerUnlock string `json:"triggerUnlock,omitempty"`
}

type reply struct {
	Action    string `json:"action"`
	Message   string `json:"message"`
	PublicKey string `json:"publicKey"`
	Nonce     string `json:"nonce"`
	ErrorCode any    `json:"errorCode"`
}

type inner struct {
	Success   any     `json:"success"`
	ErrorCode any     `json:"errorCode"`
	ID        string  `json:"id"`
	Entries   []login `json:"entries"`
}

var errNoLogins = errors.New("keepassxc: no logins")

func codeError(code any) error {
	switch fmt.Sprint(code) { // a string, in some versions a number
	case "1":
		return vault.ErrLocked
	case "8", "10":
		return vault.ErrNotPaired
	case "15":
		return errNoLogins
	}
	return vault.ErrRefused
}

// exchange sends one message and waits for its reply, whose nonce is that of
// the request plus one. Notices that nobody asked for are skipped.
func (c *conn) exchange(m message, nonce [24]byte) (reply, error) {
	fail := func() (reply, error) {
		if err := c.ctx.Err(); err != nil {
			return reply{}, err
		}
		return reply{}, vault.ErrRefused
	}
	b, err := json.Marshal(m)
	if err != nil {
		return fail()
	}
	if _, err := c.rw.Write(b); err != nil {
		return fail()
	}
	for {
		var r reply
		if c.in.Decode(&r) != nil {
			return fail()
		}
		if r.Action != m.Action {
			continue
		}
		if r.ErrorCode != nil {
			return reply{}, codeError(r.ErrorCode)
		}
		next := increment(nonce)
		if r.Nonce != b64(next[:]) {
			return fail()
		}
		return r, nil
	}
}

func (c *conn) request(action string, params map[string]any, unlock bool) (inner, error) {
	params["action"] = action
	plain, err := json.Marshal(params)
	if err != nil {
		return inner{}, vault.ErrRefused
	}
	nonce := newNonce()
	trigger := "false"
	if unlock {
		trigger = "true"
	}
	r, err := c.exchange(message{
		Action: action, Message: b64(box.Seal(nil, plain, &nonce, &c.server, c.priv)),
		Nonce: b64(nonce[:]), ClientID: c.clientID, TriggerUnlock: trigger,
	}, nonce)
	if err != nil {
		return inner{}, err
	}
	sealed, err := base64.StdEncoding.DecodeString(r.Message)
	if err != nil {
		return inner{}, vault.ErrRefused
	}
	next := increment(nonce)
	opened, ok := box.Open(nil, sealed, &next, &c.server, c.priv)
	if !ok {
		return inner{}, vault.ErrRefused
	}
	defer clear(opened)
	var in inner
	if json.Unmarshal(opened, &in) != nil {
		return inner{}, vault.ErrRefused
	}
	if in.Success != "true" && in.Success != true {
		return inner{}, codeError(in.ErrorCode)
	}
	return in, nil
}

func newNonce() (n [24]byte) {
	rand.Read(n[:])
	return n
}

// increment adds one to a little-endian number, as sodium_increment does.
func increment(n [24]byte) [24]byte {
	for i := range n {
		n[i]++
		if n[i] != 0 {
			break
		}
	}
	return n
}

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
