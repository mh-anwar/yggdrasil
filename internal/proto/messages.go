package proto

import (
	"regexp"
	"slices"
	"strings"

	"github.com/mh-anwar/yggdrasil/internal/vault"
)

var (
	agentName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	envName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	browsers  = set("firefox", "chrome", "edge", "brave", "chromium")
	matches   = set("exact", "no_fragment", "no_query", "origin", "none")
	decisions = set("connect", "allow_once", "allow_always", "refuse", "never")
)

// ValidAgent reports whether s can be the name of an agent.
func ValidAgent(s string) bool { return agentName.MatchString(s) }

// Opening.

type Hello struct {
	Protocol int    `json:"protocol"`
	Role     string `json:"role"`
	Agent    string `json:"agent,omitempty"`   // roles agent and surface
	Browser  string `json:"browser,omitempty"` // role browser; for a surface its own name
	Version  string `json:"version"`
}

func (Hello) Type() string { return "hello" }

// Another protocol number may bring other fields, so then only the number
// counts and the daemon can answer version_mismatch.
func (m Hello) valid() bool {
	if m.Protocol != Protocol {
		return m.Protocol != 0
	}
	switch m.Role {
	case RoleAgent:
		return ValidAgent(m.Agent)
	case RoleBrowser:
		return browsers[m.Browser]
	case RoleSurface:
		return ValidAgent(m.Agent) && ValidSurface(m.Browser)
	}
	return m.Role == RoleUser
}

// ValidSurface reports whether s can be the name of a program that shows pages
// itself. It must not look like a browser, where our extension does the work.
func ValidSurface(s string) bool {
	return agentName.MatchString(s) && !strings.Contains(s, "firefox") && !strings.Contains(s, "chrom") && !strings.Contains(s, "edge") && !strings.Contains(s, "brave")
}

