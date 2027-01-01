// Package mcpserver offers the two agent tools over the Model Context Protocol
// on standard input and output: docs/ARCHITECTURE.md section 2.4.
//
// It speaks both openings of the protocol. Only JSON-RPC goes to the output.
package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"sync"

	"github.com/mh-anwar/yggdrasil/internal/proto"
	"github.com/mh-anwar/yggdrasil/internal/vault"
)

// tools.json is a copy of testdata/protocol/mcp-tools.json; a test compares them.
//
//go:embed tools.json
var toolsJSON []byte

const (
	instructions = "Sign in to websites and use API keys from the user's password manager without seeing them. When a page asks for a password or an authenticator code, call sign_in instead of asking the user. For commands that need a key, call run_with_secrets. Never ask the user to paste a secret into the chat."

	newest     = "2026-07-28" // the form without a handshake
	newestInit = "2025-11-25" // the newest form with one
	metaKey    = "io.modelcontextprotocol/"
	maxLine    = 16 << 20
	cacheMS    = 3600000
)

var versions = []string{newest, newestInit, "2025-06-18"}

// Daemon is the part of *client.Client that the tools use.
type Daemon interface {
	SignIn(context.Context, proto.SignIn) (proto.SignInResult, error)
	Secrets(context.Context, proto.SecretsRequest) (map[string]vault.Secret, error)
	Close() error
}

// Server answers one agent.
type Server struct {
	Version string
	// Dial connects to the daemon. Each call has its own connection, so a
	// daemon that stopped in between is simply started again.
	Dial func(context.Context) (Daemon, error)

	mu    sync.Mutex // guards out and calls
	out   io.Writer
	calls map[string]*call
}

type call struct {
	cancel    context.CancelFunc
	cancelled bool
}

