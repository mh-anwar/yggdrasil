# Requirements

Yggdrasil lets AI agents sign in to websites and use API keys from the user's own password manager, without the agent ever receiving the secret.

## Must

1. **The agent never gets a secret.** Not in a tool result, error, log, page read, screenshot or command output. An agent asks "sign in on this tab" and hears `signed_in`, `needs_code`, `failed` and the like.
2. **Fill, submit, clear.** Our own extension fills the form, submits it, and hands control back only when the values are gone from the page, clearing them itself if the sign-in fails. State plainly what another tool could still read during that moment.
3. **Works beside any browser tool.** The extension only signs in; it does not drive the browser. It must find the right tab without depending on one tool: by tab id where it exists, otherwise by URL, and refuse if ambiguous.
4. **Right site only.** The address comes from the browser, never from the agent. Match on origin and registrable domain (Public Suffix List). HTTPS only, except localhost. Never fill across origins or into frames of another site.
5. **Rules set once by the user:** per agent and per site: `allow`, `ask`, `never`. `never` always wins. Only the user can change them, never through the agent interface. Unattended runs work wherever the rule is `allow`. An unanswered `ask` is a refusal.
6. **Readable history** of each use: when, which agent, which site, which entry, the outcome. Local only, no secrets.
7. **API keys for commands:** run a command with secrets in its environment and clean its output.
8. **Any password manager** through one small provider interface. KeePassXC first, over its browser protocol, no modification of it. Then 1Password (`op`) and Bitwarden (`bw`).
9. **Firefox and Chromium browsers** (Chrome, Edge, Brave) from one extension codebase; Linux, macOS, Windows from one program.
10. **No data collection at all.** No telemetry, analytics, crash reports, update pings, remote config, remote fonts or accounts. The program opens no internet connection of its own and no listening network port. The extension makes no network request. A test enforces this, not a promise. Extension manifests declare that no data is collected. One exception, off until the user turns it on and told to them there: the automatic check (14) has the user's own Claude Code send the names of agent and site to Anthropic.
11. **Never take the user's focus.** No window, tab switch or dialog, except an `ask` the user configured.
12. **Few dependencies,** each one justified and pinned.
13. **Authenticator codes are first class.** Codes set up in the password manager are filled as part of the sign-in, on the same page or a later step, in one field or split boxes, and never sent when about to expire. The agent never gets the code or its seed. A user whose codes live in a phone app needs a simple way to move a site's code into their password manager. Codes sent by text or email, push approvals and hardware keys end in `needs_user`, clearly named, without losing the half-finished sign-in.
14. **Automatic check, optional.** Where the user has no rule, a small model may allow one ordinary sign-in without a question. Only the user can turn it on. It sees no secret and no text of an agent or a page except the host name, it can never make a rule, and every doubt or failure means that the user is asked. Every such yes is in the history, with its reason.

## Known facts

- KeePassXC 2.8.0 crashes when an entry without a URL is fetched by uuid or path (keepassxreboot/keepassxc#13865). Check the URL first, never use by-path.
- KeePassXC returns only custom attributes named `KPH: ...`, and listing all entries is off by default.
- Release Firefox keeps only Mozilla-signed extensions. A native messaging host is started by the browser and dies with it; several browsers can be open at once.
- A program running as the same user can always get around this. Say so; do not claim otherwise.
- `src/`, `bin/` and `test/` hold a working Node prototype. Its KeePassXC client, redactor, form finder and off-screen test harness are worth reusing.

## Rules for working in this repository

- Never touch the user's running Firefox, KeePassXC, i3, profile or display `:0`. GUI tests run on their own Xvfb with a throwaway HOME, XDG_RUNTIME_DIR and D-Bus session. Stop processes by saved PID only.
- Run heavy work with `nice -n 19`.
- Never read `~/.config/keepassxc`, any `.env*` file, or a real vault. Test secrets are made up.
- Do not push, publish, upload, install on the real system or change files outside this repository.
- Text in commits and docs describes the software only.
