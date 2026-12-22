# The prototype: agent-keys

An earlier program in `src/`, `bin/` and `test/`, written in JavaScript for Linux, Firefox and KeePassXC. Yggdrasil does not use it. Its parts were the model for some of the Go code.

AI agents use your real, signed-in Firefox in the background, and log in with KeePassXC without ever seeing a password.

    agent ── my_firefox (Vulpine's MCP server) ──┐
                                                 ├─ src/host.js ── Vulpine add-on in your Firefox
    agent ── keepass (src/mcp.js) ───────────────┘       └─ KeePassXC, over its browser protocol

Nothing is forked. [Vulpine](https://github.com/msevaroli/vulpine) is a pinned git submodule and KeePassXC is the stock package. The add-on is the one Mozilla signed, checked file by file against that submodule.

## Commands

    agent-keys setup             register everything, then the two approvals (add-on, pairing)
    agent-keys status            is Firefox connected, is KeePassXC unlocked and paired
    agent-keys update            show what changed in Vulpine; --apply moves to it if all tests pass
    agent-keys run GH_TOKEN=github.com#api-key -- gh repo list

## KeePassXC notes

- Logins match by URL, by KeePassXC's own rules. One-time codes work if the entry has TOTP set up.
- API keys: the password field, or an additional attribute named `KPH: api-key` (KeePassXC only shares names that start with `KPH: `).
- Lookup by title needs Settings > Browser Integration > Advanced > "Allow limited access to all entries...".
- An entry needs a URL. KeePassXC 2.8.0 crashes when one without is fetched by name (keepassxreboot/keepassxc#13865), so those are refused.

## What it protects against, and what not

Filled passwords, and their usual encodings, are removed from everything that goes back to an agent, so they stay out of its history. This stops accidents, not a hostile program: agents run as you, and one that set out to could read `~/.local/state/agent-keys/association.json` and ask KeePassXC directly, or scramble a value before printing it. A page's "show password" button would show up in a screenshot. Login forms inside another site's frame are not filled.

Logs: `~/.local/state/agent-keys/audit.jsonl` (which login or key was used, where) and `activity.jsonl` (browser commands). Neither holds secrets.

Under i3 the agents' window sits in the scratchpad.

## Tests

    npm test             unit
    node test/e2e.js     real Firefox, KeePassXC and i3, off-screen, with a throwaway profile and database
