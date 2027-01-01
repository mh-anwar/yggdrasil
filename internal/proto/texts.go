package proto

// Error codes. The list is closed; errors.json is the contract.
const (
	BadRequest        = "bad_request"
	NotAllowed        = "not_allowed"
	VersionMismatch   = "version_mismatch"
	DaemonUnavailable = "daemon_unavailable"
	Internal          = "internal"
	Cancelled         = "cancelled"
	NoBrowser         = "no_browser"
	NoTab             = "no_tab"
	AmbiguousTab      = "ambiguous_tab"
	TabBusy           = "tab_busy"
	TabNotLoaded      = "tab_not_loaded"
	TabHidden         = "tab_hidden"
	PrivateTabOnly    = "private_tab_only"
	NotHTTPS          = "not_https"
	NoSiteAccess      = "no_site_access"
	NoForm            = "no_form"
	AmbiguousForm     = "ambiguous_form"
	CrossSiteForm     = "cross_site_form"
	NoSubmit          = "no_submit"
	NoEntry           = "no_entry"
	NoField           = "no_field"
	AmbiguousAccount  = "ambiguous_account"
	DeniedByRule      = "denied_by_rule"
	RefusedByUser     = "refused_by_user"
	NoAnswer          = "no_answer"
	RemoteControlled  = "remote_controlled"
	TerminalOnly      = "terminal_only"
	QuestionClosed    = "question_closed"
	NotByHand         = "not_by_hand"
	NoJudge           = "no_judge"
	RulesInvalid      = "rules_invalid"
	VaultNotRunning   = "vault_not_running"
	VaultNotPaired    = "vault_not_paired"
	VaultLocked       = "vault_locked"
	VaultTimeout      = "vault_timeout"
	VaultError        = "vault_error"
	VaultTooOld       = "vault_too_old"
	SecretTooShort    = "secret_too_short"
	CodeExists        = "code_exists"
	ManualStep        = "manual_step"
)

var errorTexts = map[string]string{
	"bad_request":        "The request is not valid.",
	"not_allowed":        "This connection may not do that.",
	"version_mismatch":   "Program and extension speak different versions. The user has to update Yggdrasil.",
	"daemon_unavailable": "Yggdrasil could not start.",
	"internal":           "Something went wrong inside Yggdrasil. Nothing secret is in this message.",
	"cancelled":          "The request was cancelled.",
	"no_browser":         "No browser with the Yggdrasil extension is connected.",
	"no_tab":             "No open tab shows that address.",
	"ambiguous_tab":      "Several tabs show that address. Call again with the choice of one of these tabs.",
	"tab_busy":           "A sign-in is already running in that tab.",
	"tab_not_loaded":     "The browser has not loaded that tab, so nothing was filled. Load its page, then call sign_in again.",
	"private_tab_only":   "Sign-in requires a private window confirmed by the Yggdrasil extension.",
	"tab_hidden":         "The page has a sign-in form that browsers only draw while the tab is shown. Show that tab with your browser tool, then call sign_in again.",
	"not_https":          "Passwords are only filled on https pages, or on localhost.",
	"no_site_access":     "The user has not given the extension access to this site.",
	"no_form":            "No sign-in form is visible. Open it first. Forms inside a frame of another site are not supported.",
	"ambiguous_form":     "This looks like a sign-up or change-password form, so nothing was filled.",
	"cross_site_form":    "The form would send the password to another site, so nothing was filled.",
	"no_submit":          "The form has no button that can be pressed. The values were cleared.",
	"no_entry":           "The password manager has no entry for this site.",
	"no_field":           "The entry has no such field.",
	"ambiguous_account":  "Several accounts fit. Call again with one of these account names or ids.",
	"denied_by_rule":     "The user's rules do not allow this. Do not try again.",
	"refused_by_user":    "The user refused.",
	"no_answer":          "The user did not answer in time, so this counts as a refusal. They can answer in a terminal: ygg approve, which also waits for the next question. Tell them, and try again when they are there.",
	"remote_controlled":  "This browser is under remote control, or Yggdrasil cannot tell. So it cannot answer questions or change rules. The user can run in a terminal: ygg approve",
	"terminal_only":      "The settings allow answers and new rules only in a terminal. The user can run there: ygg approve",
	"question_closed":    "This question is not open any more, or it does not offer that account.",
	"not_by_hand":        "Only the user can do this, in a terminal window on their own screen. Ask them to do it.",
	"no_judge":           "Claude Code could not be used for the automatic check, so it stays off.",
	"rules_invalid":      "The rules file has a mistake, so everything is refused until the user fixes it.",
	"vault_not_running":  "The password manager is not running, or its browser integration is off.",
	"vault_not_paired":   "The user has to connect Yggdrasil to the password manager once: ygg pair.",
	"vault_locked":       "The password manager is locked. Ask the user to unlock it, then try again.",
	"vault_timeout":      "The password manager did not answer in 30 s. A dialog of its own may be waiting for the user.",
	"vault_error":        "The password manager refused the request.",
	"vault_too_old":      "The password manager's command line program is too old and has to be updated.",
	"secret_too_short":   "This value is too short to be removed from the output safely, so the command was not run.",
	"code_exists":        "The entry already has an authenticator code. Yggdrasil does not replace it.",
	"manual_step":        "This password manager cannot take the code from another program. Follow the steps shown.",
}

