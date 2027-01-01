package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

const fixtures = "../../testdata/protocol/"

func TestToolsAreTheContract(t *testing.T) {
	want, err := os.ReadFile(fixtures + "mcp-tools.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(want, toolsJSON) {
		t.Error("tools.json differs from testdata/protocol/mcp-tools.json: copy it")
	}
}

type fake struct {
	signIn  func(context.Context, proto.SignIn) (proto.SignInResult, error)
	secrets func(context.Context, proto.SecretsRequest) (map[string]vault.Secret, error)
}

func (f fake) SignIn(ctx context.Context, r proto.SignIn) (proto.SignInResult, error) {
	return f.signIn(ctx, r)
}
func (f fake) Secrets(ctx context.Context, r proto.SecretsRequest) (map[string]vault.Secret, error) {
	return f.secrets(ctx, r)
}
func (f fake) Close() error { return nil }

type session struct {
	t    *testing.T
	in   io.WriteCloser
	out  *bufio.Reader
	done chan error
}

func serve(t *testing.T, d Daemon) *session {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := &session{t, inW, bufio.NewReader(outR), make(chan error, 1)}
	go func() {
		srv := Server{Version: "0.1.0", Dial: func(context.Context) (Daemon, error) { return d, nil }}
		s.done <- srv.Serve(context.Background(), inR, outW)
		outW.Close()
	}()
	t.Cleanup(func() { inW.Close(); outR.Close() })
	return s
}

func (s *session) send(line string) { io.WriteString(s.in, line+"\n") }

func (s *session) read() string {
	s.t.Helper()
	got := make(chan string, 1)
	go func() { l, _ := s.out.ReadString('\n'); got <- l }()
	select {
	case l := <-got:
		return l
	case <-time.After(5 * time.Second):
		s.t.Fatal("no answer")
		return ""
	}
}

func equalJSON(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("not JSON: %q", got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestFixtures(t *testing.T) {
	b, err := os.ReadFile(fixtures + "mcp.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string
		Request  json.RawMessage
		Response json.RawMessage
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			d := fake{
				// The daemon's answer is the one inside the wanted response.
				signIn: func(_ context.Context, q proto.SignIn) (r proto.SignInResult, err error) {
					var want struct {
						Result struct {
							IsError           bool
							StructuredContent json.RawMessage
						}
					}
					json.Unmarshal(c.Response, &want)
					if want.Result.IsError {
						e := new(proto.Error)
						json.Unmarshal(want.Result.StructuredContent, e)
						return r, e
					}
					json.Unmarshal(want.Result.StructuredContent, &r)
					return r, nil
				},
				secrets: func(_ context.Context, q proto.SecretsRequest) (map[string]vault.Secret, error) {
					m := map[string]vault.Secret{}
					for name := range q.Secrets {
						m[name] = vault.NewSecret([]byte("test-value-0123456789"))
					}
					return m, nil
				},
			}
			s := serve(t, d)
			var one bytes.Buffer
			json.Compact(&one, c.Request)
			line := one.String()
			if strings.HasPrefix(line, `"`) { // a line that is not JSON
				json.Unmarshal(c.Request, &line)
			}
			s.send(line)
			if c.Response == nil || string(c.Response) == "null" {
				s.send(`{"jsonrpc":"2.0","id":99,"method":"ping"}`)
				equalJSON(t, s.read(), `{"jsonrpc":"2.0","id":99,"result":{}}`)
				return
			}
			equalJSON(t, s.read(), string(c.Response))
		})
	}
}

func toolCall(id, tool, args string) string {
	return `{"jsonrpc":"2.0","id":` + id + `,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + args + `}}`
}

func TestParallelAndCancel(t *testing.T) {
	entered := make(chan string, 3)
	release := make(chan struct{})
	gone := make(chan string, 3)
	s := serve(t, fake{signIn: func(ctx context.Context, q proto.SignIn) (proto.SignInResult, error) {
		entered <- q.URL
		if q.URL == "https://quick" {
			return proto.NewSignInResult("signed_in", ""), nil
		}
		select {
		case <-ctx.Done():
			gone <- q.URL
			return proto.SignInResult{}, proto.NewError(proto.Cancelled)
		case <-release:
			return proto.NewSignInResult("signed_in", ""), nil
		}
	}})
	s.send(toolCall("1", "sign_in", `{"url":"https://slow"}`))
	<-entered
	s.send(toolCall("2", "sign_in", `{"url":"https://quick"}`))
	if got := s.read(); !strings.Contains(got, `"id":2`) {
		t.Fatalf("the second call waited for the first: %s", got)
	}
	s.send(toolCall(`"1"`, "sign_in", `{"url":"https://dropped"}`))
	<-entered
	<-entered
	s.send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"\u0031"}}`)
	select {
	case u := <-gone:
		if u != "https://dropped" {
			t.Fatalf("cancelled %s", u)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the call was not cancelled")
	}
	close(release)
	if got := s.read(); !strings.Contains(got, `"id":1`) {
		t.Fatalf("a cancelled call was answered: %s", got)
	}
}

