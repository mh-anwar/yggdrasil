// Package otpimport reads the setup of authenticator codes from what sites and
// phone apps give out: links, plain keys and QR codes.
//
// Errors never quote the input, since it is the secret.
package otpimport

import (
	"encoding/base32"
	"encoding/base64"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/mh-anwar/yggdrasil/internal/vault"
)

// Code is the setup of one authenticator code.
type Code struct {
	Issuer, Name string       // may be empty
	Key          vault.Secret // base32, upper case, without padding
	Digits       int
	Period       int    // seconds
	Algorithm    string // SHA1, SHA256 or SHA512
	Steam        bool
}

var (
	ErrCounter = errors.New("this code is based on a counter instead of the time, which is not supported. Set up the authenticator again in the site's security settings and choose the time-based kind")
	ErrFormat  = errors.New("this is neither an otpauth:// link nor a setup key. A setup key has only the letters A to Z and the digits 2 to 7")
)

// Parse reads a link or a key. Only an export of Google Authenticator gives
// more than one code. rest says how many more pictures that export has.
func Parse(text string) (codes []Code, rest int, err error) {
	text = strings.TrimSpace(text)
	scheme, _, link := strings.Cut(text, "://")
	if !link {
		key, err := normalize(text)
		if err != nil {
			return nil, 0, err
		}
		return []Code{{Key: key, Digits: 6, Period: 30, Algorithm: "SHA1"}}, 0, nil
	}
	switch strings.ToLower(scheme) {
	case "steam":
		key, err := normalize(text[len("steam://"):])
		if err != nil {
			return nil, 0, err
		}
		return []Code{steam(key)}, 0, nil
	case "otpauth":
		c, err := parseLink(text)
		if err != nil {
			return nil, 0, err
		}
		return []Code{c}, 0, nil
	case "otpauth-migration":
		return parseMigration(text)
	}
	return nil, 0, ErrFormat
}

func steam(key vault.Secret) Code {
	return Code{Issuer: "Steam", Key: key, Digits: 5, Period: 30, Algorithm: "SHA1", Steam: true}
}

// normalize accepts lower case and the spaces or dashes sites group keys with.
func normalize(s string) (vault.Secret, error) {
	s = strings.ToUpper(strings.NewReplacer(" ", "", "\u00a0", "", "\t", "", "-", "").Replace(s))
	s = strings.TrimRight(s, "=")
	b, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(s)
	if err != nil {
		return vault.Secret{}, ErrFormat
	}
	n := len(b)
	clear(b)
	if n < 5 {
		return vault.Secret{}, errors.New("this setup key is too short. Check that you copied all of it")
	}
	return vault.NewSecret([]byte(s)), nil
}

