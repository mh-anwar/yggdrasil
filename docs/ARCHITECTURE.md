# Architecture

How the parts of Yggdrasil fit together, written so that three people can build it in parallel. [REQUIREMENTS.md](../REQUIREMENTS.md) says what it must do; "R4" below means requirement 4. The files in [testdata/protocol/](../testdata/protocol) are part of this contract. If a file there and this text disagree, the file wins.

Marks used here: **[tried]** was observed on 2026-12-21 with Firefox 162.0.1 and the Playwright Chromium 160 on Linux, headless, in throwaway profiles. **[source]** was read in the other project's source. **[untried]** follows documentation only.

## 0. Limits to know first

- **R1 holds for an agent that uses its tools normally, not for one that attacks.** Three ways remain. (a) A command that receives a key can print it scrambled or send it away. So `allow` for commands names one program, and shells and interpreters are always asked about; but the program gets whatever arguments the agent chooses, and allowing it means trusting it with the key for all of them (section 6). (b) A tool that runs scripts in the same page can plant a listener before the sign-in and read what is typed. (c) A tool that records network traffic can show the request that carried the password, even after it is gone from the page. Section 3.8 says what is done about each.
- **R5: rules bind honest agents.** Any program running as the user can name itself anything, edit the rules file, or ask the password manager directly. It can also pose as a browser on our socket: it says `role: browser`, answers `find_tabs` with any address, and gets the password and the current code in `fill`, wherever a rule says `allow`. To answer questions and change rules it has to look as if a browser had started it, or use `ygg approve` or the rules file. That is as easy as asking the password manager, and no harder.
- **Your answer counts for something only if the agent cannot give it.** A browser that was started for remote control may not answer. An agent with a shell, or one that controls the user's mouse and keyboard or a debugger switched on later, can still answer itself (section 6). `"answers": "terminal"` takes the browser out of it.
- **R11 and KeePassXC prompts.** Keep KeePassXC approval prompts on. Check the requesting program and site before allowing access. Leave "Never ask before accessing credentials" off because it affects every connected program. Review connections under Database Settings > Browser Integration. Yggdrasil cannot see or dismiss KeePassXC's prompts, even when a rule allows a request.
- **R8 and R13 are partly manual.** Only Bitwarden can take a code from us; with KeePassXC and 1Password the user enters it in their app (section 5). Bitwarden gives out codes only on a paid plan.
- **R8: 1Password works only through a service account**, which cannot open the Personal, Private, Employee or default Shared vault. The user has to keep the agents' logins in another vault.

## 1. Processes and trust

```
agent ──stdio──> ygg mcp ──┐                       ┌── KeePassXC (its socket)
user's shell ──> ygg ... ──┼── socket ── ygg daemon ┼── op  (child process)
browser ──stdio─> ygg host ┘                       └── bw  (child process)
   └── extension: background.js ── page.js (in the sign-in page only)
```

One binary, `ygg`. Linux desktop builds use the system dynamic loader. The role comes from the arguments, tested in this order:

| Arguments | Role |
|---|---|
| first starts with `chrome-extension://` | native host (Chromium; Windows adds `--parent-window=...`) |
| exactly two, first ends in `yggdrasil_host.json`, second is a Firefox id from `extension-ids.json` | native host (Firefox) |
| `daemon` | daemon |
| `mcp [--agent NAME]` | MCP server on stdio |
| anything else | command line, section 11.4 |