func TestEndOfInputCancels(t *testing.T) {
	entered, gone := make(chan bool, 1), make(chan bool, 1)
	s := serve(t, fake{signIn: func(ctx context.Context, q proto.SignIn) (proto.SignInResult, error) {
		entered <- true
		<-ctx.Done()
		gone <- true
		return proto.SignInResult{}, ctx.Err()
	}})
	s.send(toolCall("1", "sign_in", `{"url":"https://a"}`))
	<-entered
	s.in.Close()
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		t.Fatal("still running")
	}
	if len(gone) != 1 {
		t.Error("the call was not cancelled")
	}
	if b, _ := io.ReadAll(s.out); len(b) > 0 {
		t.Errorf("wrote %s", b)
	}
}

// An agent may only choose what the contract lets it choose, and a mistake
// must never reach the daemon.
func TestBadArguments(t *testing.T) {
	d := fake{
		signIn: func(context.Context, proto.SignIn) (proto.SignInResult, error) {
			t.Error("reached the daemon")
			return proto.SignInResult{}, nil
		},
		secrets: func(context.Context, proto.SecretsRequest) (map[string]vault.Secret, error) {
			t.Error("reached the daemon")
			return nil, nil
		},
	}
	many := `{"argv":["true"],"secrets":{` + strings.Repeat(`"A":{"url":"a"},`, 1)
	for i := range 17 {
		many += `"A` + string(rune('a'+i)) + `":{"url":"a"},`
	}
	many = strings.TrimSuffix(many, ",") + "}}"
	for _, c := range [][2]string{
		{"sign_in", `{}`}, {"sign_in", `null`}, {"sign_in", `[]`}, {"sign_in", `{"url":"https://a","password":"x"}`},
		{"sign_in", `{"url":"https://a","agent":"other"}`}, {"sign_in", `{"url":"https://a","tab_id":"1"}`},
		{"run_with_secrets", `{"argv":[],"secrets":{"A":{"url":"a"}}}`}, {"run_with_secrets", `{"argv":["true"],"secrets":{}}`},
		{"run_with_secrets", `{"argv":["true"],"secrets":{"A":{"url":"a"}},"timeout_seconds":0}`},
		{"run_with_secrets", `{"argv":["true"],"secrets":{"A":{"url":"a"}},"timeout_seconds":1801}`},
		{"run_with_secrets", `{"argv":["true"],"secrets":{"A":{"url":"a"}},"env":{}}`},
		{"run_with_secrets", `{"argv":["./missing"],"secrets":{"BAD-NAME":{"url":"example.com"}}}`},
		{"run_with_secrets", `{"argv":["true"],"secrets":{"A":{"url":"example.com","field":"` + strings.Repeat("a", proto.MaxName+1) + `"}}}`},
		{"run_with_secrets", many},
	} {
		s := serve(t, d)
		s.send(toolCall("1", c[0], c[1]))
		if got := s.read(); !strings.Contains(got, `"code":"bad_request"`) || !strings.Contains(got, `"isError":true`) {
			t.Errorf("%s: %s", c, got)
		}
	}
}

type leaky struct{}

func (leaky) Error() string { return "could not use hunter2 at /home/me/secret" }

func TestForeignErrorTextStaysInside(t *testing.T) {
	s := serve(t, fake{signIn: func(context.Context, proto.SignIn) (proto.SignInResult, error) {
		return proto.SignInResult{}, leaky{}
	}})
	s.send(toolCall("1", "sign_in", `{"url":"https://a"}`))
	if got := s.read(); strings.Contains(got, "hunter2") || !strings.Contains(got, `"code":"internal"`) {
		t.Error(got)
	}
}

func TestOutputLimitAndBytes(t *testing.T) {
	var c capped
	for range 3 {
		if n, err := c.Write(bytes.Repeat([]byte("é"), maxOutput/4)); n != maxOutput/2 || err != nil {
			t.Fatal(n, err)
		}
	}
	if len(c.b) != maxOutput || !c.cut {
		t.Errorf("%d bytes, cut %v", len(c.b), c.cut)
	}
	c = capped{b: []byte("ok\xff")}
	if c.text() != "ok\uFFFD" {
		t.Errorf("%q", c.text())
	}
}

func TestJunk(t *testing.T) {
	s := serve(t, fake{})
	for line, code := range map[string]string{
		`[]`: "-32600", `7`: "-32600", `{"id":1,"method":"ping"}`: "-32600",
		`{"jsonrpc":"2.0","id":{},"method":"ping"}`: "-32600", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":[1]}`: "-32602",
	} {
		s.send(line)
		if got := s.read(); !strings.Contains(got, code) {
			t.Errorf("%s: %s", line, got)
		}
	}
	// None of these has an answer; the ping after them is the next line.
	s.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	s.send(`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"sign_in"}}`)
	s.send(`{"jsonrpc":"2.0","id":5,"result":{}}`)
	s.send("")
	s.send(`{"jsonrpc":"2.0","id":6,"method":"ping"}`)
	equalJSON(t, s.read(), `{"jsonrpc":"2.0","id":6,"result":{}}`)
}

func TestTooLongLineIsDropped(t *testing.T) {
	r := bufio.NewReader(strings.NewReader(strings.Repeat("x", maxLine+1) + "\nnext\n"))
	if l, long, err := readLine(r); l != nil || !long || err != nil {
		t.Fatal(len(l), long, err)
	}
	if l, long, err := readLine(r); string(l) != "next\n" || long || err != nil {
		t.Fatal(string(l), long, err)
	}
}
