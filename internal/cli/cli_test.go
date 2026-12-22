package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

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
		"K=https://medium.com/@mo":      {URL: "https://medium.com/@mo"},
		"K=192.168.1.5#x":               {URL: "192.168.1.5", Field: "x"},
	} {
		name, got, err := parseRef(in)
		if err != nil || name != "K" || got != want {
			t.Errorf("%s: %s %+v %v", in, name, got, err)
		}
	}
	for _, in := range []string{"", "K", "K=", "=x", "K-A=x", "K=x#", "K=@x", "K=x@", "K=sk_live_0123456789abcdef", "K=ghp0123456789abcdef#x", "K=github.com=x", "K=com"} {
		var u usageError
		if _, _, err := parseRef(in); !errors.As(err, &u) {
			t.Errorf("%q: %v", in, err)
		} else if strings.Contains(err.Error(), "0123456789") {
			t.Errorf("a key typed by mistake is repeated: %v", err)
		}
	}
}

type endless struct{ io.ReadSeeker }

func (endless) Read([]byte) (int, error) { select {} }

func TestHostilePicture(t *testing.T) {
	pictureTime = 20 * time.Millisecond
	if _, err := readQR(context.Background(), endless{}); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Error(err)
	}
	pictureTime = time.Hour
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if _, err := readQR(ctx, endless{}); err != errStopped {
		t.Error(err)
	}
}

func TestHistoryNamesTheProgram(t *testing.T) {
	got := historyLine([]byte(`{"v":1,"time":"2026-01-01T00:02:00.000Z","agent":"a","use":"command","site":"x.example","outcome":"released","program":"/usr/bin/sh","inline":true,"names":["K"]}`))
	if !strings.Contains(got, "run /usr/bin/sh, which runs what it is given, with K from x.example: allowed") {
		t.Error(got)
	}
	got = historyLine([]byte(`{"v":1,"time":"2026-01-01T00:02:00.000Z","use":"rules","outcome":"changed","via":"browser","rule":{"agent":"a","site":"x.example","use":"command","program":"/usr/bin/gh","action":"allow"}}`))
	if !strings.Contains(got, "(command /usr/bin/gh)") {
		t.Error(got)
	}
}
