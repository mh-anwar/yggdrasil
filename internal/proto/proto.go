// Package proto holds the messages between client, daemon, native host and
// extension: docs/ARCHITECTURE.md section 2, testdata/protocol/messages.
//
// The type and id of a message are not fields of its struct. Encode adds them
// and Decode returns them beside the message.
package proto

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

const (
	Protocol   = 1
	MaxMessage = 1 << 20 // bytes of one message, without the line end

	MaxID      = 64 // characters, as all limits without a unit
	MaxURL     = 8192
	MaxAccount = 256
	MaxProgram = 1024
	MaxName    = 128   // of a field or an environment variable
	MaxSecrets = 16    // per command
	MaxSecret  = 65536 // bytes
	MinSecret  = 4     // bytes, for a command
	MaxSteps   = 6
)

// Roles in hello.
const (
	RoleAgent   = "agent"
	RoleUser    = "user"
	RoleBrowser = "browser"
	RoleSurface = "surface" // a program with pages of its own; it signs in only there
)

// Message is implemented by the structs of this package, and by *Error.
type Message interface {
	Type() string
	valid() bool
}

// Frame is one decoded message.
type Frame struct {
	Type    string
	ID      string // empty if the message has none
	Message Message
}

// ErrMalformed means the input was no JSON object or too long. The receiver
// answers bad_request without an id and closes the connection.
var ErrMalformed = errors.New("proto: not a message")

type kind struct {
	id     idUse
	decode func([]byte) (Message, error)
}

type idUse int

const (
	withID idUse = iota
	withoutID
	maybeID
)

var kinds = map[string]kind{
	"hello":          {withoutID, decode[Hello]},
	"welcome":        {withoutID, decode[Welcome]},
	"agent_access":   {withID, decode[AgentAccess]},
	"surface_action": {withID, decode[SurfaceAction]},
	"surface_access": {withID, decode[SurfaceAccess]},
	"owner_wait":     {withID, decode[OwnerWait]},
	"sign_in":        {withID, decode[SignIn]},
	"secrets":        {withID, decode[SecretsRequest]},
	"cancel":         {withID, decode[Cancel]},
	"status":         {withID, decode[StatusRequest]},
	"open_window":    {withID, decode[OpenWindow]},
	"pair":           {withID, decode[Pair]},
	"unlock":         {withID, decode[Unlock]},
	"add_code":       {withID, decode[AddCode]},
	"check_code":     {withID, decode[CheckCode]},
	"stop":           {withID, decode[Stop]},
	"auto":           {withID, decode[Auto]},
	"questions":      {withID, decode[Questions]},
	"result":         {withID, decode[Result]},
	"error":          {maybeID, decodeError},
	"ping":           {withoutID, decode[Ping]},
	"pong":           {withoutID, decode[Pong]},
	"find_tabs":      {withID, decode[FindTabs]},
	"tabs":           {withID, decode[Tabs]},
	"start":          {withID, decode[Start]},
	"form":           {withID, decode[Form]},
	"fill":           {withID, decode[Fill]},
	"end":            {withID, decode[End]},
	"done":           {withID, decode[Done]},
	"approvals":      {withoutID, decode[Approvals]},
	"answer":         {withID, decode[Answer]},
	"sign_ins":       {withID, decode[SignIns]},
	"get_rules":      {withID, decode[GetRules]},
	"put_rule":       {withID, decode[PutRule]},
	"delete_rule":    {withID, decode[DeleteRule]},
	"rules":          {withID, decode[Rules]},
}

func decode[T Message](b []byte) (Message, error) {
	var m T
	err := json.Unmarshal(b, &m)
	return m, err
}

func decodeError(b []byte) (Message, error) {
	m := new(Error)
	err := json.Unmarshal(b, m)
	return m, err
}

