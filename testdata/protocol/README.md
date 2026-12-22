# Protocol fixtures

The contract between the Go core, the extension and the edges. [docs/ARCHITECTURE.md](../../docs/ARCHITECTURE.md) explains it. All secrets here are made up.

| File | Content |
|---|---|
| `messages/*.json` | one example of every message: `from` (who sends it) and `message` |
| `conversations/*.json` | what daemon and extension send each other in one sign-in, in order |
| `mcp-tools.json`, `mcp.json` | the exact tool list; requests and responses for `ygg mcp` |
| `outcomes.json`, `errors.json` | closed lists with their fixed texts |
| `limits.json`, `extension-ids.json` | constants |
| `rules/`, `site-matching.json`, `redaction.json` | cases with the expected result |
| `history.jsonl` | history lines |
| `vault/` | output for the fake `op` and `bw`; follows their documentation, not recorded from the real programs |

Change these only together with the document and with all three packages.