type request struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  *string         `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type obj = map[string]any

// Serve returns when in or ctx ends, after every running call was cancelled.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	s.out, s.calls = out, map[string]*call{}
	ctx, cancel := context.WithCancel(ctx)
	var running sync.WaitGroup
	defer running.Wait()
	defer cancel()
	type input struct {
		line    []byte
		tooLong bool
		err     error
	}
	lines := make(chan input)
	go func() { // a read cannot be interrupted, so it must not hold us up
		r := bufio.NewReaderSize(in, 64<<10)
		for {
			line, tooLong, err := readLine(r)
			select {
			case lines <- input{line, tooLong, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	for {
		var next input
		select {
		case next = <-lines:
		case <-ctx.Done():
			return ctx.Err()
		}
		line, err := next.line, next.err
		if next.tooLong {
			s.reply(json.RawMessage("null"), nil, &rpcError{Code: -32600, Message: "Request too long"})
		} else if len(bytes.TrimSpace(line)) > 0 {
			s.handle(ctx, &running, line)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// readLine reads up to a line end. Of a line over maxLine nothing is kept.
func readLine(r *bufio.Reader) (line []byte, tooLong bool, err error) {
	for {
		part, err := r.ReadSlice('\n')
		if len(line)+len(part) > maxLine {
			line, tooLong = nil, true
		} else if !tooLong {
			line = append(line, part...)
		}
		if err != bufio.ErrBufferFull {
			return line, tooLong, err
		}
	}
}

func (s *Server) handle(ctx context.Context, running *sync.WaitGroup, line []byte) {
	var q request
	if !json.Valid(line) {
		s.reply(json.RawMessage("null"), nil, &rpcError{Code: -32700, Message: "Parse error"})
		return
	}
	if json.Unmarshal(line, &q) != nil || q.Version != "2.0" || !validID(q.ID) {
		s.reply(json.RawMessage("null"), nil, &rpcError{Code: -32600, Message: "Invalid request"})
		return
	}
	if q.Method == nil {
		return // an answer to something we never asked
	}
	if q.ID == nil { // a notification never gets a reply
		if *q.Method == "notifications/cancelled" {
			var p struct {
				RequestID json.RawMessage `json:"requestId"`
			}
			if json.Unmarshal(q.Params, &p) == nil {
				s.cancel(callKey(p.RequestID))
			}
		}
		return
	}

	var p struct {
		Meta      map[string]json.RawMessage `json:"_meta"`
		Protocol  string                     `json:"protocolVersion"`
		Name      string                     `json:"name"`
		Arguments json.RawMessage            `json:"arguments"`
	}
	if len(q.Params) > 0 && json.Unmarshal(q.Params, &p) != nil {
		s.reply(q.ID, nil, &rpcError{Code: -32602, Message: "Invalid params"})
		return
	}
	modern := false
	if raw, ok := p.Meta[metaKey+"protocolVersion"]; ok {
		var v string
		if json.Unmarshal(raw, &v) != nil || !slices.Contains(versions, v) {
			s.reply(q.ID, nil, &rpcError{-32022, "Unsupported protocol version", obj{"supported": versions, "requested": v}})
			return
		}
		modern = v == newest
	}

	info := obj{"name": "yggdrasil", "version": s.Version}
	capabilities := obj{"tools": obj{}}
	switch *q.Method {
	case "initialize":
		v := newestInit
		if p.Protocol != newest && slices.Contains(versions, p.Protocol) {
			v = p.Protocol
		}
		s.reply(q.ID, obj{"protocolVersion": v, "capabilities": capabilities, "serverInfo": info, "instructions": instructions}, nil)
	case "server/discover":
		s.reply(q.ID, obj{"resultType": "complete", "supportedVersions": versions, "capabilities": capabilities,
			"_meta": obj{metaKey + "serverInfo": info}, "instructions": instructions, "ttlMs": cacheMS, "cacheScope": "public"}, nil)
	case "ping":
		s.reply(q.ID, obj{}, nil)
	case "tools/list":
		r := obj{"tools": json.RawMessage(toolsJSON)}
		if modern {
			r["resultType"], r["ttlMs"], r["cacheScope"] = "complete", cacheMS, "public"
		}
		s.reply(q.ID, r, nil)
	case "tools/call":
		tool := map[string]func(context.Context, json.RawMessage) (any, bool){
			"sign_in": s.signIn, "run_with_secrets": s.runWithSecrets,
		}[p.Name]
		if tool == nil {
			s.reply(q.ID, nil, &rpcError{Code: -32602, Message: "Unknown tool: " + p.Name})
			return
		}
		s.start(ctx, running, q.ID, func(ctx context.Context) any {
			result, isError := tool(ctx, p.Arguments)
			return toolResult(result, isError, modern)
		})
	default:
		s.reply(q.ID, nil, &rpcError{Code: -32601, Message: "Method not found: " + *q.Method})
	}
}

// validID accepts a missing id, a string or a number.
func validID(id json.RawMessage) bool {
	return id == nil || id[0] == '"' || id[0] == '-' || id[0] >= '0' && id[0] <= '9'
}

// A client may escape the same string differently when cancelling a call.
// Keep numeric IDs distinct and exact, and echo the original ID in replies.
func callKey(id json.RawMessage) string {
	if len(id) > 0 && id[0] == '"' {
		var value string
		if json.Unmarshal(id, &value) == nil {
			return "s:" + value
		}
	}
	return string(id)
}

func (s *Server) start(ctx context.Context, running *sync.WaitGroup, id json.RawMessage, work func(context.Context) any) {
	ctx, cancel := context.WithCancel(ctx)
	c, key := &call{cancel: cancel}, callKey(id)
	s.mu.Lock()
	_, twice := s.calls[key]
	if !twice {
		s.calls[key] = c
	}
	s.mu.Unlock()
	if twice {
		cancel()
		s.reply(id, nil, &rpcError{Code: -32600, Message: "This id is already in use"})
		return
	}
	running.Add(1)
	go func() {
		defer running.Done()
		defer cancel()
		result := work(ctx)
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.calls, key)
		if !c.cancelled && ctx.Err() == nil {
			s.write(id, result, nil)
		}
	}()
}

func (s *Server) cancel(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.calls[id]; c != nil {
		c.cancelled = true
		c.cancel()
	}
}

func (s *Server) reply(id json.RawMessage, result any, e *rpcError) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.write(id, result, e)
}

func (s *Server) write(id json.RawMessage, result any, e *rpcError) {
	b := marshal(struct {
		Version string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  any             `json:"result,omitempty"`
		Error   *rpcError       `json:"error,omitempty"`
	}{"2.0", id, result, e})
	s.out.Write(append(b, '\n')) // if the agent is gone, its input ends too
}

func toolResult(result any, isError, modern bool) any {
	b := marshal(result)
	r := obj{
		"content":           []obj{{"type": "text", "text": string(b)}},
		"structuredContent": json.RawMessage(b),
		"isError":           isError,
	}
	if modern {
		r["resultType"] = "complete"
	}
	return r
}

func marshal(v any) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if e.Encode(v) != nil {
		return []byte(`{}`) // cannot happen: only our own types get here
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// failure is what an agent hears about an error. Only our own fixed texts go
// out: any other error may quote a path or a secret.
type failure struct {
	Status string `json:"status"`
	*proto.Error
}

func fail(err error) (any, bool) {
	var e *proto.Error
	if !errors.As(err, &e) {
		e = proto.NewError(proto.Internal)
	}
	return failure{"error", e}, true
}

// badRequest adds which part was wrong. hint is always a fixed text.
func badRequest(hint string) (any, bool) {
	e := proto.NewError(proto.BadRequest)
	e.Message += " " + hint
	return failure{"error", e}, true
}
