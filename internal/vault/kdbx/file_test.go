package kdbx

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/mh-anwar/yggdrasil/internal/site"
	"github.com/mh-anwar/yggdrasil/internal/vault"
	kp "github.com/tobischo/gokeepasslib/v3"
	w "github.com/tobischo/gokeepasslib/v3/wrappers"
)

func TestFileTransactions(t *testing.T) {
	var p Provider
	path := filepath.Join(t.TempDir(), "test.kdbx")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(p.Open(path, "fiction", true, false))
	must(p.Save([]Login{{Title: "Mailbox", URL: "https://example.test", Password: "invented-value"}}))
	item := p.List()[0]
	page, err := site.Page(item.URL)
	must(err)
	if _, err = p.Get(t.Context(), page, item.ID, vault.Password); err != vault.ErrLocked {
		t.Fatal("access without opt-in")
	}
	must(p.Delete(item.ID))
	must(p.Undo())
	if p.List()[0] != item {
		t.Fatal("undo lost fields")
	}
	p.Lock()
	if p.Save([]Login{item}) == nil {
		t.Fatal("saved a stale draft")
	}
	if p.Open(path, "incorrect", false, false) == nil {
		t.Fatal("wrong password accepted")
	}
	must(p.Open(path, "fiction", false, true))
	secret, err := p.Get(t.Context(), page, item.ID, vault.Password)
	must(err)
	if string(secret.Reveal()) != item.Password {
		t.Fatal("wrong value after reopen")
	}
	secret.Wipe()
	other, err := site.Page("https://other.test")
	must(err)
	if _, err = p.Get(t.Context(), other, item.ID, vault.Password); err != vault.ErrRefused {
		t.Fatal("wrong site accepted")
	}
	original, err := os.ReadFile(path)
	must(err)
	if bytes.Contains(original, []byte(item.Password)) {
		t.Fatal("plaintext")
	}
	damaged := original[:len(original)/2]
	must(os.WriteFile(path, damaged, 0600))
	if !errors.Is(p.Delete(item.ID), ErrChanged) {
		t.Fatal("external edit missed")
	}
	b, err := os.ReadFile(path)
	must(err)
	if !bytes.Equal(b, damaged) || len(p.List()) != 1 {
		t.Fatal("failed save changed file or window")
	}
	p.Lock()
	if p.Open(path, "fiction", false, false) == nil {
		t.Fatal("truncated file accepted")
	}
}

// A provider edit must retain more than the five fields shown in the form.
func TestEditKeepsOtherData(t *testing.T) {
	db := kp.NewDatabase(kp.WithDatabaseKDBXVersion41())
	db.Credentials = kp.NewPasswordCredentials("fixture")
	e := &db.Content.Root.Groups[0].Entries[0]
	fill(e, Login{Title: "Example", Password: "sample"})
	e.Values = append(e.Values, kp.ValueData{Key: "Other", Value: kp.V{Content: "untouched", Protected: w.NewBoolWrapper(true)}})
	e.Binaries = append(e.Binaries, db.AddBinary([]byte("data")).CreateReference("file"))
	b, err := encode(db)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "custom.kdbx")
	if err = os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	var p Provider
	if err = p.Open(path, "fixture", false, false); err != nil {
		t.Fatal(err)
	}
	edit := p.List()[0]
	edit.Title = "Changed"
	if err = p.Save([]Login{edit}); err != nil {
		t.Fatal(err)
	}
	p.Lock()
	if err = p.Open(path, "fixture", false, false); err != nil {
		t.Fatal(err)
	}
	got := p.db.Content.Root.Groups[0].Entries[0]
	if got.GetContent("Other") != "untouched" || got.GetContent("Title") != "Changed" || len(got.Binaries) != 1 {
		t.Fatal("lost entry data")
	}
	content, err := got.Binaries[0].Find(p.db).GetContentBytes()
	if err != nil || string(content) != "data" {
		t.Fatal("attachment changed")
	}
}

func TestCSVPreview(t *testing.T) {
	path := filepath.Join(t.TempDir(), "export.csv")
	for _, src := range []string{
		"\ufeffname,url,username,password\r\nMail,https://example.test,jules,\"a,b\"",
		"Title,Url,Username,Password,OTPAuth,Notes\nMail,https://example.test,jules,\"a,b\",,\"one\ntwo\"",
		"type,name,login_uri,login_username,login_password,login_totp\nlogin,Mail,https://example.test,jules,\"a,b\",\nnote,Ignore,,,other,",
	} {
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		rows, err := Preview(path, "")
		if err != nil || len(rows) != 1 || rows[0] != (Login{Title: "Mail", URL: "https://example.test", Username: "jules", Password: "a,b"}) {
			t.Fatal("wrong import preview")
		}
	}
}