// Decode reads one message. The error is ErrMalformed, or a *Error with
// bad_request; then Type and ID are still set if they could be read. Unknown
// fields are ignored. It does not check roles: see Allowed.
func Decode(b []byte) (Frame, error) {
	var head map[string]json.RawMessage
	if len(b) > MaxMessage || !utf8.Valid(b) || json.Unmarshal(b, &head) != nil || head == nil {
		return Frame{}, ErrMalformed
	}
	var f Frame
	bad := NewError(BadRequest)
	if raw, ok := head["id"]; ok {
		var id string
		if json.Unmarshal(raw, &id) != nil || !within(id, MaxID) {
			return f, bad
		}
		f.ID = id
	}
	if json.Unmarshal(head["type"], &f.Type) != nil {
		return f, bad
	}
	k, ok := kinds[f.Type]
	if !ok || k.id == withID && f.ID == "" {
		return f, bad
	}
	if k.id == withoutID {
		f.ID = ""
	}
	m, err := k.decode(b)
	if err != nil || !m.valid() {
		return f, bad // the JSON error may quote the input, so it is dropped
	}
	f.Message = m
	return f, nil
}

// Encode writes one message as one line, without the line end. id is empty for
// messages that have none.
func Encode(id string, m Message) ([]byte, error) {
	k := kinds[m.Type()]
	if k.id == withID && id == "" || k.id == withoutID && id != "" || len(id) > 0 && !within(id, MaxID) {
		return nil, fmt.Errorf("proto: wrong id for %s", m.Type())
	}
	body, err := marshal(m)
	if err != nil {
		return nil, err
	}
	head, err := marshal(struct {
		Type string `json:"type"`
		ID   string `json:"id,omitempty"`
	}{m.Type(), id})
	if err != nil {
		return nil, err
	}
	if len(body) > 2 { // more than {}
		head = append(head[:len(head)-1], ',')
		head = append(head, body[1:]...)
	}
	if len(head) > MaxMessage {
		return nil, fmt.Errorf("proto: %s is too long", m.Type())
	}
	return head, nil
}

func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

var allowed = map[string]map[string]bool{
	RoleAgent:   set("sign_in", "secrets", "cancel"),
	RoleUser:    set("agent_access", "open_window", "status", "pair", "unlock", "add_code", "check_code", "questions", "answer", "sign_ins", "auto", "stop", "cancel"),
	RoleBrowser: set("tabs", "form", "done", "answer", "sign_ins", "get_rules", "put_rule", "delete_rule", "pong"),
	RoleSurface: set("surface_action", "surface_access", "sign_in", "cancel", "tabs", "form", "done", "pong"),
}

// Allowed reports whether a connection with this role may send this type after
// its hello.
func Allowed(role, typ string) bool { return allowed[role][typ] }

func set(s ...string) map[string]bool {
	m := make(map[string]bool, len(s))
	for _, v := range s {
		m[v] = true
	}
	return m
}

// within reports whether s is not empty and has at most max characters.
func within(s string, max int) bool { return s != "" && utf8.RuneCountInString(s) <= max }

// Error is an error message. Its text never comes from a password manager, a
// page or the system.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Vault   string `json:"vault,omitempty"`
	Name    string `json:"name,omitempty"`
	// AfterSubmit means that an earlier step of the sign-in was submitted.
	AfterSubmit bool      `json:"after_submit,omitempty"`
	Tabs        []Tab     `json:"tabs,omitempty"`
	Accounts    []Account `json:"accounts,omitempty"`
}

// NewError returns the error with the fixed text of its code. An unknown code
// becomes internal.
func NewError(code string) *Error {
	text, ok := errorTexts[code]
	if !ok {
		code, text = Internal, errorTexts[Internal]
	}
	return &Error{Code: code, Message: text}
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Is makes errors.Is(err, proto.NewError(code)) compare codes.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Code == e.Code
}

func (*Error) Type() string  { return "error" }
func (e *Error) valid() bool { return e.Code != "" }

// Result answers a request. What Body holds depends on that request, so the
// receiver calls Into with the matching struct.
type Result struct {
	Body json.RawMessage `json:"result"`
}

// NewResult wraps SignInResult, SecretsResult, Status, or nil for {}.
func NewResult(v any) (Result, error) {
	if v == nil {
		return Result{json.RawMessage("{}")}, nil
	}
	b, err := marshal(v)
	return Result{b}, err
}

// Into decodes the body.
func (r Result) Into(v any) error {
	if json.Unmarshal(r.Body, v) != nil {
		return NewError(BadRequest)
	}
	return nil
}

// Format hides the body, which may hold secrets.
func (r Result) Format(f fmt.State, _ rune) { io.WriteString(f, "[result]") }

func (Result) Type() string  { return "result" }
func (r Result) valid() bool { return len(r.Body) > 0 && r.Body[0] == '{' }
