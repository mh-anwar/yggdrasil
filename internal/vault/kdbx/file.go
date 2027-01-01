// Package kdbx manages a single password-protected KeePass 4 file.
package kdbx

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	kp "github.com/tobischo/gokeepasslib/v3"
)

var (
	ErrOpen    = errors.New("Check the file and master password. Choose a password-only KeePass 4 database.")
	ErrSave    = errors.New("Could not save. Check free space and folder permissions.")
	ErrChanged = errors.New("The file changed elsewhere. Lock and reopen it before editing.")
	ErrFormat  = errors.New("This file contains unsupported data. Edit it in KeePassXC.")
)

func read(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 128<<20 {
		return nil, ErrOpen
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, ErrOpen
	}
	return b, nil
}

func decode(data []byte, key *kp.DBCredentials) (db *kp.Database, err error) {
	defer func() {
		if recover() != nil {
			db = nil
			err = ErrOpen
		}
	}()
	if len(data) < 12 || binary.LittleEndian.Uint16(data[10:]) != 4 {
		return nil, ErrOpen
	}
	db = kp.NewDatabase()
	db.Credentials = key
	if kp.NewDecoder(bytes.NewReader(data)).Decode(db) != nil || db.Content.Root == nil || db.Content.Meta == nil || len(db.Content.Root.Groups) != 1 {
		return nil, ErrOpen
	}
	// Refuse to rewrite extensions the upstream XML decoder would discard.
	raw := db.Content.RawData
	for len(raw) >= 5 {
		kind, n := raw[0], int(binary.LittleEndian.Uint32(raw[1:]))
		raw = raw[5+n:]
		if kind == 0 {
			break
		}
	}
	encoded, e := xml.Marshal(db.Content)
	if e != nil || !represented(raw, encoded) {
		return nil, ErrFormat
	}
	clear(db.Content.RawData)
	db.Content.RawData = nil
	if db.UnlockProtectedEntries() != nil {
		return nil, ErrOpen
	}
	return db, nil
}

// Compare element paths and attribute names before changing anything. Custom
// fields, groups, attachments and histories stay in the library's full tree.
func represented(original, encoded []byte) bool {
	counts := map[string]int{}
	for i, b := range [][]byte{encoded, original} {
		d := xml.NewDecoder(bytes.NewReader(b))
		var path []string
		check := func(name string) bool {
			if i == 0 {
				counts[name]++
			} else {
				counts[name]--
			}
			return counts[name] >= 0
		}
		for {
			t, err := d.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				return false
			}
			switch x := t.(type) {
			case xml.StartElement:
				path = append(path, x.Name.Space+"|"+x.Name.Local)
				p := strings.Join(path, "/")
				if !check(p) {
					return false
				}
				for _, a := range x.Attr {
					if !check(p + "@" + a.Name.Space + "|" + a.Name.Local) {
						return false
					}
				}
			case xml.EndElement:
				path = path[:len(path)-1]
			}
		}
	}
	return true
}

func encode(db *kp.Database) (out []byte, err error) {
	defer func() {
		if recover() != nil {
			out = nil
			err = ErrSave
		}
	}()
	h := db.Header.FileHeaders
	rand.Read(h.MasterSeed)
	rand.Read(h.EncryptionIV)
	rand.Read(db.Content.InnerHeader.InnerRandomStreamKey)
	var buf bytes.Buffer
	if db.LockProtectedEntries() != nil || kp.NewEncoder(&buf).Encode(db) != nil || db.UnlockProtectedEntries() != nil {
		return nil, ErrSave
	}
	return buf.Bytes(), nil
}

func stage(path string, data []byte) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".ygg-*.kdbx")
	if err != nil {
		return "", ErrSave
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if f.Close() != nil || err != nil {
		os.Remove(f.Name())
		return "", ErrSave
	}
	return f.Name(), nil
}

func commit(path string, old, next []byte) error {
	tmp, err := stage(path, next)
	if err != nil {
		return err
	}
	remove := true
	defer func() {
		if remove {
			os.Remove(tmp)
		}
	}()
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return ErrSave
	}
	defer dir.Close()
	if old == nil {
		if os.Link(tmp, path) != nil {
			return ErrSave
		}
	} else {
		same := func() bool { b, e := read(path); return e == nil && bytes.Equal(b, old) }
		if !same() {
			return ErrChanged
		}
		backup, e := stage(path, old)
		if e != nil {
			return e
		}
		defer os.Remove(backup)
		name := func(n int) string { return path + ".ygg-" + strconv.Itoa(n) + ".bak" }
		for i := 3; i > 1; i-- {
			if e = os.Rename(name(i-1), name(i)); e != nil && !os.IsNotExist(e) {
				return ErrSave
			}
		}
		if os.Rename(backup, name(1)) != nil || dir.Sync() != nil {
			return ErrSave
		}
		if !same() {
			return ErrChanged
		}
		remove, err = replace(tmp, path, old)
		if err != nil {
			return err
		}
	}
	if dir.Sync() != nil {
		return ErrSave
	}
	return nil
}