type outcome struct{ status, reason string }

// outcomeTexts holds every status with every reason it can have.
var outcomeTexts = map[outcome]string{
	{"signed_in", ""}:                   "No sign-in form is left, so the site seems to have accepted it. Look at the page to confirm.",
	{"needs_code", "owner_timeout"}:     "No answer in time. Ask the user to finish signing in.",
	{"needs_code", "none_in_vault"}:     "The page asks for an authenticator code and the entry has none. The tab is waiting. Ask the user to finish this step there, then call sign_in again.",
	{"needs_code", "forbidden_by_rule"}: "The user's rules keep authenticator codes for this site to the user. The tab is waiting. Ask the user to finish this step there, then call sign_in again.",
	{"needs_user", "text_message"}:      "The site sent a code by text message or phone call. The tab is waiting. Ask the user to finish this step there, then call sign_in again.",
	{"needs_user", "email_code"}:        "The site sent a code or link by email. The tab is waiting. Ask the user to finish this step there, then call sign_in again.",
	{"needs_user", "push"}:              "The site waits for an approval on another device. The tab is waiting. Ask the user to finish this step there, then call sign_in again.",
	{"needs_user", "hardware_key"}:      "The site wants a security key or passkey. The tab is waiting. Ask the user to finish this step there, then call sign_in again.",
	{"needs_user", "captcha"}:           "The site shows a captcha. The tab is waiting. Ask the user to finish this step there, then call sign_in again.",
	{"needs_user", "other_site"}:        "The sign-in continues on another site, where nothing was filled. The tab is waiting. Ask the user to finish this step there, then call sign_in again.",
	{"needs_user", "unknown"}:           "The site wants something that could not be filled in. The tab is waiting. Ask the user to finish this step there, then call sign_in again.",
	{"failed", "rejected"}:              "The site did not accept the sign-in. Do not retry: repeated failures can lock the account. Tell the user.",
	{"failed", "code_rejected"}:         "The site refused two authenticator codes in a row. The clock of this computer or the stored code may be wrong. Tell the user.",
	{"failed", "unclear"}:               "The form was submitted but the page did not say what happened. Look at the page.",
	{"failed", "page_closed"}:           "The page was closed or replaced during the sign-in.",
	{"failed", "browser_gone"}:          "The browser or its extension stopped during the sign-in.",
	{"failed", "timeout"}:               "The sign-in took too long and was stopped.",
}
