package kdbx

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/site"
	"github.com/mh-anwar/yggdrasil/internal/vault"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	kp "github.com/tobischo/gokeepasslib/v3"
	w "github.com/tobischo/gokeepasslib/v3/wrappers"
)

type Login struct{ ID, Title, URL, Username, Password, OTP string }
type Provider struct {
	mu    sync.Mutex
	path  string
	data  []byte
	db    *kp.Database
	undo  []byte
	view  bool
	grant *Grant
}

func (p *Provider) Open(path, password string, create bool, mode Access) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.view || mode != Off && mode != TwelveHours && mode != UntilLock || password == "" || !filepath.IsAbs(path) {
		return ErrOpen
	}
	key := kp.NewPasswordCredentials(password)
	var data []byte
	var db *kp.Database
	var err error
	if create {
		db = kp.NewDatabase(kp.WithDatabaseKDBXVersion41())
		db.Credentials = key
		k := db.Header.FileHeaders.KdfParameters
		k.UUID = kp.KdfArgon2id
		k.Memory = 64 << 20
		k.Iterations = 3
		k.Parallelism = 2
		root := &db.Content.Root.Groups[0]
		root.Name = "Logins"
		root.Entries = nil
		data, err = encode(db)
		if err == nil {
			err = commit(path, nil, data)
		}
	} else {
		data, err = read(path)
		if err == nil {
			db, err = decode(data, key)
		}
	}
	if err != nil {
		clear(key.Passphrase)
		return err
	}
	// Reauthenticating the same snapshot must not withdraw the very
	// approval the person opened the window to answer. Keep its deadline.
	if g := p.grant; g != nil && g.State(context.Background()) == vault.Ready && path == p.path && bytes.Equal(data, p.data) &&
		((mode == TwelveHours && !g.until.IsZero()) || (mode == UntilLock && g.until.IsZero())) {
		clear(key.Passphrase)
		p.view = true
		return nil
	}
	p.lock()
	p.path, p.data, p.db, p.view = path, data, db, true
	p.enable(mode, time.Now)
	return nil
}

func id(e *kp.Entry) string { return hex.EncodeToString(e.UUID[:]) }
func login(e *kp.Entry) Login {
	return Login{id(e), e.GetContent("Title"), e.GetContent("URL"), e.GetContent("UserName"), e.GetContent("Password"), e.GetContent("otp")}
}
func visit(db *kp.Database, agents bool, fn func(*kp.Group, int)) {
	var walk func([]kp.Group)
	walk = func(gs []kp.Group) {
		for i := range gs {
			g := &gs[i]
			if !db.Content.Meta.RecycleBinUUID.IsZero() && g.UUID == db.Content.Meta.RecycleBinUUID || agents && g.EnableSearching.Valid && !g.EnableSearching.Bool {
				continue
			}
			for j := len(g.Entries) - 1; j >= 0; j-- {
				e := &g.Entries[j]
				if agents && e.Times.Expires.Bool && (e.Times.ExpiryTime == nil || !time.Now().Before(e.Times.ExpiryTime.Time)) {
					continue
				}
				fn(g, j)
			}
			walk(g.Groups)
		}
	}
	walk(db.Content.Root.Groups)
}

func (p *Provider) List() []Login {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []Login
	if p.view {
		visit(p.db, false, func(g *kp.Group, i int) { out = append(out, login(&g.Entries[i])) })
	}
	slices.SortFunc(out, func(a, b Login) int { return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)) })
	return out
}

func (p *Provider) entries(s site.Site) []vault.Entry {
	var all []vault.Entry
	visit(p.db, true, func(g *kp.Group, i int) {
		e := &g.Entries[i]
		for _, k := range []string{"Title", "UserName", "URL"} {
			if v := e.Get(k); v != nil && v.Value.Protected.Bool {
				return
			}
		}
		l := login(e)
		all = append(all, vault.Entry{ID: l.ID, Name: l.Title, Username: l.Username, URLs: []string{l.URL}})
	})
	return vault.Best(all, s)
}
func (g *Grant) Find(ctx context.Context, s site.Site) ([]vault.Entry, error) {
	p := g.p
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.grant != g || g.State(ctx) != vault.Ready {
		return nil, nil
	}
	return p.entries(s), ctx.Err()
}
func (g *Grant) Get(ctx context.Context, s site.Site, key string, f vault.Field) (vault.Secret, error) {
	p := g.p
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.grant != g || g.State(ctx) != vault.Ready {
		return vault.Secret{}, vault.ErrLocked
	}
	if err := ctx.Err(); err != nil {
		return vault.Secret{}, err
	}
	if !slices.ContainsFunc(p.entries(s), func(e vault.Entry) bool { return e.ID == key }) {
		return vault.Secret{}, vault.ErrRefused
	}
	var match *kp.Entry
	count := 0
	visit(p.db, true, func(g *kp.Group, i int) {
		if id(&g.Entries[i]) == key {
			match = &g.Entries[i]
			count++
		}
	})
	if count != 1 {
		return vault.Secret{}, vault.ErrRefused
	}
	switch f {
	case vault.Code:
		return Code(match.GetContent("otp"))
	case vault.Password:
		f = "Password"
	case vault.Username:
		f = "UserName"
	default:
		return vault.Secret{}, vault.ErrNoField
	}
	value := match.GetContent(string(f))
	if value == "" {
		return vault.Secret{}, vault.ErrNoField
	}
	return vault.NewSecret([]byte(value)), nil
}

