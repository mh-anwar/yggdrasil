package cli

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/mh-anwar/yggdrasil/internal/proto"
)

// The texts in package proto tell an agent about "the user". A person at a
// terminal has to be told what to do instead.
func TestErrorsSpeakToThePerson(t *testing.T) {
	b, err := os.ReadFile("../../testdata/protocol/errors.json")
	if err != nil {
		t.Fatal(err)
	}
	var codes map[string]any
	if err := json.Unmarshal(b, &codes); err != nil || len(codes) < 30 {
		t.Fatal(err, len(codes))
	}
	for code := range codes {
		text := explain(proto.NewError(code))
		if text == "" || strings.Contains(strings.ToLower(text), "the user") {
			t.Errorf("%s: %q", code, text)
		}
	}
}

func TestNamesCannotControlTheTerminal(t *testing.T) {
	e := proto.NewError(proto.AmbiguousAccount)
	e.Accounts = []proto.Account{{Account: "a\x1b]0;x\x07\nb", Name: "n\r\u202e", Vault: "v"}}
	if s := explain(e); strings.ContainsAny(s, "\x1b\x07\r\u202e") || strings.Count(s, "\n") != 1 {
		t.Errorf("%q", s)
	}
}

func TestParseRef(t *testing.T) {
	for in, want := range map[string]proto.SecretRef{
		"K=github.com":                  {URL: "github.com"},
		"K=github.com#api-key":          {URL: "github.com", Field: "api-key"},
		"K=https://github.com/a#x y":    {URL: "https://github.com/a", Field: "x y"},
		"K=mo@example.com@github.com#t": {URL: "github.com", Account: "mo@example.com", Field: "t"},
		"K=keepassxc:01@github.com":     {URL: "github.com", Account: "keepassxc:01"},
		"K=https://medium.example/@mo":  {URL: "https://medium.example/@mo"},
		"K=github.com=x":                {URL: "github.com=x"},
	} {
		name, got, err := parseRef(in)
		if err != nil || name != "K" || got != want {
			t.Errorf("%s: %s %+v %v", in, name, got, err)
		}
	}
	for _, in := range []string{"", "K", "K=", "=x", "K-A=x", "K=x#", "K=@x", "K=x@"} {
		var u usageError
		if _, _, err := parseRef(in); !errors.As(err, &u) {
			t.Errorf("%q: %v", in, err)
		}
	}
}
