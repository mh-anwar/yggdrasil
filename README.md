# Yggdrasil

**Pull requests for real life.** Let an AI agent loose in your real accounts. Nothing it does happens until you merge.

Coding agents are safe to leave alone because they work on a branch: you read the diff, then merge or throw it away. Everywhere else, an agent that sends, buys, posts or deletes has done it for good. Yggdrasil gives the rest of your accounts a branch too.

## How it is meant to feel

1. You ask: "Clear my inbox, cancel the subscriptions I don't use, and book the dentist."
2. Agents work in your own signed-in Firefox, in the background, one branch per task. They read freely.
3. Whatever would change something (a send, a purchase, a delete) stops at the edge of your computer, unsent.
4. You get one page to review: *6 emails to send, 3 subscriptions to cancel, 1 appointment to book*, each showing exactly what would go out. Merge all, merge some, or drop the branch.

## The tree

| | | Status |
|---|---|---|
| **Roots** | Your passwords and keys. Agents use them and never see them. | Works on Linux with Firefox and KeePassXC |
| **Trunk** | Your real, signed-in browser, in a window that never takes your focus. | Works on Linux |
| **Branches** | An agent's changes, held until you merge. | Mechanism proven in [spike/hold](spike/hold), not connected yet |
| **Rings** | A record of what every agent read, tried and did. | Basic logs only |

The spike shows that Firefox can freeze a request that would change something, show its contents, and later send it unchanged or cancel it, while the page just sees a slow reply.

## What is hard

- **Telling reads from changes.** Many sites also read with POST. GraphQL is handled; unknown requests are held, so new sites will need rules.
- **Steps that depend on each other.** Step two often needs the real answer to step one. A branch then stops there and waits for a merge.
- **Holding for long.** A site may give up waiting or sign out. The change then has to be made again and compared with what was approved.
- **What the browser add-on cannot hold.** WebSocket messages, and a change made by an ordinary page load (GET), pass through today.
- **A merge is final.** Yggdrasil stops things before they happen. It cannot unsend an email.

## Next

1. Connect holding to the agents' tabs, with the review page.
2. Readable summaries for the most used sites; the raw request for the rest.
3. Several branches at once, each with its own review.
4. More vaults (1Password, Bitwarden) and browsers, macOS and Windows.

---

# What works today: agent-keys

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
    python3 spike/hold/test.py   freezing, merging and dropping real requests, headless