func Code(setup string) (vault.Secret, error) {
	if setup == "" {
		return vault.Secret{}, vault.ErrNoField
	}
	key, err := otp.NewKeyFromURL(setup)
	if err != nil || key.Type() != "totp" || key.Digits() != otp.DigitsSix && key.Digits() != otp.DigitsEight || key.Secret() == "" || key.Period() < 1 || key.Period() > 3600 {
		return vault.Secret{}, vault.ErrRefused
	}
	code, err := totp.GenerateCodeCustom(key.Secret(), time.Now(), totp.ValidateOpts{Period: uint(key.Period()), Digits: key.Digits(), Algorithm: key.Algorithm()})
	if err != nil {
		return vault.Secret{}, vault.ErrRefused
	}
	return vault.NewAuthenticator([]byte(code), setup)
}

func fill(e *kp.Entry, l Login) {
	for k, v := range map[string]string{"Title": l.Title, "URL": l.URL, "UserName": l.Username, "Password": l.Password, "otp": l.OTP} {
		field := e.Get(k)
		if field == nil {
			if k == "otp" && v == "" {
				continue
			}
			e.Values = append(e.Values, kp.ValueData{Key: k})
			field = &e.Values[len(e.Values)-1]
		}
		field.Value.Content = v
		if k == "Password" || k == "otp" {
			field.Value.Protected.Bool = true
		}
	}
	now := w.Now()
	e.Times.LastModificationTime = &now
}

func (p *Provider) Save(rows []Login) error {
	// Return assigned UUIDs only after a successful commit.
	ids := make([]string, len(rows))
	err := p.change(false, func(db *kp.Database) error {
		for i, l := range rows {
			if l.OTP != "" {
				if !strings.Contains(l.OTP, "://") {
					l.OTP = "otpauth://totp/Login?secret=" + url.QueryEscape(strings.ReplaceAll(l.OTP, " ", ""))
				}
				c, err := Code(l.OTP)
				if err != nil {
					return errors.New("Check the authenticator setup key.")
				}
				c.Wipe()
			}
			if l.ID == "" {
				e := kp.NewEntry()
				ids[i] = id(&e)
				fill(&e, l)
				root := &db.Content.Root.Groups[0]
				root.Entries = append(root.Entries, e)
				continue
			}
			n := 0
			visit(db, false, func(g *kp.Group, i int) {
				e := &g.Entries[i]
				if id(e) == l.ID {
					fill(e, l)
					n++
				}
			})
			if n != 1 {
				return ErrChanged
			}
		}
		return nil
	})
	if err == nil {
		for i, key := range ids {
			if key != "" {
				rows[i].ID = key
			}
		}
	}
	return err
}

func (p *Provider) Delete(key string) error {
	return p.change(true, func(db *kp.Database) error {
		n := 0
		visit(db, false, func(g *kp.Group, i int) {
			e := &g.Entries[i]
			if id(e) != key {
				return
			}
			now := w.Now()
			r := db.Content.Root
			r.DeletedObjects = append(r.DeletedObjects, kp.DeletedObjectData{UUID: e.UUID, DeletionTime: &now})
			g.Entries = slices.Delete(g.Entries, i, i+1)
			n++
		})
		if n != 1 {
			return ErrChanged
		}
		return nil
	})
}
func (p *Provider) Undo() error { return p.change(false, nil) }

// Edit an isolated copy. A failed write never changes the live database.
func (p *Provider) change(del bool, edit func(*kp.Database) error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.view {
		return vault.ErrLocked
	}
	src := p.data
	if edit == nil {
		src = p.undo
	}
	db, err := decode(src, p.db.Credentials)
	if err != nil {
		return err
	}
	if edit != nil {
		if err = edit(db); err != nil {
			return err
		}
	}
	data, err := encode(db)
	if err != nil {
		return err
	}
	if err = commit(p.path, p.data, data); err != nil {
		return err
	}
	p.undo = nil
	if del {
		p.undo = p.data
	}
	p.db, p.data = db, data
	return nil
}