The browsers pass these arguments themselves ([Chrome](https://developer.chrome.com/docs/extensions/develop/concepts/native-messaging), [Firefox](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/Native_messaging)) **[tried]**; a host manifest cannot add arguments.

**Daemon.** One per user. It holds the rules, the providers, running sign-ins and open questions. Whoever needs it first starts it: connect; if that fails, start `ygg daemon` detached and retry for 5 s. There is no login item or service. It takes an exclusive lock on `daemon.lock` first; the loser of a race exits and its starter connects to the winner. A stale socket file is removed only while holding that lock. The daemon writes the address of its socket into `daemon.lock`, and a client that finds none at its own address looks there: a cron job without `XDG_RUNTIME_DIR` reaches the same daemon. Once a minute the daemon checks that its socket is still there; if not, it makes a new one, and if it has lost its lock file, it ends. It gets only a short list of variables from the environment of whoever starts it.

- Detached means: `setsid` on Linux and macOS. On Windows `CREATE_BREAKAWAY_FROM_JOB | DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP`, because the browser [kills the job of its native host](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/Native_messaging#closing_the_native_app); if breaking away is refused, retry without that flag. Standard streams go to the null device. The working directory is the state folder.
- It ends 5 minutes after its last connection closes, but not while it holds a Bitwarden session key or a 1Password token, since ending would lock those again.
- Each open browser profile has its own host process and connection, so several browsers are several `browser` connections. A host ends when its browser does; the daemon does not.
- `ygg stop` and `ygg status` do not start one. `ygg stop` ends it. A connected extension reconnects within a minute and starts it again.
- It never writes a log. Errors have codes. A panic in one request is recovered as `internal`.

**Socket.** No TCP, ever.

| | Linux | macOS | Windows |
|---|---|---|---|
| Address | `$XDG_RUNTIME_DIR/yggdrasil/ygg.sock`, or `<state>/run/ygg.sock` if unset | `<state>/run/ygg.sock` | `\\.\pipe\yggdrasil-<user SID>` |
| Access | folder 0700, socket 0600 | same | access list with the current user's SID only (`D:P(A;;GA;;;<SID>)`), remote clients rejected, first instance only |
| Server checks client | `SO_PEERCRED` uid = own uid | `LOCAL_PEERCRED` uid = own uid | by the access list |
| Client checks server | same uid check; folder owned by us, not a link, mode 0700 | same | owner of the pipe object = own SID |

Windows needs its own access list because the [default one lets everyone read](https://learn.microsoft.com/en-us/windows/win32/ipc/named-pipe-security-and-access-rights). The peer check keeps other users out. It does not tell the user's own programs apart, and we do not pretend it does: comparing program paths would stop nobody.

**Files.**

| | Linux | macOS | Windows |
|---|---|---|---|
| config | `$XDG_CONFIG_HOME/yggdrasil` or `~/.config/yggdrasil` | `~/Library/Application Support/Yggdrasil` | `%LOCALAPPDATA%\Yggdrasil` |
| state | `$XDG_STATE_HOME/yggdrasil` or `~/.local/state/yggdrasil` | same folder | same folder |

Config: `rules.json`, `config.json`. State: `history.jsonl`, `keepassxc.json` (pairing), `install.json`, `daemon.lock`. Folders 0700, files 0600, written to a temporary file and renamed; if `rules.json` is a link, its target is replaced, not the link. If `YGG_HOME` is set, config, state and socket all live in it (on Windows the pipe name gets a hash of it); tests use this. Then KeePassXC is looked for only in `XDG_RUNTIME_DIR` as well, never in its usual place, so that no test can reach the real one.

`config.json`, optional; without it, KeePassXC is the only provider:

```json
{"version":1,"providers":[
 {"name":"keepassxc"},
 {"name":"1password","command":"/usr/bin/op","vaults":["Agents"]},
 {"name":"bitwarden","command":"/usr/local/bin/bw"}],
 "answers":"terminal"}
```

`providers` may be left out, too, and then means KeePassXC. `answers` is `browser` (the default) or `terminal`: then no browser may answer questions or change rules, only `ygg approve` and the user's editor. If the file has a mistake, no password manager is used and answers are taken only in a terminal. It is read when the daemon starts.

`sign_in_tabs` is `any` (the default) or `private`. The latter requires an extension-confirmed private tab for every sign-in, including a resumed one. The daemon refuses surfaces in this mode since they supply their own pages. This setting does not authorize any account, site, or agent.

`command` must be an absolute path, because a daemon started by a browser has a short `PATH`.

**Who an agent is.** The name after `ygg mcp --agent`, written into the agent's settings by `ygg install`. Without it, `unnamed`; for `ygg run`, `terminal` unless `--agent` is given. Names match `[a-z0-9][a-z0-9._-]{0,63}`, also those of surfaces. This is a label, not proof: any program of the user can start `ygg mcp --agent claude`. A rule for `claude` therefore reads "whoever says it is claude". The name MCP clients report about themselves is no better and changes, so it is not used.

## 2. Wire formats

### 2.1 Framing and connection

Three links, one message format:

- **Client to daemon** and **native host to daemon**: one JSON object per line, UTF-8, `\n` at the end, on the socket.
- **Extension to native host**: the browser's framing, a 32-bit length in native byte order, then JSON.

The native host is a pipe between the two framings. It understands no message; it only rewrites a frame as one compact line and back. So "daemon to native host" and "native host to extension" are the same messages. The one message it creates is `daemon_unavailable`, after which it exits.

Limits are in `limits.json`. A message is at most 1 MiB, because [browsers accept no more from a host](https://developer.chrome.com/docs/extensions/develop/concepts/native-messaging). Over the limit or not JSON: the socket side answers `bad_request` without an id and closes. Unknown fields are ignored. An unknown `type` gets `bad_request` from the daemon and is ignored by the extension. An `id` is chosen by the sender of the request, unique on its connection, at most 64 characters.

The first message on a connection is `hello`, within 5 s. `protocol` is an integer, now 1, raised only for a change an old peer would misread. The daemon answers `welcome` or `version_mismatch` and closes. Program and extension are updated separately, so the daemon accepts every protocol number it still knows. `browser` is `firefox`, `chrome`, `edge`, `brave` or `chromium`; `ygg` shows it, nothing depends on it. A browser's `welcome` says `may_answer`; if false, `reason` is the code that its `answer`, `put_rule` and `delete_rule` get: `remote_controlled` or `terminal_only` (section 6).

```
agent     {"type":"hello","protocol":1,"role":"agent","agent":"claude","version":"0.1.0"}
user      {"type":"hello","protocol":1,"role":"user","version":"0.1.0"}
extension {"type":"hello","protocol":1,"role":"browser","browser":"firefox","version":"0.1.0"}
surface   {"type":"hello","protocol":1,"role":"surface","agent":"claude","browser":"agentsurf","version":"0.1.0"}
daemon    {"type":"welcome","protocol":1,"version":"0.1.0"}
daemon    {"type":"welcome","protocol":1,"version":"0.1.0","may_answer":true}
daemon    {"type":"welcome","protocol":1,"version":"0.1.0","may_answer":false,"reason":"remote_controlled"}
daemon    {"type":"error","code":"version_mismatch","message":"Program and extension speak different versions. The user has to update Yggdrasil."}
host      {"type":"error","code":"daemon_unavailable","message":"Yggdrasil could not start."}
```

`role` decides which messages are accepted; others get `not_allowed`. This prevents mistakes, not attacks. In particular the `agent` role has no message that reads or writes rules, history, pairing or entries.

| Role | Used by | May send |
|---|---|---|
| `agent` | `ygg mcp`, `ygg run` | `sign_in`, `secrets`, `cancel` |
| `user` | other `ygg` commands | `status`, `pair`, `unlock`, `add_code`, `check_code`, `questions`, `answer`, `sign_ins`, `auto`, `stop`, `cancel` |
| `browser` | native host | `tabs`, `form`, `done`, `answer`, `sign_ins`, `get_rules`, `put_rule`, `delete_rule`, `pong` |
| `surface` | a program with pages of its own, such as agentsurf | `sign_in`, `cancel`, `tabs`, `form`, `done`, `pong` |

A `surface` browses by itself and does the extension's part for its own pages: it finds its tabs, fills and clears. Its hello names the agent it works for and itself; that name may not contain the name of a real browser. Its `sign_in` looks only at its own tabs, and nobody else's finds them. It gets no `approvals`, and cannot answer questions or read or change rules. Everything it does is shown and recorded with its name: "claude through agentsurf" (section 6).

Every request gets exactly one `result` or `error` with its id. Requests on one connection run in parallel. `cancel` makes the named request end with `cancelled`; closing the connection cancels all its requests. A sign-in that is cancelled is cleared in the page first.

A tool can spawn `ygg surface NAME AGENT VERSION` with private stdin and stdout pipes. It starts the daemon if necessary and sends the protocol 1 surface hello with those labels. Read `welcome` first, then exchange the same newline-delimited messages as on the socket. Keep the pipe open across a pause to preserve the tab identity. Closing stdin disconnects the surface. Never log either stream or expose it to the agent. The daemon enforces the surface role as on a direct connection.

A surface can set `report_wait: true` on `sign_in`. While the owner decides, the daemon sends `owner_wait` with the request ID and the remaining milliseconds in `ms` (up to 120000 for approval or the balance of 90000 after the password for phone verification). Zero ends the wait. This carries no question or answer and grants no authority. Cancellation and disconnect still end the request.

For AgentSurf only, `sign_in.surface_key` can carry 32 random bytes as 64 hexadecimal characters. This installation key travels only on private pipes and the local socket. The first request after tab, private-mode and deny checks opens a connection question. Only a `questions` request with `connections: true` includes it. Updated `ygg approve` shows `use: "connect"` and answers `connect` or `refuse`. A connection requires a terminal-authorized user answer. Older clients and popups cannot grant it through a site decision.

The daemon stores one SHA-256 digest in the private state folder and rechecks it before each fill. A mismatched key gets ordinary surface policy and cannot replace the connected installation. `ygg disconnect agentsurf` removes the digest. Any process that can read the installation key can copy it. This adds no protection against programs with the same file access as the user.

### 2.2 Client and daemon

```
agent     {"type":"sign_in","id":"1","url":"https://github.com/login","tab_id":42,"account":"mo@example.com"}
agent     {"type":"sign_in","id":"1","url":"https://github.com/login"}
agent     {"type":"sign_in","id":"1","url":"https://github.com/login","choice":"k3f9-42"}
daemon    {"type":"result","id":"1","result":{"status":"signed_in","message":"No sign-in form is left, so the site seems to have accepted it. Look at the page to confirm.","site":"github.com","account":"mo@example.com","browser":"firefox","tab_id":42}}
daemon    {"type":"result","id":"1","result":{"status":"needs_code","reason":"none_in_vault","message":"The page asks for an authenticator code and the entry has none. The tab is waiting. Ask the user to finish this step there, then call sign_in again.","site":"github.com","account":"mo@example.com","browser":"firefox","tab_id":42}}
daemon    {"type":"result","id":"1","result":{"status":"needs_code","reason":"forbidden_by_rule","message":"The user's rules keep authenticator codes for this site to the user. The tab is waiting. Ask the user to finish this step there, then call sign_in again.","site":"github.com","account":"mo@example.com","browser":"firefox","tab_id":42}}
daemon    {"type":"result","id":"1","result":{"status":"needs_user","reason":"text_message","message":"The site sent a code by text message or phone call. The tab is waiting. Ask the user to finish this step there, then call sign_in again.","site":"github.com","account":"mo@example.com","browser":"firefox","tab_id":42}}
daemon    {"type":"result","id":"1","result":{"status":"failed","reason":"rejected","message":"The site did not accept the sign-in. Do not retry: repeated failures can lock the account. Tell the user.","site":"github.com","account":"mo@example.com","browser":"firefox","tab_id":42}}
daemon    {"type":"error","id":"1","code":"ambiguous_tab","message":"Several tabs show that address. Call again with the choice of one of these tabs.","tabs":[{"tab_id":42,"browser":"firefox","choice":"k3f9-42"},{"tab_id":57,"browser":"chrome","choice":"q81x-57"}]}
daemon    {"type":"error","id":"1","code":"ambiguous_account","message":"Several accounts fit. Call again with one of these account names or ids.","accounts":[{"id":"keepassxc:5f1c0000000000000000000000000001","account":"mo@example.com","name":"GitHub","vault":"keepassxc"},{"id":"keepassxc:5f1c0000000000000000000000000003","account":"work@example.com","name":"GitHub work","vault":"keepassxc"}]}
daemon    {"type":"error","id":"1","code":"denied_by_rule","message":"The user's rules do not allow this. Do not try again."}
daemon    {"type":"error","id":"1","code":"vault_locked","message":"The password manager is locked. Ask the user to unlock it, then try again.","after_submit":true}
agent     {"type":"cancel","id":"1"}
```

A `result` means the form was reached and the outcome is known. An `error` means nothing was submitted by this call, unless it carries `after_submit: true`: then a later step failed, for example because the vault was locked in between. After an error of the password manager, or a cancel, a sign-in that had submitted something can be continued like one that waits for the user. `account` in a request matches an entry's user name or title without regard to case, or its id exactly; the ids in an `ambiguous_account` error tell apart entries with the same name.

| `status` | `reason` | `message` |
|---|---|---|
| `signed_in` |  | No sign-in form is left, so the site seems to have accepted it. Look at the page to confirm. |
| `needs_code` | `none_in_vault` | The page asks for an authenticator code and the entry has none. The tab is waiting. Ask the user to finish this step there, then call sign_in again. |
| `needs_code` | `forbidden_by_rule` | The user's rules keep authenticator codes for this site to the user. The tab is waiting. Ask the user to finish this step there, then call sign_in again. |
| `needs_user` | `text_message` | The site sent a code by text message or phone call. The tab is waiting. Ask the user to finish this step there, then call sign_in again. |
| `needs_user` | `email_code` | The site sent a code or link by email. The tab is waiting. Ask the user to finish this step there, then call sign_in again. |
| `needs_user` | `push` | The site waits for an approval on another device. The tab is waiting. Ask the user to finish this step there, then call sign_in again. |
| `needs_user` | `hardware_key` | The site wants a security key or passkey. The tab is waiting. Ask the user to finish this step there, then call sign_in again. |
| `needs_user` | `captcha` | The site shows a captcha. The tab is waiting. Ask the user to finish this step there, then call sign_in again. |
| `needs_user` | `other_site` | The sign-in continues on another site, where nothing was filled. The tab is waiting. Ask the user to finish this step there, then call sign_in again. |
| `needs_user` | `unknown` | The site wants something that could not be filled in. The tab is waiting. Ask the user to finish this step there, then call sign_in again. |
| `failed` | `rejected` | The site did not accept the sign-in. Do not retry: repeated failures can lock the account. Tell the user. |
| `failed` | `code_rejected` | The site refused two authenticator codes in a row. The clock of this computer or the stored code may be wrong. Tell the user. |
| `failed` | `unclear` | The form was submitted but the page did not say what happened. Look at the page. |
| `failed` | `page_closed` | The page was closed or replaced during the sign-in. |
| `failed` | `browser_gone` | The browser or its extension stopped during the sign-in. |
| `failed` | `timeout` | The sign-in took too long and was stopped. |

Secrets for a command. The keys of one command stand or fall together: each key that needs asking is its own question, all shown at once, and any refusal refuses the command and withdraws the rest. `url` may omit `https://`. `field` is `password` (default), `username` or a custom field. `code` is refused with `no_field`: codes are for sign-ins only. Names of fields and variables have at most 128 characters, the program 1024. `program` is the full path of the file that will be started, found once by the `ygg` process that then starts exactly that path; a longer one is refused. `inline` is true if that program runs code or other programs that it is told on the spot, `replaceable` if programs of the user can put something else in its place (section 6). A path is refused if it holds anything that does not show as itself: control and direction characters, invisible letters, line breaks, any space but the ordinary one, or two of those in a row. A `url` whose host is below no public suffix, no IP address and not `localhost` is `bad_request` and is not recorded: it may be a key typed in the wrong place.

```
agent     {"type":"secrets","id":"2","program":"/usr/bin/gh","secrets":{"GH_TOKEN":{"url":"https://github.com","account":"mo@example.com","field":"api-key"}}}
agent     {"type":"secrets","id":"2","program":"/usr/bin/bash","inline":true,"secrets":{"GH_TOKEN":{"url":"https://github.com","account":"mo@example.com","field":"api-key"}}}
agent     {"type":"secrets","id":"2","program":"/home/mo/bin/deploy","replaceable":true,"secrets":{"GH_TOKEN":{"url":"https://github.com","account":"mo@example.com","field":"api-key"}}}
daemon    {"type":"result","id":"2","result":{"values":{"GH_TOKEN":"test-value-0123456789"}}}
```

This is the only reply that carries a secret. It goes to the `ygg` process that runs the command, not to the agent. Why the daemon does not run the command itself: a background process that runs any command on request would let an agent out of its sandbox, and would have to imitate the caller's folder, environment and signals. The price is that a program can ask the socket for a key instead of running a command; it could get the same key from a command anyway (section 0).

User commands:

```
user      {"type":"status","id":"3"}
daemon    {"type":"result","id":"3","result":{"version":"0.1.0","pid":4242,"browsers":[{"browser":"firefox","version":"0.1.0","may_answer":true}],"providers":[{"name":"keepassxc","state":"ready"},{"name":"bitwarden","state":"locked"}],"rules":{"ok":true,"count":3}}}
user      {"type":"pair","id":"4","provider":"keepassxc"}
user      {"type":"unlock","id":"5","provider":"bitwarden","secret":"test-master-password"}
daemon    {"type":"result","id":"5","result":{}}
user      {"type":"add_code","id":"6","url":"https://github.com","account":"mo@example.com","otpauth":"otpauth://totp/GitHub:mo?secret=JBSWY3DPEHPK3PXP&issuer=GitHub"}
daemon    {"type":"error","id":"6","code":"manual_step","message":"This password manager cannot take the code from another program. Follow the steps shown.","vault":"keepassxc","name":"GitHub"}
user      {"type":"check_code","id":"12","url":"https://example.org","account":"demo"}
daemon    {"type":"result","id":"12","result":{}}
user      {"type":"sign_ins","id":"9","mode":"allow"}
user      {"type":"auto","id":"10","on":true,"command":"/home/mo/.local/bin/claude"}
user      {"type":"auto","id":"11","on":false}
user      {"type":"stop","id":"7"}
user      {"type":"questions","id":"8"}
daemon    {"type":"result","id":"8","result":{"items":[{"id":"a1","agent":"claude","use":"sign_in","site":"github.com","accounts":[{"id":"keepassxc:5f1c0000000000000000000000000001","account":"mo@example.com","name":"GitHub"}],"expires_at":1767225720000,"always":true}]}}
user      {"type":"answer","id":"a1","decision":"allow_once","account_id":"keepassxc:5f1c0000000000000000000000000001"}
daemon    {"type":"result","id":"a1","result":{"rule_error":"internal"}}
```

`check_code` asks the selected password manager for an authenticator code without signing in. The account is optional. A successful reply is empty. It confirms that the provider supplied a usable code, without testing it against the site. History records the site, provider and outcome after the lookup.

`auto` turns the automatic check on or off (section 6.1), with `{}` as its result; `status` has `"auto":true` while it is on. `questions` gives the same items as `approvals`; `note` in one of them is why the check left it to the user. The `answer` of a user has the id of the question, and gets a `result`, with `rule_error` if its rule could not be saved, or `question_closed`. Provider `state` is `ready`, `locked`, `not_running`, `not_paired` or `error`. `status` never unlocks anything or opens a dialog.

### 2.3 Daemon and extension

```
daemon    {"type":"ping"}
extension {"type":"pong"}
daemon    {"type":"find_tabs","id":"f1","url":"https://github.com/login","tab_id":42}
extension {"type":"tabs","id":"f1","match":"exact","tabs":[{"tab_id":42,"origin":"https://github.com","access":true}]}
extension {"type":"tabs","id":"f1","match":"none","tabs":[]}
daemon    {"type":"start","id":"op1","tab_id":42,"origin":"https://github.com"}
extension {"type":"form","id":"op1","step":1,"origin":"https://github.com","action_origin":"https://github.com","needs":["username","password"],"rejected":false}
daemon    {"type":"fill","id":"op1","step":1,"origin":"https://github.com","values":{"username":"mo@example.com","password":"test-Passw0rd \"é\""}}
extension {"type":"form","id":"op1","step":2,"origin":"https://github.com","action_origin":"https://github.com","needs":["code"],"rejected":false}
daemon    {"type":"fill","id":"op1","step":2,"origin":"https://github.com","values":{"code":"492039"},"expires_at":1767225630000}
extension {"type":"form","id":"op1","step":2,"origin":"https://github.com","action_origin":"https://github.com","needs":["username","password"],"rejected":false,"filled":["username"]}
extension {"type":"form","id":"op1","step":3,"origin":"https://github.com","action_origin":"https://github.com","needs":["code"],"rejected":true}
extension {"type":"form","id":"op1","step":3,"origin":"https://github.com","action_origin":"https://github.com","needs":["code"],"rejected":false,"stale":true}
daemon    {"type":"end","id":"op1"}
extension {"type":"done","id":"op1","outcome":"signed_in","cleared":true}
extension {"type":"done","id":"op1","outcome":"needs_user","reason":"text_message","cleared":true}
extension {"type":"done","id":"op1","outcome":"failed","reason":"unclear","cleared":true}
extension {"type":"done","id":"op1","outcome":"ended","cleared":true}
extension {"type":"done","id":"op1","outcome":"error","reason":"no_form","cleared":true}
```

- `find_tabs` goes to every connected browser. `match` is the best group that has a tab: `exact`, `no_fragment`, `no_query`, `origin`, or `none` (section 3.1).
- Only with `sign_in_tabs: "private"` does the daemon send `private_only: true` on `find_tabs` and `start`. Only then does the extension include `private: true` for a match the browser marks as incognito. Selection and ambiguity checks stay the same. A missing or false flag on the selected tab stops the sign-in before any vault lookup. The extension rechecks the tab before injection and the browser's sender on each page connection.
- `start` begins a sign-in, `id` names it from then on. At most one per tab.
- `form` says what the page asks for now. `needs` is a non-empty subset of `username`, `password`, `code`. `action_origin` is where the form would be sent. `rejected`: the last code was refused. `stale`: the code got too old before it was submitted. `filled`: what of the last `fill` really got into the page, for a page may send itself after the user name; missing means all of it. `step` counts up from 1; after 6 the daemon ends with `failed`/`unclear`.
- `fill` answers one `form` with the same `step`, and only with values in its `needs`. A name the vault does not have is left out; if `password` or `code` is missing the daemon sends `end` instead. `expires_at` (milliseconds since 1970) is present exactly when `code` is.
- `end` stops at any point. The extension clears and answers `done`. The daemon waits 3 s for that, then treats the browser as gone.
- `done` is always last. `outcome` is `signed_in`, `needs_user`, `failed`, `ended` or `error`; `reason` is a reason of section 2.2, or for `error` an error code. `cleared` is false only if a filled field could not be emptied; the daemon then returns `failed`/`unclear`.
- The extension never sends a page's text, title or full address.
- `ping` every 20 s; two missing `pong`s close the connection.

Questions and rules:

```
daemon    {"type":"approvals","items":[{"id":"a1","agent":"claude","use":"sign_in","site":"github.com","accounts":[{"id":"keepassxc:5f1c0000000000000000000000000001","account":"mo@example.com","name":"GitHub"}],"expires_at":1767225720000,"always":true}]}
daemon    {"type":"approvals","items":[{"id":"a5","agent":"claude","use":"sign_in","site":"github.com","accounts":[{"id":"keepassxc:5f1c0000000000000000000000000001","account":"mo@example.com","name":"GitHub"}],"expires_at":1767225720000,"always":true,"through":"agentsurf"}]}
daemon    {"type":"approvals","items":[{"id":"a2","agent":"codex","use":"command","site":"api.example.com","program":"/usr/bin/curl","accounts":[{"id":"keepassxc:5f1c0000000000000000000000000002","account":"svc","name":"Example API"}],"expires_at":1767225720000,"keys":[{"variable":"API_TOKEN","field":"api-key"},{"variable":"API_USER","field":"username"}],"always":true}]}
daemon    {"type":"approvals","items":[{"id":"a3","agent":"codex","use":"command","site":"api.example.com","program":"/usr/bin/bash","accounts":[{"id":"keepassxc:5f1c0000000000000000000000000002","account":"svc","name":"Example API"}],"expires_at":1767225720000,"keys":[{"variable":"API_TOKEN","field":"api-key"}],"always":false,"inline":true}]}
daemon    {"type":"approvals","items":[{"id":"a4","agent":"codex","use":"command","site":"api.example.com","program":"/home/mo/bin/deploy","accounts":[{"id":"keepassxc:5f1c0000000000000000000000000002","account":"svc","name":"Example API"}],"expires_at":1767225720000,"keys":[{"variable":"API_TOKEN","field":"api-key"}],"always":false,"replaceable":true}]}
daemon    {"type":"approvals","items":[]}
extension {"type":"answer","id":"a1","decision":"allow_always","account_id":"keepassxc:5f1c0000000000000000000000000001"}
extension {"type":"answer","id":"a1","decision":"refuse"}
daemon    {"type":"error","id":"a1","code":"internal","message":"Something went wrong inside Yggdrasil. Nothing secret is in this message."}
daemon    {"type":"error","id":"a1","code":"remote_controlled","message":"This browser is under remote control, or Yggdrasil cannot tell. So it cannot answer questions or change rules. The user can run in a terminal: ygg approve"}
extension {"type":"sign_ins","id":"r0","mode":"ask"}
extension {"type":"get_rules","id":"r1"}
extension {"type":"put_rule","id":"r2","rule":{"agent":"claude","site":"github.com","use":"sign_in","action":"allow"}}
extension {"type":"put_rule","id":"r4","rule":{"agent":"claude","site":"github.com","use":"command","program":"/usr/bin/gh","action":"allow"}}
extension {"type":"put_rule","id":"r5","rule":{"agent":"claude","through":"agentsurf","site":"github.com","use":"sign_in","action":"allow"}}
extension {"type":"delete_rule","id":"r3","rule":{"agent":"claude","site":"github.com","use":"sign_in","action":"allow"}}
daemon    {"type":"rules","id":"r1","mode":"ask","default":"ask","rules":[{"agent":"claude","site":"github.com","use":"sign_in","action":"allow"}]}
daemon    {"type":"error","id":"r1","code":"rules_invalid","message":"The rules file has a mistake, so everything is refused until the user fixes it."}
```

`approvals` is the complete list of site and command questions and goes to every browser on connecting and on each change. `decision` is `allow_once`, `allow_always`, `refuse` or `never`; the first answer counts, later ones are ignored. `account_id` is required with an allowing answer when several accounts were offered. For a command, `program`, `inline` and `replaceable` are as in the request, and `keys` lists what it gets; all keys from the same site and account are one question. `through` is there when a surface asks, and names it. `always` is false when a rule for this agent and host would not lead to `allow`, because an `ask` or `never` rule that covers more wins, the host is a public suffix, or the command is `inline` or `replaceable`: the popup then offers no *Always allow* and says why. If the rule of an *Always allow* or *Never* cannot be saved, the answer still counts this once and the browser gets an `error` with the id of the question. `get_rules`, `sign_ins`, `put_rule` and `delete_rule` answer with `rules`; `put_rule` replaces the rule with the same agent, `through`, site, use and program.

Sequences for the common cases are in `testdata/protocol/conversations/`.

### 2.4 Agent tools (MCP)

Two tools. There is no tool to list entries, read rules or read history.

```json
[
 {
  "name": "sign_in",
  "inputSchema": {
   "type": "object",
   "additionalProperties": false,
   "required": [
    "url"
   ],
   "properties": {
    "url": {
     "type": "string",
     "description": "The address the tab shows. Only used to find the tab: the browser decides which site it really is."
    },
    "tab_id": {
     "type": "integer",
     "description": "The browser's own tab id, if your browser tool gives one. Helps when several tabs show the same address."
    },
    "choice": {
     "type": "string",
     "description": "Only after an ambiguous_tab error: the choice of the tab you want, copied from that list. Picks exactly that tab."
    },
    "account": {
     "type": "string",
     "description": "Only after an ambiguous_account error: an account name, or an id from that list if the names are the same."
    }
   }
  },
  "outputSchema": {
   "type": "object",
   "required": [
    "status",
    "message"
   ],
   "properties": {
    "status": {
     "enum": [
      "signed_in",
      "needs_code",
      "needs_user",
      "failed",
      "error"
     ]
    },
    "reason": {
     "type": "string"
    },
    "code": {
     "type": "string"
    },
    "message": {
     "type": "string"
    },
    "after_submit": {
     "type": "boolean",
     "description": "With status error: something had already been submitted to the site."
    },
    "site": {
     "type": "string"
    },
    "account": {
     "type": "string"
    },
    "browser": {
     "type": "string"
    },
    "tab_id": {
     "type": "integer"
    },
    "tabs": {
     "type": "array"
    },
    "accounts": {
     "type": "array"
    }
   }
  }
 },
 {
  "name": "run_with_secrets",
  "inputSchema": {
   "type": "object",
   "additionalProperties": false,
   "required": [
    "argv",
    "secrets"
   ],
   "properties": {
    "argv": {
     "type": "array",
     "minItems": 1,
     "items": {
      "type": "string"
     }
    },
    "secrets": {
     "type": "object",
     "minProperties": 1,
     "maxProperties": 16,
     "propertyNames": {
      "pattern": "^[A-Za-z_][A-Za-z0-9_]*$",
      "maxLength": 128
     },
     "additionalProperties": {
      "type": "object",
      "additionalProperties": false,
      "required": [
       "url"
      ],
      "properties": {
       "url": {
        "type": "string",
        "description": "Site the key belongs to, e.g. github.com"
       },
       "account": {
        "type": "string",
        "description": "Only after an ambiguous_account error: an account name, or an id from that list if the names are the same."
       },
       "field": {
        "type": "string",
        "description": "password (default), username, or the name of a custom field",
        "maxLength": 128
       }
      }
     }
    },
    "cwd": {
     "type": "string"
    },
    "stdin": {
     "type": "string"
    },
    "timeout_seconds": {
     "type": "integer",
     "minimum": 1,
     "maximum": 1800,
     "default": 120
    }
   }
  },
  "outputSchema": {
   "type": "object",
   "required": [
    "status"
   ],
   "properties": {
    "status": {
     "enum": [
      "exited",
      "timed_out",
      "error"
     ]
    },
    "exit_code": {
     "type": "integer"
    },
    "stdout": {
     "type": "string"
    },
    "stderr": {
     "type": "string"
    },
    "truncated": {
     "type": "boolean"
    },
    "code": {
     "type": "string"
    },
    "message": {
     "type": "string"
    },
    "accounts": {
     "type": "array"
    }
   }
  }
 }
]
```

`mcp-tools.json` is the exact `tools` array, with descriptions. A result carries the same object as `structuredContent` and as text. Outcomes `signed_in`, `needs_code`, `needs_user` and `failed` have `isError: false`; an `error` from the daemon becomes `status: "error"` with its `code`, `message` and lists, and `isError: true`.

MCP changed its opening in revision [2026-07-28](https://modelcontextprotocol.io/specification/2026-07-28/basic/versioning): no handshake, a version in every request. Installed agents use both forms, so the server speaks both, as that page allows:

- `initialize` selects the old form for the process. Reply with the requested version if it is `2025-06-18` or `2025-11-25`, else `2025-11-25`. A `ping` gets `{}`.
- A request with `_meta["io.modelcontextprotocol/protocolVersion"]` is answered in the new form: results add `resultType`; `server/discover` and `tools/list` add `ttlMs` and `cacheScope`; an unknown version gets error -32022.
- Notifications never get a reply. `notifications/cancelled` cancels the call and no reply follows. End of input cancels everything and exits.
- Only JSON-RPC goes to standard output. Tool calls run in parallel.

```
# initialize (2025-11-25 and earlier)
→ {"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"example","version":"1.0.0"}}}
← {"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-11-25","capabilities":{"tools":{}},"serverInfo":{"name":"yggdrasil","version":"0.1.0"},"instructions":"Sign in to websites and use API keys from the user's password manager without seeing them. When a page asks for a password or an authenticator code, call sign_in instead of asking the user. For commands that need a key, call run_with_secrets. Never ask the user to paste a secret into the chat."}}
# server/discover (2026-07-28)
→ {"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"example","version":"1.0.0"},"io.modelcontextprotocol/clientCapabilities":{}}}}
← {"jsonrpc":"2.0","id":1,"result":{"resultType":"complete","supportedVersions":["2026-07-28","2025-11-25","2025-06-18"],"capabilities":{"tools":{}},"_meta":{"io.modelcontextprotocol/serverInfo":{"name":"yggdrasil","version":"0.1.0"}},"instructions":"Sign in to websites and use API keys from the user's password manager without seeing them. When a page asks for a password or an authenticator code, call sign_in instead of asking the user. For commands that need a key, call run_with_secrets. Never ask the user to paste a secret into the chat.","ttlMs":3600000,"cacheScope":"public"}}
# ping
→ {"jsonrpc":"2.0","id":2,"method":"ping"}
← {"jsonrpc":"2.0","id":2,"result":{}}
# sign_in, legacy
→ {"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"sign_in","arguments":{"url":"https://github.com/login","tab_id":42}}}
← {"jsonrpc":"2.0","id":3,"result":{"content":[{"type":"text","text":"{\"status\":\"signed_in\",\"message\":\"No sign-in form is left, so the site seems to have accepted it. Look at the page to confirm.\",\"site\":\"github.com\",\"account\":\"mo@example.com\",\"browser\":\"firefox\",\"tab_id\":42}"}],"structuredContent":{"status":"signed_in","message":"No sign-in form is left, so the site seems to have accepted it. Look at the page to confirm.","site":"github.com","account":"mo@example.com","browser":"firefox","tab_id":42},"isError":false}}
# sign_in, 2026-07-28
→ {"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"sign_in","arguments":{"url":"https://github.com/login"},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"example","version":"1.0.0"},"io.modelcontextprotocol/clientCapabilities":{}}}}
← {"jsonrpc":"2.0","id":3,"result":{"resultType":"complete","content":[{"type":"text","text":"{\"status\":\"needs_user\",\"reason\":\"text_message\",\"message\":\"The site sent a code by text message or phone call. The tab is waiting. Ask the user to finish this step there, then call sign_in again.\",\"site\":\"github.com\",\"account\":\"mo@example.com\",\"browser\":\"firefox\",\"tab_id\":42}"}],"structuredContent":{"status":"needs_user","reason":"text_message","message":"The site sent a code by text message or phone call. The tab is waiting. Ask the user to finish this step there, then call sign_in again.","site":"github.com","account":"mo@example.com","browser":"firefox","tab_id":42},"isError":false}}
# sign_in, error
→ {"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"sign_in","arguments":{"url":"https://github.com/login"}}}
← {"jsonrpc":"2.0","id":4,"result":{"content":[{"type":"text","text":"{\"status\":\"error\",\"code\":\"ambiguous_tab\",\"message\":\"Several tabs show that address. Call again with the choice of one of these tabs.\",\"tabs\":[{\"tab_id\":42,\"browser\":\"firefox\",\"choice\":\"k3f9-42\"},{\"tab_id\":57,\"browser\":\"chrome\",\"choice\":\"q81x-57\"}]}"}],"structuredContent":{"status":"error","code":"ambiguous_tab","message":"Several tabs show that address. Call again with the choice of one of these tabs.","tabs":[{"tab_id":42,"browser":"firefox","choice":"k3f9-42"},{"tab_id":57,"browser":"chrome","choice":"q81x-57"}]},"isError":true}}
# run_with_secrets
→ {"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"run_with_secrets","arguments":{"argv":["sh","-c","echo \"token: $GH_TOKEN\""],"secrets":{"GH_TOKEN":{"url":"github.com","field":"api-key"}}}}}
← {"jsonrpc":"2.0","id":5,"result":{"content":[{"type":"text","text":"{\"status\":\"exited\",\"exit_code\":0,\"stdout\":\"token: [redacted by yggdrasil]\\n\",\"stderr\":\"\",\"truncated\":false}"}],"structuredContent":{"status":"exited","exit_code":0,"stdout":"token: [redacted by yggdrasil]\n","stderr":"","truncated":false},"isError":false}}
# run_with_secrets, timed out
→ {"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"run_with_secrets","arguments":{"argv":["sleep","99"],"secrets":{"K":{"url":"github.com"}},"timeout_seconds":1}}}
← {"jsonrpc":"2.0","id":6,"result":{"content":[{"type":"text","text":"{\"status\":\"timed_out\",\"stdout\":\"\",\"stderr\":\"\",\"truncated\":false}"}],"structuredContent":{"status":"timed_out","stdout":"","stderr":"","truncated":false},"isError":true}}
# unknown tool
→ {"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"nope","arguments":{}}}
← {"jsonrpc":"2.0","id":7,"error":{"code":-32602,"message":"Unknown tool: nope"}}
# unknown method
→ {"jsonrpc":"2.0","id":8,"method":"resources/list"}
← {"jsonrpc":"2.0","id":8,"error":{"code":-32601,"message":"Method not found: resources/list"}}
# unsupported version
→ {"jsonrpc":"2.0","id":9,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"1900-01-01","io.modelcontextprotocol/clientInfo":{"name":"example","version":"1.0.0"},"io.modelcontextprotocol/clientCapabilities":{}}}}
← {"jsonrpc":"2.0","id":9,"error":{"code":-32022,"message":"Unsupported protocol version","data":{"supported":["2026-07-28","2025-11-25","2025-06-18"],"requested":"1900-01-01"}}}
# not JSON
→ {nope
← {"jsonrpc":"2.0","id":null,"error":{"code":-32700,"message":"Parse error"}}
# cancelled, no reply
→ {"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":3,"reason":"user"}}
```

The server is about 200 lines without an SDK, which is why none is used (R12).

### 2.5 Timeouts

| What | Limit | Then |
|---|---|---|
| `find_tabs` reply | 5 s | that browser is ignored |
| form appears after `start` | 5 s | `no_form` |
| one provider call | 30 s | `vault_timeout` |
| the user answers | 120 s | `no_answer`, a refusal |
| submit button becomes enabled | 2 s | clear, `no_submit` |
| page keeps the values after a scripted submit | 5 s | clear, keep watching |
| page reacts after a submit | 15 s | `failed`/`unclear` |
| sign-in without the time spent asking | 120 s | `end`, then `failed`/`timeout` |
| unfinished sign-in is remembered | 15 min | forgotten |
| command | 120 s, at most 30 min | process group killed, `timed_out` |

Codex [stops a tool after 60 s](https://learn.chatgpt.com/docs/extend/mcp) unless told otherwise, so install sets 300 s there. [Claude Code's limit is about 28 hours](https://code.claude.com/docs/en/mcp).

### 2.6 Errors

One closed list. Texts are fixed; text from a password manager, a page or the system never reaches an agent.

| Code | When | Text |
|---|---|---|
| `bad_request` | missing or wrong field, unknown type, over a limit | The request is not valid. |
| `not_allowed` | message type does not belong to the role in hello | This connection may not do that. |
| `version_mismatch` | protocol number in hello is not supported; the connection closes | Program and extension speak different versions. The user has to update Yggdrasil. |
| `daemon_unavailable` | the native host or a client cannot reach or start the daemon | Yggdrasil could not start. |
| `internal` | recovered panic, unexpected I/O error | Something went wrong inside Yggdrasil. Nothing secret is in this message. |
| `cancelled` | cancel message, or the client closed its connection | The request was cancelled. |
| `no_browser` | sign_in with no browser connection | No browser with the Yggdrasil extension is connected. |
| `no_tab` | no candidate, tab_id is on another origin than url, or choice is no longer valid | No open tab shows that address. |
| `ambiguous_tab` | more than one candidate; carries tabs | Several tabs show that address. Call again with the choice of one of these tabs. |
| `tab_busy` | second sign_in for the same tab | A sign-in is already running in that tab. |
| `tab_not_loaded` | the browser unloaded the tab to save memory, or restored it without loading it | The browser has not loaded that tab, so nothing was filled. Load its page, then call sign_in again. |
| `private_tab_only` | the extension did not confirm private mode, or a surface requested sign-in under the private-only policy | Sign-in requires a private window confirmed by the Yggdrasil extension. |
| `tab_hidden` | nothing usable is visible, the tab is hidden, and it holds sign-in fields that cannot be seen; also after a step, with after_submit | The page has a sign-in form that browsers only draw while the tab is shown. Show that tab with your browser tool, then call sign_in again. |
| `not_https` | scheme check on the origin the browser reports | Passwords are only filled on https pages, or on localhost. |
| `no_site_access` | host permission missing, or a page extensions may not touch | The user has not given the extension access to this site. |
| `no_form` | probe found nothing in 5 s and there is no unfinished sign-in | No sign-in form is visible. Open it first. Forms inside a frame of another site are not supported. |
| `ambiguous_form` | several password fields without autocomplete=current-password | This looks like a sign-up or change-password form, so nothing was filled. |
| `cross_site_form` | action origin has another registrable domain or is not https | The form would send the password to another site, so nothing was filled. |
| `no_submit` | nothing to submit with, or the button stayed disabled for 2 s | The form has no button that can be pressed. The values were cleared. |
| `no_entry` | no provider returned an entry | The password manager has no entry for this site. |
| `no_field` | run_with_secrets names a field the entry lacks | The entry has no such field. |
| `ambiguous_account` | more than one entry, rule is allow; carries accounts | Several accounts fit. Call again with one of these account names or ids. |
| `denied_by_rule` | a never rule | The user's rules do not allow this. Do not try again. |
| `refused_by_user` | answer refuse or never | The user refused. |
| `no_answer` | 120 s passed, or too many questions are open | The user did not answer in time, so this counts as a refusal. They can answer in a terminal: ygg approve, which also waits for the next question. Tell them, and try again when they are there. |
| `remote_controlled` | answer, sign_ins, put_rule or delete_rule from a browser that runs under remote control, or cannot be identified | This browser is under remote control, or Yggdrasil cannot tell. So it cannot answer questions or change rules. The user can run in a terminal: ygg approve |
| `terminal_only` | the same with "answers": "terminal" in config.json | The settings allow answers and new rules only in a terminal. The user can run there: ygg approve |
| `question_closed` | answer of a user to a question that is not open, or for an account it does not offer | This question is not open any more, or it does not offer that account. |
| `not_by_hand` | answer, sign_ins or auto with on, from a ygg that was not started by hand in a terminal window | Only the user can do this, in a terminal window on their own screen. Ask them to do it. |
| `no_judge` | auto with on, and claude is missing, not signed in with a subscription, or gives no usable answer | Claude Code could not be used for the automatic check, so it stays off. |
| `rules_invalid` | rules.json does not parse or validate | The rules file has a mistake, so everything is refused until the user fixes it. |
| `vault_not_running` | no KeePassXC socket; op or bw not found | The password manager is not running, or its browser integration is off. |
| `vault_not_paired` | no association, or KeePassXC does not know it | The user has to connect Yggdrasil to the password manager once: ygg pair. |
| `vault_locked` | locked database, no session key or token in memory | The password manager is locked. Ask the user to unlock it, then try again. |
| `vault_timeout` | provider call ran out of time | The password manager did not answer in 30 s. A dialog of its own may be waiting for the user. |
| `vault_error` | any other provider error; its own text is never passed on | The password manager refused the request. |
| `vault_too_old` | op older than 2.30 | The password manager's command line program is too old and has to be updated. |
| `secret_too_short` | a secret under 4 bytes for a command | This value is too short to be removed from the output safely, so the command was not run. |
| `code_exists` | add_code on an entry with a code | The entry already has an authenticator code. Yggdrasil does not replace it. |
| `manual_step` | add_code with KeePassXC or 1Password | This password manager cannot take the code from another program. Follow the steps shown. |

## 3. Sign-in

### 3.1 Finding the tab (R3)

`url` is required and `tab_id` optional. The address only searches; what is filled depends on the origin the browser reports (R4). `tab_id` alone would be unsafe: tools number tabs in their own ways, and number 3 of one may be the user's own tab in another browser.

1. The extension compares `url` with all its tabs: equal; equal without fragment; equal without query and fragment. The first group with a tab is the answer.
2. With `tab_id`, only that tab counts and the same origin is enough (`match: "origin"`), since pages redirect.
3. The daemon takes the best group over all browsers. One tab: go on. None: `no_tab`. More: `ambiguous_tab`.
4. Tab ids of two browsers can be equal, so each listed tab has a `choice`: a short token made by the daemon, valid while that browser is connected. A `sign_in` with `choice` asks only that browser for only that tab, as in 2, and ignores `tab_id`; the origin of `url` must still be the tab's.

Host permissions are enough to [read the address of a tab](https://developer.chrome.com/docs/extensions/reference/api/tabs); the `tabs` permission is not requested. Private windows are not visible unless the user allows the extension there.

### 3.2 Order of checks in the daemon

1. The tab, as above. The origin is https, or http on `localhost`, `127.0.0.1` or `[::1]`; else `not_https`.
2. An unfinished sign-in in that tab, by the same agent, on the same registrable domain, for the same account if one is named, younger than 15 min: use its account, and go to 6 if the rule for the host is `allow`, or is `ask` and the user has already allowed this very host for it. Otherwise go on with 3. The 15 min are counted from the first pause and are not extended by going on. The record stays until a sign-in in the tab ends or pauses, so neither another agent's call nor a locked vault loses it.
3. The rule for `sign_in`. `never` ends here, before the vault is touched.
4. `Find` in all providers. No entry: `no_entry`, or the lock error if a provider was locked. `account` narrows. If the rule is `allow` and several remain: `ambiguous_account`.
5. If the rule is `ask`: first the automatic check, if it is on (section 6.1). Unless that says yes, a question that lists the accounts, so the user picks one and the agent learns no account names first.
6. `start`. On each `form`: check again that the origin is allowed as in 1; that its registrable domain is that of step 1; the rule for its host, as below; that the chosen entry is still found for it; that `action_origin` is https (or localhost) with the same registrable domain, else `cross_site_form`. A later step on another domain ends as `needs_user`/`other_site`.
7. Write the `started` line of the history. Fetch only what `needs` lists, at that moment. Check the rule once more, since the vault and the wait for a code take time, and send `fill`. The password is sent once per sign-in, unless the extension says in `filled` that the last one never got into the page. If it is needed again after a pause and the rule is `ask`, the user is asked again.

The rule for the host of a form: `never` stops. `ask` asks, unless the user has already allowed this host in this sign-in. For a later step on another host of the same domain, only an `ask` rule that covers that host and not the one already allowed asks; the default does not, since such steps are common and the entry has to fit anyway.

### 3.3 In the page

`background.js` runs `page.js` in the top frame with [`scripting.executeScript`](https://developer.chrome.com/docs/extensions/reference/api/scripting), without any secret. `page.js` connects back with `runtime.connect`. The background accepts the port only if [`port.sender`](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/runtime/MessageSender) shows the right tab, frame 0 and the expected origin. A port belongs to one document, so a value sent through it cannot reach a page that replaced that document. Both browsers fill in the sender's origin **[tried]**.

`page.js` runs in the extension's isolated world. Page scripts cannot see its variables; they can see the form fields. Background tabs work: filling and submitting were done in a hidden tab without focus **[tried]**. Hidden pages have slow timers, so `page.js` uses none for its work; the background sends it `check` every 250 ms.

**Finding fields.** Reuse `pageFill` from the prototype (`src/fill.js`): visible inputs only; the document, open and closed shadow roots ([`dom.openOrClosedShadowRoot`](https://developer.chrome.com/docs/extensions/reference/api/dom), or the element property in Firefox; **[tried]**) and frames of the same origin. `autocomplete` first, then name, id, label and placeholder. A frame of another origin is never entered. Changes from the prototype:

- Filling needs `type=password` for the password. A field the page shows as plain text is not used, so a screenshot shows dots.
- `needs` contains `username` whenever a user name field that can be changed is shown.
- After a password step, a lone e-mail field does not count as a sign-in form.
- Split boxes: a run of 4 to 10 visible one-character inputs that belong together. Its length must equal the length of the code, else nothing is filled and the result is `needs_user`/`unknown`.
- A code field takes whatever the vault gives: 6 to 10 digits or the 5 letters and digits of Steam. If `maxlength` is shorter than the code, treat as above.
- Before `needs: ["code"]`, text near the field is checked against a word list in `page.js`: mentions of a text message or phone number give `needs_user`/`text_message`, of e-mail `email_code`. If the text also names an authenticator, or says nothing, the code is asked from the vault. The list is English, German, French and Spanish; another language falls to the site rejecting the code.

**Filling and submitting**, all in one turn of `page.js`, with no waiting between except for a disabled button:

1. `location.origin` equals `fill.origin`, the fields are still in the document, the form's target is still the one reported. The target is the submit button's `formaction`, else the form's `action`, else the page. Otherwise clear, `done` with `failed`/`page_closed` (or `cross_site_form`).
2. With a code: more than 2 s before `expires_at`, else clear and send `form` with `stale`.
3. Set the values with the browser's own setter and send `input`, `change` and `blur` events, as the prototype does.
4. Repeat check 1, since those events ran page code. Then press the button: the form's submit button by `click()`; else `form.requestSubmit()`; else, without a form, the nearest visible button whose text or type fits. A disabled button is watched for 2 s. A code field often sends itself with the last digit: when only a code was filled, the page is watched for 1 s first (2 s in a hidden tab, whose timers run once a second), and the button is left alone if the field leaves, empties or goes off, or an error or spinner shows. **Not solved:** a page that sends the code by script, shows no sign of it and gets no answer in that time receives the code twice. A request that has started cannot be seen from an extension's isolated world, only one that has ended, and the permission that would show it (`webRequest`) is not worth it.
5. Clear, as follows.

### 3.4 Clearing (R2)

- **The browser submits the form itself** (a `submit` event fired, and `defaultPrevented` is still false once the click returns): the request body is fixed during the click, so the password and code fields are emptied in the same turn, right after `click()` returns. The site still received the exact password, in Firefox and in Chromium **[tried]**. No other script, tool or screenshot gets a turn in between, except listeners in the page itself.
- **A script submits it** (the event was stopped, or none fired): the script may read the field later, for example after a captcha. The fields are emptied at the first of: they leave the page, a new step or an error shows, the document goes away, 5 s passed.
- **Always**: on `pagehide`, so that Back does not bring a filled page from the browser's cache; when the port closes; on `end`. `page.js` also sets one 20 s timer as a last resort.
- Emptying sets `""` without events while a submit may still run, so the page's own copy is not disturbed. When the verdict is in and the field still exists, `input` and `change` follow, so frameworks drop their copy too.
- Then every field that was filled is read back; `cleared` is true only if none still holds the value. The user name stays; it is not a secret.

The agent's call returns only after `done`, so after clearing.

### 3.5 What happened

After a submit the background sends `check` until one of these holds for two checks in a row, 1 s after the last navigation:

| Seen | Result |
|---|---|
| a sign-in form with something new to fill | next `form` |
| a code field again after a code-only step | `form` with `rejected: true` |
| the password form again in a new document, or still there with a new visible error (`role=alert`, `aria-invalid`, or words such as "incorrect password" in the four languages) | `failed`/`rejected` |
| such words, new, on a short page of the same site without a form; on a longer page or another site | `failed`/`rejected`; `failed`/`unclear` |
| after a second code the same words as before, for 5 s | `form` with `rejected: true` |
| the tab is hidden, and a sign-in field that was not filled yet is there but cannot be seen | error `tab_hidden` |
| words about a code and short empty fields that are not understood | `needs_user`/`unknown` |
| text about approving on a phone; a security key or passkey; a visible captcha frame (reCAPTCHA, hCaptcha, Turnstile, Arkose, DataDome) | `needs_user` with `push`, `hardware_key`, `captcha` |
| no sign-in form, and the form's fields left or the document changed; with a spinner in the page only after 5 quiet seconds | `signed_in` |
| none of these in 15 s | `failed`/`unclear` |

`signed_in` is an inference: "no sign-in form is left". No page tells it for certain, so the message asks the agent to look. Everything else that waits for a person and matches no word list ends as `unclear` or, wrongly, `signed_in`.

Browsers stop animation frames in hidden tabs **[tried: none in Chromium, about one a second in Firefox]**, so forms that fade in may never show there. Nothing the extension may do changes that (`tabs.warmup` in Firefox does not), and fields that cannot be seen are not filled, so the agent is told to show the tab.

A new document: the port closes; when `tabs.onUpdated` reports `complete`, `page.js` is injected again and the origin goes to the daemon in the next `form`.

**`needs_user` and `needs_code` keep the half-finished sign-in.** Values are cleared and the page is otherwise left alone: no reload, no navigation. The daemon remembers tab, site, agent and account, no secret. The user finishes the step in that tab; the agent calls `sign_in` again. If a form is left, it goes on there with the same account (section 3.2, step 2). If no form is left, nobody can tell whether the user finished, went back or closed a dialog, so the answer is `failed`/`unclear`, which asks the agent to look at the page.

### 3.6 Authenticator codes (R13)

- A code is fetched only when a `form` asks for it, never in advance, and never together with a password unless both are on one page.
- The daemon starts with a 30-second period and uses the period returned by the provider when available. It calculates expiry from the start of the lookup so a slow reply cannot extend a code's lifetime. With less than 5 seconds left it waits for the next window. It makes at most three lookups and sets `expires_at` to the end of the accepted window.
- Rejected after a step that needed only the code: wait for the next window, fetch, fill once more. Many sites also refuse a code already used. Rejected twice: `failed`/`code_rejected`. If password and code were on the same page there is no retry, because it would send the password again and could lock the account.
- No code in the entry: `needs_code`/`none_in_vault`. A `never` rule for codes: `needs_code`/`forbidden_by_rule`; the code is not requested from the vault (KeePassXC sends it along with the password; it is dropped).

### 3.7 When something breaks

| During | Navigation | Tab closed | Extension worker or browser gone | Time over or `end` |
|---|---|---|---|---|
| finding, probing | probe again until 5 s are over | `no_tab` | `no_browser` | `no_form` / `cancelled` |
| waiting for the user or the vault | next `fill` meets no port: probe again, new `form` | `failed`/`page_closed` | `failed`/`browser_gone`; the question is withdrawn | question withdrawn |
| filled, not submitted | `pagehide` clears; `failed`/`page_closed` | values gone with the page; `page_closed` | port closes, `page.js` clears; `browser_gone` | clear; `ended` |
| submitted | normal: look at the new page | `page_closed` | as above | clear; `failed`/`timeout` |

The background keeps running sign-ins in memory only. If it is stopped they are lost on purpose; nothing about them is stored. The daemon reports `browser_gone` and the agent may call again.

An open native port keeps a Chromium service worker alive since [Chrome 105](https://developer.chrome.com/docs/extensions/develop/concepts/service-workers/lifecycle). For Firefox this is not documented, [bug 1770696](https://bugzilla.mozilla.org/show_bug.cgi?id=1770696) is related. In both browsers the background was still alive after 100 s without a message **[tried]**; the 20 s ping is a second safeguard. The extension connects when its script loads, on install, on browser start, and from a one-minute alarm if not connected.

### 3.8 What another tool could still see

Say this in the README, in these terms:

| While | Readable by | Shortened by |
|---|---|---|
| normal form: during one click | scripts already in the page: the site's own, another extension's, or a tool's planted earlier | clearing in the same turn |
| scripted form: until the site reacts, at most 5 s | the same, and any tool that reads the page at that moment. A screenshot shows dots for a password, but shows a code | clearing at the first sign of a result |
| after that | a tool that records requests sees the password in the request body; the page's scripts may keep a copy in memory | **nothing we can do**. Rules can say `never` for agents with such tools |

A site's own scripts are trusted with the password, as always. A page can call `submit()` itself with any target, or keep the `pagehide` event from us, and then the values go where it wants or stay in its cached copy; nothing here tries to stop that. Against changes of the form's target up to the last moment there are checks, because a planted script could make them.

We tell agents not to touch the page during the call. We cannot lock a tab against other extensions or a debugger. Reloading before filling would remove planted scripts, but breaks forms opened by a click and does not stop a tool that plants them on every load, so it is not done.

The provider's reply, one `fill` in the daemon, one message passing the host, one in the background and the page carry the secret. Yggdrasil does not deliberately persist it on disk or in extension storage. Go and JavaScript cannot promise to wipe memory. `vault.Secret` overwrites its bytes as a best effort.

Clearing the DOM cannot retract a submitted request or remove browser-managed copies, including session restore data. The private-tab policy checks where the extension can fill. It cannot verify what the browser retains or defend against software posing as a browser.

## 4. Password managers (R8)

```go
package vault

// Secret never prints itself: String, GoString and Format give "[secret]", MarshalJSON fails.
type Secret struct{ /* unexported */ }
func NewSecret(b []byte) Secret // takes ownership of b
func (s Secret) Reveal() []byte
func (s Secret) Wipe()

type Entry struct {
	ID       string   // stable, unique within the provider
	Name     string
	Username string
	URLs     []string // empty if the provider does not tell
}

type Field string // a custom field's name, or:
const (
	Password Field = "password"
	Username Field = "username"
	Code     Field = "code" // the current authenticator code, never the seed
)

type State string // "ready", "locked", "not_running", "not_paired", "error"

type Provider interface {
	Name() string
	State(ctx context.Context) State
	// Find lists the entries for a site, without secrets, best match group only.
	Find(ctx context.Context, s site.Site) ([]Entry, error)
	// Get reads one value now. s is the site it is for.
	Get(ctx context.Context, s site.Site, id string, f Field) (Secret, error)
}

// Optional abilities.
type Pairer interface{ Pair(ctx context.Context) error }
type Unlocker interface {
	Unlock(ctx context.Context, secret Secret) error
	HoldsKey() bool // keeps the daemon alive
}
type CodeStore interface {
	// StoreCode adds an otpauth:// address to an entry that has none.
	StoreCode(ctx context.Context, s site.Site, id string, otpauth Secret) error
}

var ErrNotRunning, ErrNotPaired, ErrLocked, ErrNoField, ErrRefused, ErrCodeExists error
```

The daemon asks all configured providers at once and joins the results; ids get the provider's name in front (`keepassxc:5f1c...`). A provider maps every failure to one of these errors.

**Matching** (KeePassXC does its own). `site.Match(entryURL, page)` is defined by `site-matching.json`: same host; page is a subdomain of the entry's host; same registrable domain. Only the best group is offered. A port in the entry must match. The registrable domain comes from the Public Suffix List, private part included, so `a.github.io` and `b.github.io` are different sites.

| | KeePassXC | 1Password (`op` 2.30+) **[untried]** | Bitwarden (`bw`) **[untried]** |
|---|---|---|---|
| Reached by | its browser protocol on its socket | child process | child process |
| Kept open by | KeePassXC itself | service account token in the daemon's memory | session key in the daemon's memory |
| Unattended | yes, while its database is open and it does not ask itself (section 0) | yes, after `ygg unlock 1password` once per daemon start | yes, after `ygg unlock bitwarden` once per daemon start |
| Code | `totp` in the login reply; **no extra permission**; Steam, 6 to 10 digits **[source]** | `op item get --otp`; read access to the vault is enough; Steam support not documented | `bw get totp`; **needs a [paid plan](https://bitwarden.com/help/authenticator-keys/)**, storing does not; Steam, 1 to 10 digits |
| Store a code | no: the protocol and `keepassxc-cli` cannot **[source]** | not used: editing by JSON [deletes a passkey](https://www.1password.dev/cli/item-edit/) in the item, and the other way puts the seed in the arguments | yes |

After a restart of the computer, 1Password and Bitwarden need one `ygg unlock`, as KeePassXC needs its password. Keeping the token on disk would avoid that at the cost of a master key in a file; we do not.

**Child processes.** No shell. No secret in arguments. Input through a pipe or the environment; the environment is `HOME`, `PATH`, `USER`, locale, temp and the vendor's config variables, plus what is listed below. On Windows `CREATE_NO_WINDOW`, and `bw` must be the `.exe`, not a `.cmd` wrapper. Their standard error is read and thrown away. Both tools talk to their own servers; our program does not (R10).

**KeePassXC.** Port `src/keepassxc.js`. Crypto is `nacl/box`; the reply's nonce is the request's plus one; replies are JSON objects without a separator; notices that nobody asked for are skipped; one connection per call.

- Socket **[source: `BrowserShared.cpp` 2.8.0]**: Linux `$XDG_RUNTIME_DIR/app/org.keepassxc.KeePassXC/org.keepassxc.KeePassXC.BrowserServer`, then the same name directly in `$XDG_RUNTIME_DIR`. macOS: that name in the user's temporary folder, as `getconf DARWIN_USER_TEMP_DIR` gives it. Windows: `\\.\pipe\org.keepassxc.KeePassXC.BrowserServer_<USERNAME>`.
- `Pair`: `change-public-keys`, `associate`; KeePassXC asks the user for a name. Id and key go to `keepassxc.json`. The user starts this, so its dialog is expected.
- `Find` and `Get`: `test-associate`, then `get-logins` with the page's origin and `triggerUnlock: "false"`. Both use the same call; `Find` drops the secrets. Custom fields are attributes named `KPH: <field>`. KeePassXC decides what matches.
- `get-logins` is the only lookup. Entries are never fetched by uuid or path and never listed, which avoids the crash of [#13865](https://github.com/keepassxreboot/keepassxc/issues/13865) and the need for "allow limited access to all entries". The cost: a key is found by its site, so its entry needs an address.
- Error 1 is locked, 8 and 10 not paired, 15 no entry, 6 refused.

**1Password.** `Unlock` takes a [service account token](https://www.1password.dev/service-accounts/use-with-1password-cli/). Environment: `OP_SERVICE_ACCOUNT_TOKEN`, `OP_BIOMETRIC_UNLOCK_ENABLED=false`; `OP_CONNECT_*` removed, since it would win.

- `--reveal` came with `op` 2.30; before, `Unlock` looks at `op --version` and answers `vault_too_old` for an older one.
- Check: `op vault list --format json`.
- Find, for each configured vault: `op item list --vault <vault> --categories "Login,API Credential" --format json`, matching `urls[].href`.
- Get: `op item get <id> --vault <vault> --format json --reveal`; password by `purpose: "PASSWORD"`, or by id `credential` in an API credential; custom fields by `label`. Code: `op item get <id> --vault <vault> --otp`.
- Using the desktop app instead is left out: it [asks the user again after 10 minutes](https://www.1password.dev/cli/app-integration-security/) in a dialog, against R11, ties the permission to a terminal the daemon does not have, and could not run unattended.

**Bitwarden.** The user runs `bw login` once. `Unlock` takes the master password and runs `bw unlock --raw --passwordenv YGG_BW_PASSWORD` with that variable set for this child only; the reply is the session key, passed on as `BW_SESSION`, never `--session`. All calls add `--nointeraction`.

- State: `bw status`. Find: `bw list items --url <origin>`, kept only if one address has the page's registrable domain. The output holds whole entries; only names and addresses are parsed out of it.
- Get: `bw get item <id>` (`login.password`, `fields[]`), code: `bw get totp <id> --raw`.
- Store a code: `bw get item <id>`; if `login.totp` is empty set it, encode as base64 and pipe to `bw edit item <id>`. Unknown JSON keys must survive the round trip. Steam codes are stored as `steam://<secret>`.
- `bw serve` is not used: it opens a network port. We never run `bw sync`; `ygg status` does not judge how old the copy is.

### Linux password window

Desktop answers and access changes use in-process calls to the daemon. They share the pending queue, expiry checks, rule validation and history with existing clients. No socket method accepts an answer on behalf of the window. Terminal-only mode disables desktop controls, including connection approvals. The desktop trusts local input, so an agent controlling the keyboard or mouse can click the same buttons as the user.

The user command `open` sends the empty `open_window` request. The daemon presents one native GTK 3 window on its desktop. There is no web origin or HTTP listener. The daemon owns the GTK thread and the file provider. Only a person at the window chooses a file or enters a password. The normal provider lookup includes the file only during a session that opted in. Every field read rechecks the site and entry. Closing the window or five idle minutes drops drafts, the view and undo. An explicit grant can keep the decrypted file available for the daemon until lock or for 12 hours. The daemon pins requests to that grant, cancels its context at revocation and checks again before handing off a fill. Lock now and daemon shutdown also drop the decrypted tree and clear the stored key bytes. Only the path and preferred duration go into window.json. Go and GTK can retain copies in process memory.

Linux amd64 and arm64 load the desktop's `libgtk-3.so.0` through purego on first open. This keeps GTK out of the binary and supports the existing cross-build. A trusted desktop, display, GTK installation and system loader are required. On NixOS give the binary a runpath to the GTK 3 library directory when packaging. The Go dependency checks limit purego to the window package. They cannot audit native desktop libraries or clipboard managers.

[gokeepasslib v3.7.2](https://github.com/tobischo/gokeepasslib/tree/v3.7.2) is MIT licensed. Its December 2026 release added Argon2id support after fixes for truncated input. The library handles the complete KDBX codec in Go, using tobischo/argon2 and x/crypto. New files use KDBX 4.1 and Argon2id with 64 MiB, three iterations and two lanes. The library skips unknown XML, so the reader checks element paths and attributes against the modeled document and rejects detected omissions. Arbitrary extensions may still have unsupported semantics. Direct editing is limited to password-only KDBX 4 files up to 128 MiB. The import path can also read KDBX 3.1.

The editor modifies a separate decoded snapshot and stages only ciphertext with owner-only permissions. It syncs the file and backups, checks for changes before replacement and uses Linux rename exchange to verify the displaced file too. A racing edit is retained alongside the new file and reported. Filesystems without atomic exchange cannot save edits. Undo restores the prior encrypted snapshot through the same save path.

## 5. Moving a code from a phone (R13)

`ygg add-code <site> [--account NAME] [--image FILE]`, run by the user in a terminal. It refuses unless input and output are both a terminal, and no MCP tool exists for it.

1. Without `--image` it asks, without echo, for the `otpauth://` link or the setup key. With it, it reads a QR code from a PNG or JPEG: a screenshot, or a photo of the phone's screen.
2. It accepts `otpauth://totp/`, `steam://`, a plain base32 key, and `otpauth-migration://`, which is what [Google Authenticator's "Transfer codes"](https://support.google.com/accounts/answer/1066447) shows. That last one holds several accounts: the user picks one, the rest is dropped. Counter-based codes are refused.
3. The daemon finds the entry (several: the user picks) and stores the code, or answers `manual_step`.
4. It says: keep the code on the phone until a sign-in has worked, and delete the picture.

| Provider | What happens |
|---|---|
| Bitwarden | stored for the user |
| KeePassXC | manual: the command shows the key on the terminal's second screen with the steps (entry > TOTP > Set up TOTP; digits, period or Steam if unusual) and wipes it when the user presses Enter |
| 1Password | manual, without our help: [its app scans the QR code from the screen](https://support.1password.com/one-time-passwords/). The command only says so |

Apps that export nothing (Authy, Microsoft Authenticator): the user sets up the authenticator again in the site's security settings and gives the new QR code to the password manager. The command's help says this.

QR reading uses `gozxing`. It read codes of 80 to 900 characters, skewed by 3 %; heavy noise defeated a small one **[tried, synthetic]**. Try the picture at full, half and quarter size, and fall back to the typed key.

## 6. Rules and questions (R5)

`rules.json`:

```json
{
  "version": 1,
  "default": "ask",
  "rules": [
    {
      "agent": "claude",
      "site": "github.com",
      "use": "sign_in",
      "action": "allow"
    },
    {
      "agent": "*",
      "site": "github.com",
      "use": "command",
      "action": "ask"
    },
    {
      "agent": "*",
      "site": "mybank.example",
      "use": "*",
      "action": "never"
    },
    {
      "agent": "*",
      "site": "mail.example.com",
      "use": "code",
      "action": "never"
    },
    {
      "agent": "codex",
      "site": "api.example.com",
      "use": "command",
      "program": "/usr/bin/curl",
      "action": "allow"
    }
  ]
}
```

- `agent`: a name or `*`. `site`: a host in lower case (punycode) that covers itself and its subdomains, or `*`. No address or port. A public suffix (`co.uk`, `netlify.app`) only with `never`: anybody can own a host below it, so `allow` or `ask` for it would let strangers in. `use`: `sign_in`, `command`, `code` or `*`. `action`: `allow`, `ask`, `never`. `program`: only with `use: "command"`, the full path of a program in its simplest form. `through`: only with `use: "sign_in"` or `"code"`, the name of a surface.
- **`allow` for commands must name the program.** Without that, a web page could talk an agent into running any program with the key. So `use: "command"` with `allow` and no `program`, and `use: "*"` with `allow`, make the file invalid, with a message that says what to add. `ask` and `never` may leave `program` out and then cover all programs.
- `use: "code"` may only be `never`. It keeps codes for that site to the user while passwords still work. `Decide` for `code` answers `never` if a `never` rule for `code` or `*` matches, else `allow`: the sign-in itself was already decided.
- `default` is `ask` or `never`; a missing file means `{"version":1,"default":"ask","rules":[]}`. So nothing is released before the user said so once.
- **Of all rules that match, the strictest wins: `never`, then `ask`, then `allow`.** Order and detail do not matter. No match: `default`, with the browser exception below. An `allow` for one agent works beside the default, but not beside an `ask` that also covers it.
- For commands, a `never` rule that matches any address of the entry also refuses, where the provider tells the addresses (KeePassXC does not). An address of which no host can be read, such as a pattern, counts as matching if the agent has any `never` rule for commands.
- Unknown fields or values make the file invalid. An invalid file refuses everything (`rules_invalid`); `ygg rules` shows the mistake.
- **An `allow` reaches through a surface only if it names it.** A surface is handed the password and the code itself, where in a browser our own extension takes them. So what the user allowed an agent in the browser does not count for `claude` through `agentsurf`: the first use of it on a site is a question, which shows both names, and *Always allow* writes a rule with `through`. *Never* does so, too. `ask` and `never` without `through` cover every way, so a `never` for an agent also holds when it comes through a surface.
- **`inline` never matches an `allow`.** It is true for every shell and interpreter and for programs whose work is to start others or run recipes (`env`, `xargs`, `find`, `make`, `npm`, `jq`, `busybox` and the like; the list is in `internal/program`), whatever their arguments are: also for `python3 script.py`, since the agent picks the file. A script that is itself the program, `./deploy.sh`, is not inline. The name counts, and the name of what a link leads to.
- The path in a rule is the one found in `PATH`, with links left as they are: `/snap/bin/gh` and all other snaps lead to the same file, and Homebrew's links lead to a new one after each update.
- **What naming a program does not do.** It is allowed with all arguments and in every folder: `curl` can send its key anywhere, `git` can start a shell, `gh auth token` prints the token (which is then taken out of the output, unless `gh` is made to change it). Anything that can write to the file, or to a folder above it, decides what the rule allows; that includes the agent itself for a program in the user's home folder or under Homebrew. `ygg rules` marks such programs, and the popup does not offer *Always allow* for them; a rule written by hand counts. Checking the file right before starting it would change nothing, because it can be replaced before that. A copy of a shell under another name is not recognised, but it is another path, which no rule allows yet. A `never` or `ask` for one program is easy to get around by a copy; without `program` it is not.
- The file is read anew for each decision, and all rules are checked again right before a secret is released, so a `never` set while a request runs still stops it.

`rules/decisions.json` and `rules/invalid.json` are the test cases.

**Asking.** The question appears in the extension: a number on its toolbar button (the tree with its door ajar, or grey with the door shut while there is no connection) and a system notification ("claude wants to sign in to github.com"). Neither takes focus. The notification needs an icon from the package; without one Chromium refuses it. A click on the button opens the popup. The notification only says so, and names `ygg approve`; a click on it opens nothing. Firefox has [no buttons in notifications](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/notifications/NotificationOptions), so the decision is always made in the popup: *Allow once*, *Always allow*, *Not now*, *Never*. A browser tool could open the popup's page in a tab and click there, or in a hidden page that belongs to no tab. So the background serves that page only if it is in no tab and the browser itself lists it as a popup (`runtime.getContexts`) **[tried in both]**. A tool that can debug the real popup is left to the check below. This works the same on every system and browser, needs no port and no desktop toolkit.

- The page shows agent, site, account and, for commands, the program's path, whether it runs what the agent gives it, whether other programs can replace it, and: "This program can read the key. Allow only if you trust the agent with it."
- *Always allow* and *Never* write a rule for this agent, the exact host and this use; *Always allow* for a command also names the program, *Never* covers all programs.
- A question for a command stays open for its 120 s whether a browser is connected or not. Unattended runs need `allow`.
- **`ygg approve`** shows the open questions one after the other at a terminal, with the same words as the popup, and takes the same four answers. It refuses without a terminal, and what was typed before a question showed does not count. If none is open it waits up to ten minutes for one.
- **An answer at a terminal counts only from a terminal window.** Many agents can give a command a terminal of its own and type into it. So the daemon goes up from the `ygg` at the other end of the socket: only shells may stand between it and a terminal emulator, a text console or `sshd`, and no known agent above. Otherwise it answers `not_by_hand`. tmux, screen and the terminals of editors are refused, since agents use them too. Linux only **[tried]**; elsewhere the test for a terminal in `ygg` itself has to do. Remote control of a terminal emulator, a tool that types, or a program with the name of a terminal still gets through.
- **A notification of the desktop** is shown by the daemon if no connected browser may answer: `notify-send`, on Linux **[tried]**. Its button opens the user's terminal with `ygg approve`. It holds the names of agent, surface and host, no more, and goes when the question does.
- If the surface that asked gives up before the user has answered, that is `no_answer` in the history, with the seconds the question was open, and not `browser_gone`.
- **A browser under remote control may not answer.** Somebody who can run scripts in the extension's own pages, through the DevTools protocol, Marionette or WebDriver, speaks on our connection as the extension itself; an agent with such a browser tool could approve its own requests, and the extension cannot tell. So the daemon looks from outside: from the process at the other end of the socket it goes up through the parents to the browser, and reads the arguments that one was started with. `--remote-debugging-...`, `--enable-automation`, `--headless`, `--marionette`, `--start-debugger-server` and their like, or `MOZ_MARIONETTE` and `MOZ_HEADLESS` in the environment on Linux, take away its right to answer and to change rules. So does a browser that cannot be found or read, or that is not one of those known by name; its user still has `ygg approve`. Signing in works in all of them.
- **What this does not see:** remote debugging that is switched on inside a running browser (`chrome://inspect`, Firefox's `devtools.debugger.remote-enabled`), another extension that has been given power over all pages by flags or policies, and a tool that moves the mouse and types on the user's screen. Nor does it stop a program that wants to get around it: with a shell, an agent can write `rules.json`, start `ygg approve` from a program it has named `xterm`, or start `ygg` from a program it has named `firefox`.
- How the browser is read: Linux `/proc` **[tried]** (Chromium rewrites its own command line there to one text without separators), macOS `sysctl` **[untried]**, Windows `NtQueryInformationProcess` **[untried]**. Where that fails, `ygg approve` is the way.
- At most 5 open questions for one agent and 20 in all; more are refused.

**Browser sign-ins.** The optional boolean `allow_browser_sign_ins` in `rules.json` defaults to false. When true, `DecideFor` treats an unmatched `sign_in` from a browser or key-confirmed AgentSurf with default `ask` as `allow`. A default of `never` cannot be relaxed this way. Explicit rules, address and tab checks, code restrictions, other surfaces and commands are unchanged. As with other allows, multiple matches return `ambiguous_account` until the caller selects a unique entry. History records the sign-in as `decision: "rule"`. A later step on a different host checks whether the initial permission still holds before relying on it.

`sign_ins` accepts `ask` or `allow` from the toolbar popup with permission to edit rules, or the user role with the same local terminal check as enabling the model. The user gets an empty result, the popup gets fresh rules. Agents and surfaces cannot send it. The existing file permissions and same-user limitations apply. Writes use the rules lock, atomic replacement and history (`use: "sign_ins"`, outcome `ask` or `allow`, via `browser` or `terminal`). Either choice stops the model. A successful model setup clears the saved allow, so stopping it returns to asking. Browser `rules.mode` reports `ask`, `allow` or `check`. User status exposes `rules.allow_browser_sign_ins` when true. The CLI also reads the file when the daemon is idle.

KeePassXC still makes its own decision. Remembering approval in its prompt applies to the selected entry for that site. Keep its global approval prompts on.

### 6.1 The automatic check

Off by default. `ygg auto check` (also `ygg auto on`) turns it on: it says what is sent and to whom, wants the word yes, and then the daemon tries it once with a made-up site. It is held in the daemon's memory only, and the daemon then does not end by itself; `ygg auto off`, `ygg stop` and a restart end it. **There is no file for it**, so nothing can be written that would turn it on, and other programs cannot write into the daemon. `on` is accepted only from a terminal window as above, and not over ssh; The legacy protocol can stop the model from any `ygg`. The CLI aliases `off` to `ask`, which changes the saved default and requires the local terminal. Turning it on or off is in the history.

It is asked only about a sign-in for which no rule was found and `default` is `ask`. In this order, each of these goes to the user without asking the model:

1. an `ask` rule that fits (a `never` has ended it before);
2. not exactly one entry fits;
3. a host that is no plain name: this computer, an address of digits, `xn--`, fewer than 2 or more than 5 parts, a part of more than 24 characters or with more than two dashes, more than 60 characters in all;
4. the user has not said yes to this agent, coming the same way (through the same surface, in a browser, or in one under remote control: `"controlled":true` in the history), within 90 days. A yes for one site is enough: for a surface it says that the user trusts that program like a browser, as the question puts it. So the model never sees a name of an agent or surface that the user has not approved;
5. the last answer for this agent on any host of the registrable domain was no, or a rule denied it, or the site refused the last sign-in, and the user has not said yes for this very host since. If the agent named one of several accounts, the user has to have said yes for that one before;
6. 10 automatic yeses in the last hour, or 3 for hosts and accounts new to this agent.

"Said yes" means `"answer":"yes"` in the history, which only an answer of the user writes. A yes of the model has `"decision":"model"` and never counts as one.

**What the model gets:** agent, surface, host, registrable domain, one of three fixed texts for the kind of browser, and four numbers from the history. No account, no entry name, no address beyond the host, no title or text of the page, no reason given by the agent; there is no field for one. The only text a stranger can choose is the host name, within the limits of 3.

**Why not what the user asked for:** it cannot be known. The agent's own account of it is what an injected instruction would change first, and the logs of agents are files that they write themselves and that hold web pages as well. So the check judges the site and the past, not the purpose, and the README says so.

**What it answers:** `kind`, `decision`, `reason`. The daemon holds it to the kind: for `money`, `government`, `security` and `unknown` a yes does not count; for `email`, `identity`, `health` and `infrastructure` only if the user has said yes for this agent, host and account before; `ordinary` counts. An answer in any other form, an error, or more than 15 s are no answer. After the answer the rules and the switch are read again.

**What a yes is worth:** this sign-in, on this host. It is continued after a pause like one the user has allowed, as long as the check is on and no `ask` rule fits. A form on another host of the site, or a password that has to be sent again, asks the user. It never writes a rule.

**The call** **[tried, Claude Code 2.1.356]**: `claude --print --model claude-haiku-5-5` with `--safe-mode`, `--setting-sources ""`, `--strict-mcp-config`, `--tools ""`, `--disable-slash-commands`, `--no-session-persistence`, `--no-chrome`, `--permission-prompts none`, a system prompt of our own and `--json-schema`; the facts go in on standard input. The start message of the program then lists no MCP server and no tool but the one that takes the answer, so the call cannot reach Yggdrasil. It gets the few variables of section 4, so no `ANTHROPIC_API_KEY` or other address, and a `PATH` of its own. `claude auth status` has to name a subscription. About 1,100 tokens and 2 s for each.

**Not covered:** keys for commands, which are always asked about. The daemon does not see the arguments, so there is nothing to judge, and a program that may have a key for good has *Always allow*.

**What it does not stop:** a wrong yes for an ordinary site that an injected instruction sent the agent to; a wrong judgement of an unknown site; another program that calls itself by the name of an approved agent; and whoever can write `history.jsonl` or `rules.json`, who does not need it.

**Changing rules.** In the popup's list of rules, or in the file by hand. `ygg rules` only prints and checks, so there is no command to change them that an agent could stumble on. To take back an *Always allow* without a browser, the user edits the file. The agent's tools have no such call, and the `agent` role cannot send one. An agent with a shell could still edit the file or pose as a browser; every change made through the daemon, and every change of the file it notices, goes into the history as `use: "rules"`.

## 7. History and redaction

**History (R6).** `history.jsonl`, written only by the daemon, one line per use, before the reply is sent. A sign-in also has a `started` line, written before its first secret is fetched; if it cannot be written, the use is refused with `internal`. So a use is on record even if the daemon is killed in the middle. A command gets its keys only after its line was written:

```
{"v":1,"time":"2026-01-01T00:00:00.000Z","agent":"claude","use":"sign_in","site":"github.com","browser":"firefox","vault":"keepassxc","entry":"GitHub","account":"mo@example.com","decision":"rule","outcome":"started"}
{"v":1,"time":"2026-01-01T00:00:00.000Z","agent":"claude","use":"sign_in","site":"github.com","browser":"firefox","vault":"keepassxc","entry":"GitHub","account":"mo@example.com","decision":"rule","outcome":"signed_in","code_used":true}
{"v":1,"time":"2026-01-01T00:01:00.000Z","agent":"codex","use":"sign_in","site":"mybank.example","browser":"chrome","decision":"rule","outcome":"denied_by_rule"}
{"v":1,"time":"2026-01-01T00:02:00.000Z","agent":"claude","use":"command","site":"api.example.com","vault":"keepassxc","entry":"Example API","account":"svc","decision":"asked","outcome":"released","program":"/usr/bin/curl","names":["API_TOKEN"]}
{"v":1,"time":"2026-01-01T00:03:00.000Z","use":"rules","outcome":"changed","via":"browser","rule":{"agent":"claude","site":"github.com","use":"sign_in","action":"allow"}}
{"v":1,"time":"2026-01-01T00:04:00.000Z","use":"add_code","site":"github.com","vault":"bitwarden","entry":"GitHub","outcome":"stored"}
{"v":1,"time":"2026-01-01T00:05:00.000Z","use":"rules","outcome":"changed","via":"browser","removed":true,"rule":{"agent":"claude","site":"github.com","use":"sign_in","action":"allow"}}
{"v":1,"time":"2026-01-01T00:06:00.000Z","use":"unlock","vault":"bitwarden","outcome":"unlocked"}
{"v":1,"time":"2026-01-01T00:07:00.000Z","agent":"claude","use":"sign_in","site":"forum.example.com","browser":"agentsurf","vault":"keepassxc","entry":"Forum","account":"mo","decision":"model","check":"Claude: a forum, easy to undo","outcome":"signed_in"}
{"v":1,"time":"2026-01-01T00:08:00.000Z","agent":"claude","use":"sign_in","site":"github.com","browser":"agentsurf","decision":"asked","waited":90,"outcome":"no_answer"}
{"v":1,"time":"2026-01-01T00:09:00.000Z","use":"auto","outcome":"on","via":"terminal"}
```

`decision` is `rule`, `asked` or `model` (the automatic check said yes). With `asked`, `answer` is the user's `yes` or `no`; if none came, `waited` is how many seconds the question was open. `check` is what the automatic check said. `outcome` is a result status with `reason` where there is one, an error code, or `started`, `released` for a command, `changed` (with `removed` for a deleted rule), `stored`, `paired`, `unlocked`. For commands `program`, `inline` and the variable names are kept, not the arguments. A refusal is recorded too.

At 5 MB the file becomes `history.old.jsonl`, replacing the previous one, so about 25,000 uses are kept and nothing grows without end. `ygg history` prints, `ygg history --clear` deletes both.

**Redaction (R7)** is needed only for command output: sign-in replies contain no page text at all. Port `src/redact.js` with its list of encodings, checked by `redaction.json`. What changes in Go:

- Work on bytes; make text valid UTF-8 only afterwards.
- Text forms are not listed but matched character by character: each character of the secret may stand as itself, percent-encoded, escaped with backslashes (JSON, shell, Python, JavaScript, once or nested), as an HTML entity, or in a shell's quote splice (`'\''`). So every choice of which characters an encoder leaves alone is covered. Hex, base64 (at three offsets, both alphabets) and base32 (at five) may be broken over lines, with or without padding. The secret written backwards is found, too.
- White space around the secret is not part of it, since programs trim it. White space inside also matches when collapsed to one space. Of a secret with several lines, each line of 8 bytes or more is a secret of its own; line ends may be LF, CRLF or a space, and lines may be indented.
- **Streaming.** `redact.NewWriter` holds back only an end that could be the beginning of a secret in one of these forms, until more arrives or `Close`. So a prompt appears at once. Secrets that overlap in the output become one mark.
- The output limit (200,000 bytes per stream for MCP) applies after redaction; the rest is read and dropped so that the command does not block.
- A secret under 4 bytes without the white space around it refuses the command instead of passing through silently.
- User names are not redacted.

Not caught: a secret that is cut into pieces, compressed or encrypted, a line under 8 bytes shown alone, and encodings not named here.

**Running** (in the `ygg mcp` or `ygg run` process): no shell, its own process group (a job object on Windows), the caller's environment plus the secrets, killed as a group on timeout or cancel. On a terminal the command gets the foreground, and Ctrl-Z and `fg` work as for any command.

## 8. Install and remove

`ygg install [--local] [--browser LIST] [--agent LIST] [--dry-run]` works for the current user, without administrator rights. Defaults: browsers whose profile folder exists, agents whose program is in `PATH`. On Linux it installs a desktop launcher and its icon, in the `hicolor` theme under the user's data folder. The release script uses `--local --browser none --agent none` to copy the executable into `~/.local/bin` and record its checksum for upgrades and removal. For ordinary tabs it writes host manifests and registers with the agents. AgentSurf can call the program directly without registration. It refuses to run from a temporary folder, because the manifests hold the program's absolute path.

Everything it creates is listed in `install.json`, with the settings folder of each agent (`CLAUDE_CONFIG_DIR`, `CODEX_HOME`). `ygg uninstall` removes what is listed, and only if the content is still ours. What is not listed but is exactly what this `ygg` would write is treated as listed, in case the list was lost; anything else of our name is named and left alone. The daemon is stopped after that, before anything is purged; `--purge` also deletes config, rules, history and pairing. The user removes the extension in the browser, and in KeePassXC the connection (Database Settings > Browser Integration); the command says so.

**Host manifest**, name `yggdrasil_host`:

```json
{"name":"yggdrasil_host","description":"Yggdrasil","path":"/home/me/bin/ygg","type":"stdio","allowed_origins":["chrome-extension://migkhmnfcekklbgbjejiagpjiafcpdbh/"]}
```

Firefox has `"allowed_extensions":["agent-sign-in@yggdrasil"]` instead of `allowed_origins`.

| Browser | Linux: `~/` | macOS: `~/Library/Application Support/` | Windows: `HKCU\Software\` |
|---|---|---|---|
| Firefox | `.mozilla/native-messaging-hosts/` | `Mozilla/NativeMessagingHosts/` | `Mozilla\NativeMessagingHosts\` |
| Chrome | `.config/google-chrome/NativeMessagingHosts/` | `Google/Chrome/NativeMessagingHosts/` | `Google\Chrome\NativeMessagingHosts\` |
| Chromium | `.config/chromium/NativeMessagingHosts/` | `Chromium/NativeMessagingHosts/` | `Chromium\NativeMessagingHosts\` |
| Edge | `.config/microsoft-edge/NativeMessagingHosts/` | `Microsoft Edge/NativeMessagingHosts/` | `Microsoft\Edge\NativeMessagingHosts\` |
| Brave | `.config/BraveSoftware/Brave-Browser/NativeMessagingHosts/` | the same under `BraveSoftware/Brave-Browser/`, and Chrome's folder | Chrome's key |

The file is `yggdrasil_host.json`. On Windows it lives in the state folder, one for Firefox (`firefox\yggdrasil_host.json`) and one for Chromium browsers (`chromium\yggdrasil_host.json`), and the key `...\yggdrasil_host` has its path as default value. Sources: [Chrome](https://developer.chrome.com/docs/extensions/develop/concepts/native-messaging), [Firefox](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/Native_manifests), [Edge](https://learn.microsoft.com/en-us/microsoft-edge/extensions/developer-guide/native-messaging); Brave from [its source](https://github.com/brave/brave-core/blob/master/app/brave_main_delegate.cc) and KeePassXC's installer.

- Firefox 147 moved new profiles to `~/.config/mozilla`, but still [reads host manifests from `~/.mozilla`](https://bugzilla.mozilla.org/show_bug.cgi?id=2005167); 162 does too **[tried]**.
- With `--user-data-dir`, Chromium looks in `<that folder>/NativeMessagingHosts` **[tried]**. Tests use this.
- Snap and Flatpak browsers run hosts under other rules and are not supported in the first version. Install detects and names them.

**Extension ids.** Firefox: `agent-sign-in@yggdrasil`, from `browser_specific_settings.gecko.id`. Chromium computes the id from the public key in the manifest's [`key`](https://developer.chrome.com/docs/extensions/reference/manifest/key): the first 16 bytes of SHA-256 over the DER key, each hex digit 0 to f written as a to p. The key in `extension-ids.json` gives `migkhmnfcekklbgbjejiagpjiafcpdbh` **[tried]**. Its private half was thrown away; unpacked loading does not need it. The Chrome and Edge stores assign their own ids; add those to `extension-ids.json` when they exist, and remove `key` from the store package if the store asks for it. `ygg` embeds that file.

**Agents.**

| | Register | Remove |
|---|---|---|
| Claude Code | `claude mcp add --scope user yggdrasil -- <ygg> mcp --agent claude` | `claude mcp remove --scope user yggdrasil` |
| Codex | `codex mcp add yggdrasil -- <ygg> mcp --agent codex`, then insert `tool_timeout_sec = 300` below the line `[mcp_servers.yggdrasil]` in `$CODEX_HOME/config.toml` **[tried in an empty Codex home]** | `codex mcp remove yggdrasil` |

Both entries also carry `YGG_HOME`, `XDG_CONFIG_HOME`, `XDG_STATE_HOME` and `XDG_RUNTIME_DIR` as `--env`, where they are set during the installation: Codex starts its servers with a few variables only, and `ygg` would otherwise look for the rules elsewhere. If Codex keeps its servers in an inline table, the time limit is left to the user, with a message. If a server of that name exists and is not ours, install stops there and says so. Other agents: `ygg install` prints the command line to enter.

**How the extension reaches users.** Release Firefox accepts only packages signed by Mozilla; Chrome installs from the store, or unpacked in developer mode. Uploading is the user's decision and not part of any command.

## 9. Extension manifests

Shared part:

```json
{"manifest_version":3,"name":"Yggdrasil","version":"0.2.0",
 "permissions":["nativeMessaging","scripting","alarms","notifications"],
 "host_permissions":["https://*/*","http://localhost/*","http://127.0.0.1/*","http://[::1]/*"],
 "icons":{"16":"icon16.png","32":"icon32.png","48":"icon48.png","128":"icon128.png"},
 "action":{"default_popup":"popup.html","default_icon":{"16":"off16.png","32":"off32.png","48":"off48.png"}},
 "content_security_policy":{"extension_pages":"default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'"}}
```

| Firefox adds | Chromium adds |
|---|---|
| `"background":{"scripts":["background.js"],"type":"module"}` | `"background":{"service_worker":"background.js","type":"module"}` |
| `"browser_specific_settings":{"gecko":{"id":"agent-sign-in@yggdrasil","strict_min_version":"140.0","data_collection_permissions":{"required":["none"]}}}` | `"key":"..."`, `"minimum_chrome_version":"116"` |

[`data_collection_permissions`](https://extensionworkshop.com/documentation/develop/firefox-builtin-data-consent/) works from Firefox 140. These manifests load in both browsers, with all host permissions granted **[tried]**. Users can [take host permissions away](https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/manifest.json/host_permissions) at any time, so `find_tabs` checks and reports `access: false`, and the popup offers to ask again. No `update_url`, no `web_accessible_resources`, no `externally_connectable`, no `storage`.

## 10. No data, no network (R10)

With one exception that the user turns on: the automatic check starts the user's `claude`, which talks to Anthropic (section 6.1), as `op` and `bw` talk to their makers. Our own program opens no connection for it either.

Enforced by tests that fail the build:

1. **Imports** (`internal/policy`, plain `go test`): `go list -deps ./cmd/ygg` for linux, darwin and windows must not contain `net/http`, `crypto/tls`, `net/smtp`, `net/rpc`, `net/textproto`, `log/syslog`, `expvar`, `plugin`, nor any package outside the standard library that is not listed there by its own path. A list of modules would not do: `golang.org/x/crypto/ssh` is in one we use. Nothing but `internal/ipc`, `go-winio` and `x/sys/windows` may import `net`.
2. **Use of dangerous packages** (same test, reading the source): of `net`, `syscall`, `x/sys/unix`, `x/sys/windows`, `go-winio` and `os/exec` only listed names may be used, so no `Socket`, `LoadLibrary` or `DnsQuery`. Only `internal/ipc` may import `net` and `go-winio`; `os/exec` only `internal/run`, `internal/vault/child`, `internal/client`, `internal/install` and `internal/notify`. Each call that starts a program or opens a pipe is listed word for word with its file. `unsafe` only in the one file that reads a command line on Windows (`internal/remote`). No `//go:linkname`, C or assembly, and no text that Windows reads as the address of another computer. This finds mistakes and careless changes; it cannot stop an author who is out to get around it.
3. **At run time**, Linux: the end-to-end tests run every `ygg` process, from the first command on, under `strace -f -e trace=network` and fail on any `socket(` whose family is not `AF_UNIX`. A Go program using only unix sockets makes no other call **[tried]**. Network namespaces are not used: unprivileged ones are blocked on current Ubuntu **[tried]**.
4. **Extension source scan**: no `fetch`, `XMLHttpRequest`, `WebSocket`, `EventSource`, `WebTransport`, `RTCPeerConnection`, `sendBeacon`, `importScripts`, `eval`, `new Function`, `innerHTML`, dynamic `import(`, `storage.sync`, or address starting with `http` outside the manifests' host permissions. The built manifests are compared with section 9 word for word.
5. **Extension at run time**: the Chromium test enables CDP `Network` on the service worker and the popup and expects no request except the extension's own files. The content security policy blocks requests from extension pages and the background **[tried in both]**; it does not cover `page.js`, which is why the scan exists.

On macOS and Windows only 1, 2 and 4 run.

**Dependencies.** Pinned in `go.mod` and `go.sum`:

| Module | For | Why not without |
|---|---|---|
| `golang.org/x/crypto` | `nacl/box` for KeePassXC | not in the standard library; not to be written by hand |
| `golang.org/x/sys` | peer checks, detaching, registry, job objects | system calls the standard library lacks |
| `golang.org/x/term` | input without echo | small, by the Go team |
| `github.com/Microsoft/go-winio` | named pipes, Windows only | the standard library cannot serve them |
| `github.com/makiuchi-d/gozxing` | reading QR codes | most phone apps export nothing else; brings `x/text` and `x/xerrors` |

Exact versions are committed. With these modules, `go list -deps` shows only `net` and `net/netip` of the network packages, on all three systems **[tried]**. `golang.org/x/net/publicsuffix` looks like the obvious choice for R4, but it imports `net/http` **[tried]**. Instead `internal/site` embeds `public_suffix_list.dat` from [publicsuffix.org](https://publicsuffix.org/list/) (MPL 2.0, keep its header) with a matcher of about 50 lines. It ages with the release; that is the price of never fetching it. The extension has no dependency. Tests need Node 22 or newer, which does not ship.

## 11. Building it

### 11.1 Files

```
go.mod go.sum                         already complete; nobody edits them, no `go mod tidy` before the merge
testdata/protocol/                    the contract, read-only for everyone
internal/proto internal/ipc           A   messages; socket and framing
internal/client                       A   connect, start the daemon, typed calls
internal/daemon internal/paths        A
internal/site internal/rules          A   (site holds public_suffix_list.dat)
internal/history internal/redact      A
internal/run internal/program         A
internal/harden internal/remote       A   (remote finds the browser behind a connection)
internal/vault                        A   (vault/keepassxc, vault/onepassword, vault/bitwarden)
extension/                            B   src/ manifests/ build.mjs test/
cmd/ygg                               C
internal/cli internal/mcpserver       C
internal/nativehost internal/install  C
internal/otpimport internal/policy    C
test/e2e packaging/ Makefile          C
```

The prototype in `src/`, `bin/`, `test/` and `spike/` stays untouched. No file belongs to two packages. Fixtures are changed only by agreement of all three, together with this document.

### 11.2 What A exports and C uses

```go
package proto // structs for every message, field names as in testdata/protocol
type SignIn struct { URL string; TabID *int; Choice, Account string }
type SignInResult struct { Status, Reason, Message, Site, Account, Browser string; TabID int }
type SecretRef struct { URL, Account, Field string }
type SecretsRequest struct { Program string; Inline bool; Secrets map[string]SecretRef }
type AddCode struct { URL, Account string; OTPAuth vault.Secret }
type Status struct { Version string; PID int; Browsers []Browser; Providers []ProviderState; Rules RulesState }
type Error struct { Code, Message, Vault, Name string; AfterSubmit bool; Tabs []Tab; Accounts []Account } // implements error
const Protocol = 1; const MaxMessage = 1 << 20

package client
type Options struct { Role, Agent, Version string; NoStart bool } // NoStart: no daemon is daemon_unavailable
func Dial(ctx context.Context, o Options) (*Client, error) // starts the daemon if needed and allowed, sends hello
func (c *Client) SignIn(ctx context.Context, r proto.SignIn) (proto.SignInResult, error)
func (c *Client) Secrets(ctx context.Context, r proto.SecretsRequest) (map[string]vault.Secret, error)
func (c *Client) Status(ctx context.Context) (proto.Status, error)
func (c *Client) Pair(ctx context.Context, provider string) error
func (c *Client) Unlock(ctx context.Context, provider string, secret vault.Secret) error
func (c *Client) AddCode(ctx context.Context, r proto.AddCode) error
func (c *Client) Stop(ctx context.Context) error
func (c *Client) Close() error
// DialRaw is for the native host: connected, daemon started, no hello sent.
func DialRaw(ctx context.Context) (io.ReadWriteCloser, error)

package ipc // only this package imports net
var ErrInUse error                    // another daemon holds the lock
func Listen() (net.Listener, error)   // takes daemon.lock, removes a stale socket, checks peers; for the daemon and for fakes of it
func Dial() (net.Conn, error)         // connects to a running daemon after checking it is ours
func ReadLine(r *bufio.Reader) ([]byte, error) // one message without its line end; proto.ErrMalformed if longer than proto.MaxMessage
func WriteLine(w io.Writer, line []byte) error // one write

package daemon
func Run(ctx context.Context, version string) error

package run
type Spec struct { Program string; Argv []string; /* Program from program.Resolve */ Dir string; Stdin io.Reader; Secrets map[string]vault.Secret; Timeout time.Duration }
type Result struct { ExitCode int; TimedOut bool }
func Run(ctx context.Context, s Spec, stdout, stderr io.Writer) (Result, error) // output already redacted

package redact
func NewWriter(dst io.Writer, secrets ...vault.Secret) io.WriteCloser

package rules
func Load(path string) (*Set, error) // validates; the error names the line or rule
func (s *Set) Decide(agent, use, host string) Action // for a command, of a program nobody named
func (s *Set) DecideCommand(agent, host string, p Program) Action // Program: Path, Inline
func (s *Set) JSON() []byte

package history
func Read(yield func(line []byte) bool) error // oldest first
func Clear() error

package paths
func Config() string; func State() string; func Rules() string
```

Every method returns `*proto.Error` for an `error` message. Cancelling `ctx` sends `cancel`. `proto` structs carry JSON tags with the names in the fixtures; `vault.Secret` fields are written by hand-coded marshalling inside `proto`, the only place that may reveal one to JSON.

### 11.3 Order

1. **A0**, first and alone: `proto`, and all signatures above with bodies that return an `internal` error, compiling on all three systems. C starts from this commit. B needs nothing and starts at once.
2. A, B and C work in parallel. C tests against a fake daemon that replays `conversations/` and `messages/`; B against a fake native host; A against fake browsers and fake `op` and `bw`.
3. A and C together: `ygg status`, `ygg run` with KeePassXC.
4. B joins: `sign_in` in Chromium, then Firefox.
5. Install, packages, policy tests, README.

### 11.4 Work packages

**A, Go core.** Acceptance: `go vet ./... && go test -race ./...` on Linux, and `CGO_ENABLED=0 go vet ./...` with `GOOS=darwin` and `GOOS=windows`.

- Every file in `messages/` decodes strictly, encodes to equal JSON and is accepted or refused according to its role.
- Every file in `conversations/` runs against the daemon with a fake vault and a fake clock. Section 3.2 is covered check by check, and 3.6 with a code fetched 4 s before the window ends.
- All cases of `rules/`, `site-matching.json`, `redaction.json`. The history matches `history.jsonl` in form.
- The KeePassXC client passes against a fake server that speaks the real encryption, including a notice in between, a reply in pieces, a locked database and a wrong nonce.
- `op` and `bw`: fakes check the arguments, the environment and that no argument holds a secret, and answer with `vault/`. The test names contain `NotTriedForReal`.
- Two daemons started at once: one survives. A socket of another user is refused (tested with a stubbed peer check). `never` never reaches the vault.
- No secret in any reply but `result-secrets`, in no file and no error text: a test searches everything written, in all forms of `redact`.

**B, extension.** Acceptance: `node extension/build.mjs && node --test extension/test/`, no packages to install. The build writes `extension/dist/firefox/` and `extension/dist/chromium/`.

- Pure parts (address groups, word lists, field choice) as unit tests.
- In the Playwright Chromium (`--headless=new --load-extension`) and in Firefox (temporary add-on through Marionette, as `spike/hold/test.py` does), with a fake native host that plays the daemon's side of `conversations/`: normal form; scripted form; user name, password and code on three pages; code on the same page; six and eight boxes; Steam code; stale code; code rejected once; text message, e-mail, push and security key; wrong password; captcha; sign-up form; frame of another site; form sent to another site; target changed by a script between fill and submit; closed shadow root; disabled button.
- After each: the server received the exact values, fields read empty, Back shows no value.
- Tab closed, navigation, `end`, host killed, at each state of 3.7: `done` or a cleared page. Tabs are never activated and windows never opened (listen to `tabs.onActivated`, `windows.onFocusChanged`).
- The popup shows a question and rules and sends every kind of `answer`.
- The scan of section 10.4.

**C, edges.** Acceptance: `make check` (vet, unit, policy, both extension builds, all Go targets) and `make e2e` on Linux with Xvfb.

- `mcp.json` line by line against `ygg mcp` with a fake daemon; two calls in parallel; cancel; end of input.
- Native host: 1 MiB both ways, larger refused, both argument forms, exit when either side closes.
- Install into a throwaway home for every browser and system (paths and registry behind an interface, so Linux tests all three); uninstall leaves the folder tree as it was; a second install changes nothing; a foreign file is kept. `claude` and `codex` are fakes that record their arguments, plus the real `codex` with its own `CODEX_HOME`.
- `add-code`: every accepted form, a migration QR code with several accounts, refusal without a terminal.
- `packaging/`: `ygg` for linux, darwin and windows on amd64 and arm64, the two extension packages, `SHA256SUMS`. Two builds give the same bytes (`-trimpath`, fixed times). No signing, no upload.

End to end, off-screen, own HOME, `XDG_RUNTIME_DIR`, D-Bus and Xvfb, processes stopped by saved PID, all under `nice -n 19`; reuse `test/e2e.js` for KeePassXC and its pairing dialog: real `ygg`, real KeePassXC with a made-up database, both browsers at once. Sign in with a code in each; a tab open in both browsers is `ambiguous_tab`; a question answered in the popup; `never`; a locked database; a command whose output repeats the key; focus and typing in another window undisturbed (the prototype's test). Then search every reply, file and strace record for the secrets, and check section 10.3.

Command line: `ygg install | uninstall [--purge] | doctor [--json] | status [--json] | pair | unlock <provider> | add-code <site> [--account NAME] [--image FILE] | check-code <site> [--account NAME] | run [--agent N] NAME=<site>[#field] ... -- command | approve | auto [ask|check|allow] | rules | history [--clear] | stop | version`. `ygg run` streams output and returns the command's exit code; 125 if it was refused.

Not tried against the real thing until someone does: `op`, `bw`, macOS, Windows, Edge, Brave, branded Chrome. The README lists them so.

## 12. Threat model

**Defended**

- An agent, its history and its logs do not receive a password, key, code or seed in the normal course, nor through errors, page reads after the call, or command output in the usual encodings.
- A look-alike site, a wrong address given by the agent, another site's frame or a form that sends elsewhere gets nothing.
- An agent acting on instructions in a web page can use only what the rules allow, and every use is recorded.
- An agent whose browser tool started the browser, with the DevTools protocol, Marionette or WebDriver, cannot answer its own questions or change rules through that browser.
- Other users of the computer cannot connect. Nothing listens on the network.
- A sign-in cut short at any point leaves no password in the page.
- On Linux, other programs of the user cannot attach to a `ygg` process or read its memory or environment through `/proc`, and it leaves no core dump (`PR_SET_DUMPABLE`, `RLIMIT_CORE`). This only takes away the easiest way: such a program can still replace `ygg` or ask as above. Root can do everything. On macOS debuggers are refused and core dumps are off **[untried]**. On Windows nothing is done: a process cannot keep the user's own programs out.

**Not defended**

- A program running as the user that means harm. It can read the pairing file, use the socket, name itself `claude`, change the rules, or ask KeePassXC itself. Posing as a browser it is handed the password and the current code of every site with an `allow`.
- A command that was given a key: on Linux its environment, with the key, can be read by all programs of the user in `/proc` for as long as it runs.
- An agent that answers for the user in a way we do not see: a debugger switched on in a running browser, control of the mouse and keyboard, or a shell in which it writes the rules or starts `ygg approve` from a program named like a terminal.
- The three ways of section 0: an agent allowed to run commands with a key has the key; a tool that plants scripts in the page or records its traffic can get a password.
- **A surface the user has allowed.** It receives passwords and codes for the sites it says it is showing, and nobody checks that it does: trust it like a browser. Its name and that of its agent are what it says, like all names here, so a rule for `claude` through `agentsurf` reads "whoever says so".
- The site itself, and scripts it loads: they receive the password as always.
- What an agent does once signed in. That is the task of later parts of Yggdrasil.
- **A password and its authenticator code in the same vault are no longer two separate factors.** Codes then still protect against a password that leaked from the site or was guessed or phished, but whoever opens the vault has both. For accounts where that matters, keep the code on the phone, or add a rule `{"agent":"*","site":"...","use":"code","action":"never"}`: the password is filled and the user enters the code. The rule binds our program only; to separate the factors for real, the code must not be in the vault. `ygg add-code` prints this before it stores anything.
- Screenshots of a code field in the moment before it is cleared; a code is worthless after about 30 s and usually after one use.
- An outdated Public Suffix List in an old release.

## Host readiness

A desktop client, coding tool or browser controller needs to tell the owner what to do next. Giving every client its own vault integration would duplicate policy, expose account inventories and make future upgrades difficult. The existing local daemon remains the single authority for policy. The host asks the installed CLI for an observation, the browser owns tab selection and the provider owns vault access. An owner approval still goes through the existing trusted UI.

### Contract

### Offline diagnosis

Use `ygg doctor --json` when a user opens setup or requests a diagnosis. It reads the installation record and validates local files with the same parsers that the daemon uses. It never contacts the daemon, a browser, a password manager or a network service. It does not write repairs.

A successfully generated report exits zero even when there are issues. For example, `{"schema":1,"issues":["install_changed","invalid_rules"]}` means the local installation needs review and rules were rejected. Consume codes only. Never display raw parser errors, stderr or local paths in a shared UI.

| Code | What the host should show |
| --- | --- |
| `install_missing` | No registration found. Check whether this was a manual installation. |
| `install_unknown` | The installation record could not be read. Review its format and permissions locally. |
| `install_changed` | A recorded file changed or the program moved. Review the installation preview. |
| `config_invalid` | The configuration file cannot be read or parsed. Correct it locally. |
| `providers_empty` | The configuration selects no password manager. |
| `invalid_rules` | Rules are unreadable or invalid. Review them locally. |

An empty list only confirms file consistency. A timeout, unknown code, unsupported schema, nonzero exit or malformed output means the check is inconclusive. Live connections, policy decisions and owner approvals remain separate.

### Live connections

Run `ygg status --json` as the local user. Parse one object on successful exit. Treat a timeout, malformed reply, nonzero exit or unknown schema as unknown readiness. Never reuse a previous green result in those cases. Do not forward stderr to a shared dashboard. The command makes one bounded query without starting a daemon or unlocking a vault.

    {"schema":1,"state":"blocked","blockers":["vault_locked"],"private_only":true,"browser_can_answer":false}

- `idle` means the daemon is asleep. Offer normal local startup when the owner starts a task.
- `blocked` reports all independent setup gaps. `daemon_version` calls for a restart after an upgrade. `invalid_rules` requires a local policy check. `browser_missing` and `extension_version` call for opening a compatible browser or updating its extension. `vault_locked`, `vault_unpaired` and `vault_unavailable` direct the owner to unlock, pair or check the vault locally.
- `ready` means a matching browser and at least one usable provider are connected with valid rules. This says nothing about the current tab, a particular account, permission to act or the success of a future request.
- `private_only` tells the host to explain private browsing before starting. It does not prove there is an eligible tab. `browser_can_answer` means at least one compatible browser may answer. It grants no authority to the calling client.

### Integration review

The highest-risk boundary is shared user authority, described in section 0. A process with the same OS privileges cannot be made a separate trusted principal by adding a client name. Keep account selection, private-window enforcement and final approval checks inside the existing trusted components. The public result is an explicit list of fields. It cannot carry arbitrary provider messages, tab titles, paths or vault identifiers. Do not stream internal daemon status into agent logs.

For a multi-machine installation query each signed-in device locally. Cache no authentication material in the host. Display unavailable when a device disconnects. A future remote integration needs device-bound authorization, a way to revoke it and an independent owner approval surface before it can request actions. Version this read-only contract separately from those operations. Test mixed browser versions, stale policies and disconnected providers before enabling an adapter.

### Returning to an AgentSurf session

A connected AgentSurf receives a private profile directory and rule revision
in the sign-in result. Before reopening a saved session it sends
`surface_access` with the original origin, installation key and revision.
The daemon checks the connection, agent label, site and current rules again.
The revision covers the defaults and relevant rules for the agent and login hosts.
Only a password-file sign-in is bound to that specific file grant. A one-time approval covers that session only.

This separates cooperative clients. The label is self-reported and processes
running as the owner can read the files. Strong isolation would require a
trusted launcher, separate OS identities and authenticated private channels
to a broker that keeps the browser, policy and files outside the agent.