func parseLink(text string) (Code, error) {
	u, err := url.Parse(text)
	if err != nil {
		return Code{}, ErrFormat
	}
	switch strings.ToLower(u.Host) {
	case "hotp":
		return Code{}, ErrCounter
	case "totp", "steam":
	default:
		return Code{}, ErrFormat
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || u.User != nil || u.Fragment != "" {
		return Code{}, ErrFormat
	}
	for _, key := range []string{"secret", "period", "digits", "algorithm", "encoder", "issuer"} {
		if len(q[key]) > 1 {
			return Code{}, ErrFormat
		}
	}
	c := Code{Digits: 6, Period: 30, Algorithm: "SHA1"}
	c.Issuer, c.Name = label(strings.TrimPrefix(u.Path, "/"), q.Get("issuer"))
	if strings.EqualFold(u.Host, "steam") || strings.EqualFold(q.Get("encoder"), "steam") || strings.EqualFold(c.Issuer, "Steam") && q.Get("digits") == "5" {
		key, err := normalize(q.Get("secret"))
		if err != nil {
			return Code{}, err
		}
		s := steam(key)
		s.Name = c.Name
		return s, nil
	}
	if v := q.Get("digits"); v != "" {
		if c.Digits, err = strconv.Atoi(v); err != nil || c.Digits < 6 || c.Digits > 10 {
			return Code{}, errors.New("this link asks for a number of digits that no authenticator uses")
		}
	}
	if v := q.Get("period"); v != "" {
		if c.Period, err = strconv.Atoi(v); err != nil || c.Period < 1 || c.Period > 3600 {
			return Code{}, errors.New("this link has a time step that no authenticator uses")
		}
	}
	if v := q.Get("algorithm"); v != "" {
		v = strings.ToUpper(strings.ReplaceAll(v, "-", ""))
		v = strings.TrimPrefix(v, "HMAC")
		if v != "SHA1" && v != "SHA256" && v != "SHA512" {
			return Code{}, errors.New("this link uses a way of computing codes that is not supported")
		}
		c.Algorithm = v
	}
	if c.Key, err = normalize(q.Get("secret")); err != nil {
		return Code{}, err
	}
	return c, nil
}

// label splits "Issuer:name".
func label(text, issuer string) (string, string) {
	before, after, ok := strings.Cut(text, ":")
	if !ok {
		return issuer, strings.TrimSpace(text)
	}
	if issuer == "" {
		issuer = strings.TrimSpace(before)
	}
	return issuer, strings.TrimSpace(after)
}

// Link is the form the daemon takes.
func (c Code) Link() vault.Secret {
	key := c.Key.Reveal()
	if c.Steam {
		return vault.NewSecret(append([]byte("steam://"), key...))
	}
	name := c.Name
	if name == "" {
		name = "account"
	}
	if c.Issuer != "" {
		name = c.Issuer + ":" + name
	}
	b := []byte("otpauth://totp/" + url.PathEscape(name) + "?secret=")
	b = append(b, key...)
	if c.Issuer != "" {
		issuer := strings.ReplaceAll(url.QueryEscape(c.Issuer), "+", "%20")
		b = append(b, "&issuer="+issuer...)
	}
	if c.Algorithm != "SHA1" {
		b = append(b, "&algorithm="+c.Algorithm...)
	}
	if c.Digits != 6 {
		b = append(b, "&digits="+strconv.Itoa(c.Digits)...)
	}
	if c.Period != 30 {
		b = append(b, "&period="+strconv.Itoa(c.Period)...)
	}
	return vault.NewSecret(b)
}

// Label names the code for the user.
func (c Code) Label() string {
	switch {
	case c.Issuer != "" && c.Name != "":
		return c.Issuer + " (" + c.Name + ")"
	case c.Issuer != "":
		return c.Issuer
	case c.Name != "":
		return c.Name
	}
	return "unnamed"
}

var errExport = errors.New("this export from Google Authenticator could not be read. Take the picture again so that the whole QR code is sharp")

// parseMigration reads what "Transfer codes" of Google Authenticator shows: a
// protocol buffer in base64.
//
//	1 repeated: 1 key, 2 name, 3 issuer, 4 algorithm, 5 digits, 6 type
//	3 number of pictures, 4 which of them this is
func parseMigration(text string) (codes []Code, rest int, err error) {
	u, err := url.Parse(text)
	if err != nil {
		return nil, 0, errExport
	}
	data := strings.ReplaceAll(u.Query().Get("data"), " ", "+") // a plus that was not escaped
	data = strings.NewReplacer("-", "+", "_", "/").Replace(strings.TrimRight(data, "="))
	b, err := base64.RawStdEncoding.DecodeString(data)
	if err != nil || len(b) == 0 {
		return nil, 0, errExport
	}
	defer clear(b)
	pictures, counters := uint64(1), 0
	err = fields(b, func(n int, v uint64, body []byte) error {
		if n == 3 {
			pictures = v
		}
		if n != 1 || body == nil {
			return nil
		}
		var name, issuer string
		var algorithm, digits, kind uint64
		c := Code{Digits: 6, Period: 30, Algorithm: "SHA1"}
		err := fields(body, func(n int, v uint64, body []byte) error {
			switch n {
			case 1:
				key := make([]byte, base32.StdEncoding.WithPadding(base32.NoPadding).EncodedLen(len(body)))
				base32.StdEncoding.WithPadding(base32.NoPadding).Encode(key, body)
				c.Key = vault.NewSecret(key)
			case 2:
				name = string(body)
			case 3:
				issuer = string(body)
			case 4:
				algorithm = v
			case 5:
				digits = v
			case 6:
				kind = v
			}
			return nil
		})
		if err != nil {
			return err
		}
		if kind == 1 {
			counters++
			return nil
		}
		c.Issuer, c.Name = label(name, issuer)
		if digits == 2 {
			c.Digits = 8
		}
		switch algorithm {
		case 0, 1:
		case 2:
			c.Algorithm = "SHA256"
		case 3:
			c.Algorithm = "SHA512"
		default:
			return nil // MD5: nothing can compute it
		}
		if len(c.Key.Reveal()) > 0 {
			codes = append(codes, c)
		}
		return nil
	})
	if err != nil {
		return nil, 0, errExport
	}
	if len(codes) == 0 {
		if counters > 0 {
			return nil, 0, ErrCounter
		}
		return nil, 0, errExport
	}
	if pictures > 1 && pictures < 1000 {
		rest = int(pictures) - 1
	}
	return codes, rest, nil
}

// fields walks one protocol buffer message.
func fields(b []byte, yield func(n int, v uint64, body []byte) error) error {
	number := func() (uint64, bool) {
		var v uint64
		for shift := 0; shift < 64 && len(b) > 0; shift += 7 {
			c := b[0]
			b = b[1:]
			v |= uint64(c&0x7f) << shift
			if c < 0x80 {
				return v, true
			}
		}
		return 0, false
	}
	for len(b) > 0 {
		tag, ok := number()
		if !ok {
			return errExport
		}
		var v uint64
		var body []byte
		switch tag & 7 {
		case 0:
			if v, ok = number(); !ok {
				return errExport
			}
		case 2:
			n, ok := number()
			if !ok || n > uint64(len(b)) {
				return errExport
			}
			body, b = b[:n:n], b[n:]
		default:
			return errExport
		}
		if err := yield(int(tag>>3), v, body); err != nil {
			return err
		}
	}
	return nil
}