type Welcome struct {
	Protocol int    `json:"protocol"`
	Version  string `json:"version"`
	// MayAnswer is set for browsers. Reason is a code, if it is false.
	MayAnswer *bool  `json:"may_answer,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

func (Welcome) Type() string  { return "welcome" }
func (m Welcome) valid() bool { return m.Protocol != 0 }

// OwnerWait is opt-in progress on a surface sign-in. Zero resumes ordinary work.
type OwnerWait struct {
	MS int64 `json:"ms"`
}

func (OwnerWait) Type() string  { return "owner_wait" }
func (m OwnerWait) valid() bool { return m.MS >= 0 && m.MS <= 120000 }

// Client to daemon.

type SignIn struct {
	ReportWait bool   `json:"report_wait,omitempty"`
	SurfaceKey string `json:"surface_key,omitempty"`
	URL        string `json:"url"`
	TabID      *int   `json:"tab_id,omitempty"`
	Choice     string `json:"choice,omitempty"` // from an ambiguous_tab error; TabID is then ignored
	Account    string `json:"account,omitempty"`
}

func (SignIn) Type() string { return "sign_in" }
func (m SignIn) valid() bool {
	return within(m.URL, MaxURL) && len(m.Choice) <= MaxID && (m.Account == "" || within(m.Account, MaxAccount))
}

type SignInResult struct {
	Profile *Profile `json:"profile,omitempty"`
	Status  string   `json:"status"`
	Reason  string   `json:"reason,omitempty"`
	Message string   `json:"message"`
	Site    string   `json:"site,omitempty"`
	Account string   `json:"account,omitempty"`
	Browser string   `json:"browser,omitempty"`
	TabID   int      `json:"tab_id"`
}

// NewSignInResult fills in the fixed text. An unknown pair becomes
// failed/unclear.
func NewSignInResult(status, reason string) SignInResult {
	text, ok := outcomeTexts[outcome{status, reason}]
	if !ok {
		status, reason = "failed", "unclear"
		text = outcomeTexts[outcome{status, reason}]
	}
	return SignInResult{Status: status, Reason: reason, Message: text}
}

type SecretRef struct {
	URL     string `json:"url"`
	Account string `json:"account,omitempty"`
	Field   string `json:"field,omitempty"` // empty means password
}

type SecretsRequest struct {
	Program     string               `json:"program"`               // full path
	Inline      bool                 `json:"inline,omitempty"`      // it runs what it is given, like a shell
	Replaceable bool                 `json:"replaceable,omitempty"` // programs of the user can put another in its place
	Secrets     map[string]SecretRef `json:"secrets"`
}

func (SecretsRequest) Type() string { return "secrets" }
func (m SecretsRequest) valid() bool {
	return within(m.Program, MaxProgram) && ValidSecretRefs(m.Secrets)
}

// ValidSecretRefs checks the request before a client resolves the program.
func ValidSecretRefs(refs map[string]SecretRef) bool {
	if len(refs) == 0 || len(refs) > MaxSecrets {
		return false
	}
	for name, r := range refs {
		if !envName.MatchString(name) || len(name) > MaxName || r.Field != "" && !within(r.Field, MaxName) || !within(r.URL, MaxURL) || r.Account != "" && !within(r.Account, MaxAccount) {
			return false
		}
	}
	return true
}

// SecretsResult is the only reply that carries secrets.
type SecretsResult struct {
	Values map[string]vault.Secret
}

type Cancel struct{}

func (Cancel) Type() string { return "cancel" }
func (Cancel) valid() bool  { return true }

type StatusRequest struct{}

func (StatusRequest) Type() string { return "status" }
func (StatusRequest) valid() bool  { return true }

// Status is the result of a StatusRequest.
type Status struct {
	FileAccess  string          `json:"file_access,omitempty"`
	WindowOpen  bool            `json:"window_open,omitempty"`
	PrivateOnly bool            `json:"private_only,omitempty"`
	Version     string          `json:"version"`
	PID         int             `json:"pid"`
	Browsers    []Browser       `json:"browsers"`
	Providers   []ProviderState `json:"providers"`
	Rules       RulesState      `json:"rules"`
	Auto        bool            `json:"auto,omitempty"` // the automatic check is on
}

type Browser struct {
	Browser   string `json:"browser"`
	Version   string `json:"version"`
	MayAnswer bool   `json:"may_answer"`
}

type ProviderState struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

type RulesState struct {
	BrowserAllow bool `json:"allow_browser_sign_ins,omitempty"`
	OK           bool `json:"ok"`
	Count        int  `json:"count"`
}

type Pair struct {
	Provider string `json:"provider"`
}

func (Pair) Type() string  { return "pair" }
func (m Pair) valid() bool { return m.Provider != "" }

type Unlock struct {
	Provider string
	Secret   vault.Secret
}

func (Unlock) Type() string  { return "unlock" }
func (m Unlock) valid() bool { return m.Provider != "" && validSecret(m.Secret) }

type AddCode struct {
	URL     string
	Account string
	OTPAuth vault.Secret
}

func (AddCode) Type() string { return "add_code" }
func (m AddCode) valid() bool {
	return SignIn{URL: m.URL, Account: m.Account}.valid() && validSecret(m.OTPAuth)
}

// CheckCode has an empty success reply. No code or setup key crosses the socket.
type CheckCode struct {
	URL     string `json:"url"`
	Account string `json:"account,omitempty"`
}

func (CheckCode) Type() string  { return "check_code" }
func (m CheckCode) valid() bool { return SignIn{URL: m.URL, Account: m.Account}.valid() }

// Auto turns the automatic check of sign-ins on or off. Its result is {}.
type Auto struct {
	On bool `json:"on"`
	// Command is the full path of the claude program, to turn it on.
	Command string `json:"command,omitempty"`
}

func (Auto) Type() string  { return "auto" }
func (m Auto) valid() bool { return m.On == within(m.Command, MaxProgram) }

type Stop struct{}

func (Stop) Type() string { return "stop" }
func (Stop) valid() bool  { return true }

// Questions asks for the open questions. Its result is an Approvals.
type Questions struct {
	Actions     bool `json:"actions,omitempty"`
	Connections bool `json:"connections,omitempty"`
}

func (Questions) Type() string { return "questions" }
func (Questions) valid() bool  { return true }

// AnswerResult answers the Answer of a user.
type AnswerResult struct {
	// RuleError is a code if the answer counts this once, but its rule could
	// not be saved.
	RuleError string `json:"rule_error,omitempty"`
}

// Tab is one candidate in an ambiguous_tab error.
type Tab struct {
	TabID   int    `json:"tab_id"`
	Browser string `json:"browser"`
	Choice  string `json:"choice"` // picks this tab in the next sign_in, while the browser is connected
}

// Account is one of several that fit. Vault is left out in a question.
type Account struct {
	ID      string `json:"id"`
	Account string `json:"account"`
	Name    string `json:"name"`
	Vault   string `json:"vault,omitempty"`
}

// Daemon and extension.

type Ping struct{}

func (Ping) Type() string { return "ping" }
func (Ping) valid() bool  { return true }

type Pong struct{}

func (Pong) Type() string { return "pong" }
func (Pong) valid() bool  { return true }

type FindTabs struct {
	PrivateOnly bool   `json:"private_only,omitempty"`
	URL         string `json:"url"`
	TabID       *int   `json:"tab_id,omitempty"`
}

func (FindTabs) Type() string  { return "find_tabs" }
func (m FindTabs) valid() bool { return within(m.URL, MaxURL) }

type Tabs struct {
	Match string     `json:"match"`
	Tabs  []FoundTab `json:"tabs"`
}

type FoundTab struct {
	Private bool   `json:"private,omitempty"`
	TabID   int    `json:"tab_id"`
	Origin  string `json:"origin"`
	Access  bool   `json:"access"`
}

func (Tabs) Type() string  { return "tabs" }
func (m Tabs) valid() bool { return matches[m.Match] && (m.Match == "none") == (len(m.Tabs) == 0) }

type Start struct {
	PrivateOnly bool   `json:"private_only,omitempty"`
	TabID       int    `json:"tab_id"`
	Origin      string `json:"origin"`
}

func (Start) Type() string  { return "start" }
func (m Start) valid() bool { return within(m.Origin, MaxURL) }

type Form struct {
	Step         int      `json:"step"`
	Origin       string   `json:"origin"`
	ActionOrigin string   `json:"action_origin"`
	Needs        []string `json:"needs"` // of username, password, code
	Rejected     bool     `json:"rejected"`
	Stale        bool     `json:"stale,omitempty"`
	// Filled is what of the last fill got into the page; nil means all.
	Filled []string `json:"filled,omitzero"`
}

func (Form) Type() string { return "form" }
func (m Form) valid() bool {
	for _, n := range m.Filled {
		if n != "username" && n != "password" && n != "code" {
			return false
		}
	}
	for i, n := range m.Needs {
		if n != "username" && n != "password" && n != "code" || slices.Contains(m.Needs[:i], n) {
			return false
		}
	}
	return m.Step > 0 && within(m.Origin, MaxURL) && within(m.ActionOrigin, MaxURL) && len(m.Needs) > 0
}

type Fill struct {
	Step      int    `json:"step"`
	Origin    string `json:"origin"`
	Values    Values `json:"values"`
	ExpiresAt int64  `json:"expires_at,omitempty"` // ms since 1970, exactly when Values has a code
}

// Values are what goes into the page. Empty ones are left out.
type Values struct {
	Username string
	Password vault.Secret
	Code     vault.Secret
}

func (Fill) Type() string { return "fill" }
func (m Fill) valid() bool {
	return m.Step > 0 && within(m.Origin, MaxURL) && (m.ExpiresAt != 0) == (m.Values.Code != vault.Secret{})
}

type End struct{}

func (End) Type() string { return "end" }
func (End) valid() bool  { return true }

type Done struct {
	Outcome string `json:"outcome"` // signed_in, needs_user, failed, ended, error
	Reason  string `json:"reason,omitempty"`
	Cleared bool   `json:"cleared"`
}

func (Done) Type() string { return "done" }
func (m Done) valid() bool {
	switch m.Outcome {
	case "signed_in", "ended":
		return m.Reason == ""
	case "needs_user", "failed":
		return outcomeTexts[outcome{m.Outcome, m.Reason}] != ""
	case "error":
		return errorTexts[m.Reason] != ""
	}
	return false
}

type Approvals struct {
	Items []Approval `json:"items"`
}

// Approval is one open question.
type Approval struct {
	Detail      string    `json:"detail,omitempty"`
	ID          string    `json:"id"`
	Agent       string    `json:"agent"`
	Through     string    `json:"through,omitempty"` // the surface it comes through
	Use         string    `json:"use"`               // sign_in or command
	Site        string    `json:"site"`
	Program     string    `json:"program,omitempty"`     // command only
	Inline      bool      `json:"inline,omitempty"`      // command only
	Replaceable bool      `json:"replaceable,omitempty"` // command only
	Keys        []Key     `json:"keys,omitempty"`        // command only
	Accounts    []Account `json:"accounts"`
	Always      bool      `json:"always"`     // whether "Always allow" would work
	ExpiresAt   int64     `json:"expires_at"` // ms since 1970
	// Note is why the automatic check left this to the user, if it is on.
	Note string `json:"note,omitempty"`
}

// Key is one value a command asks for.
type Key struct {
	Variable string `json:"variable"`
	Field    string `json:"field"`
}

func (Approvals) Type() string { return "approvals" }
func (Approvals) valid() bool  { return true }

type Answer struct {
	Decision  string `json:"decision"` // allow_once, allow_always, refuse, never
	AccountID string `json:"account_id,omitempty"`
}

func (Answer) Type() string  { return "answer" }
func (m Answer) valid() bool { return decisions[m.Decision] }

type Rule struct {
	Agent string `json:"agent"`
	// Through is the only surface the rule is for. An allow without it counts
	// only for real browsers.
	Through string `json:"through,omitempty"`
	Site    string `json:"site"`
	Use     string `json:"use"`
	// Program is the full path of the only program the rule is for, with use
	// command. An allow needs it.
	Program string `json:"program,omitempty"`
	Action  string `json:"action"`
}

// SignIns changes only the fallback for browser sign-ins. Starting the
// model requires a separate Auto message with a locally confirmed program.
type SignIns struct {
	Mode string `json:"mode"`
}

func (SignIns) Type() string  { return "sign_ins" }
func (m SignIns) valid() bool { return m.Mode == "ask" || m.Mode == "allow" }

type GetRules struct{}

func (GetRules) Type() string { return "get_rules" }
func (GetRules) valid() bool  { return true }

// PutRule and DeleteRule carry a rule that package rules still has to check.
type PutRule struct {
	Rule Rule `json:"rule"`
}

func (PutRule) Type() string  { return "put_rule" }
func (m PutRule) valid() bool { return m.Rule != Rule{} }

type DeleteRule struct {
	Rule Rule `json:"rule"`
}

func (DeleteRule) Type() string  { return "delete_rule" }
func (m DeleteRule) valid() bool { return m.Rule != Rule{} }

type Rules struct {
	Mode    string `json:"mode,omitempty"`
	Default string `json:"default"`
	Rules   []Rule `json:"rules"`
}

func (Rules) Type() string  { return "rules" }
func (m Rules) valid() bool { return m.Default != "" }

func validSecret(s vault.Secret) bool {
	n := len(s.Reveal())
	return n > 0 && n <= MaxSecret
}

type OpenWindow struct{}

func (OpenWindow) Type() string { return "open_window" }
func (OpenWindow) valid() bool  { return true }

// SurfaceAccess revalidates an existing profile. It cannot start a sign-in.
type SurfaceAccess struct {
	SurfaceKey string `json:"surface_key"`
	URL        string `json:"url"`
	Revision   string `json:"revision"`
}

func (SurfaceAccess) Type() string { return "surface_access" }
func (m SurfaceAccess) valid() bool {
	return len(m.SurfaceKey) == 64 && within(m.URL, MaxURL) && within(m.Revision, 16384)
}

type Profile struct {
	Directory string `json:"directory"`
	Revision  string `json:"revision"`
}

// AgentAccess controls agent sign-ins independently of the daemon lifetime.
type AgentAccess struct {
	Mode string `json:"mode"`
}

func (AgentAccess) Type() string { return "agent_access" }
func (m AgentAccess) valid() bool {
	return m.Mode == "status" || m.Mode == "stop" || m.Mode == "allow" || m.Mode == "tether_on" || m.Mode == "tether_off"
}

type AgentState struct {
	Stopped bool `json:"stopped"`
}

// A separate type makes older daemons refuse instead of treating an action
// as a successful profile lookup.
type SurfaceAction struct {
	SurfaceAccess
	Detail string `json:"detail"`
}

func (SurfaceAction) Type() string  { return "surface_action" }
func (m SurfaceAction) valid() bool { return m.SurfaceAccess.valid() && within(m.Detail, 2048) }
