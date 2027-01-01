package kdbx

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	kp "github.com/tobischo/gokeepasslib/v3"
)

var ErrImport = errors.New("No logins found. Choose a KeePass file or a CSV export with a password column.")

// Preview never writes the source. Only standard login fields are copied.
func Preview(path, password string) (out []Login, err error) {
	defer func() {
		if recover() != nil {
			out = nil
			err = ErrImport
		}
	}()
	b, err := read(path)
	if err != nil {
		return nil, ErrOpen
	}
	defer clear(b)
	if !strings.HasSuffix(strings.ToLower(path), ".csv") {
		db := kp.NewDatabase()
		db.Credentials = kp.NewPasswordCredentials(password)
		defer clear(db.Credentials.Passphrase)
		if kp.NewDecoder(bytes.NewReader(b)).Decode(db) != nil || db.UnlockProtectedEntries() != nil {
			return nil, ErrOpen
		}
		visit(db, false, func(g *kp.Group, i int) { l := login(&g.Entries[i]); l.ID = ""; out = append(out, l) })
	} else {
		if !utf8.Valid(b) || bytes.ContainsRune(b, 0) {
			return nil, ErrImport
		}
		r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))))
		header, e := r.Read()
		if e != nil {
			return nil, ErrImport
		}
		columns := map[string]int{}
		for i, h := range header {
			columns[strings.ToLower(strings.TrimSpace(h))] = i
		}
		for {
			row, e := r.Read()
			if e == io.EOF {
				break
			}
			if e != nil {
				return nil, ErrImport
			}
			get := func(keys ...string) string {
				for _, key := range keys {
					if i, ok := columns[key]; ok {
						return row[i]
					}
				}
				return ""
			}
			if kind := get("type"); kind != "" && !strings.EqualFold(kind, "login") {
				continue
			}
			l := Login{Title: get("title", "name"), URL: get("url", "website", "login_uri", "login_url"), Username: get("username", "login_username"), Password: get("password", "login_password"), OTP: get("otp", "totp", "login_totp", "one-time password", "otpauth")}
			if l.Password == "" {
				continue
			}
			if l.Title == "" {
				l.Title = l.URL
			}
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		return nil, ErrImport
	}
	return out, nil
}
