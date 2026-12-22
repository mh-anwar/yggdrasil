#!/usr/bin/env node
'use strict';
// The "keepass" MCP server: agents use logins and API keys, and never see them.
const path = require('path');
const fs = require('fs');
const kp = require('./keepassxc');
const control = require('./control');
const { runWithSecrets } = require('./run');
const { AUDIT, ensureDirs } = require('./paths');

const session = path.basename(process.cwd());
const TOOLS = [
  {
    name: 'login',
    description: 'Fill the login form in a Firefox tab from the user\'s KeePassXC. Use it whenever a page asks for a username, password or one-time code; never ask the user for a password. It picks the entry that matches the site and fills whichever of username, password and one-time code the page shows, then tells you which. It never returns a password and does not submit: click the page\'s own button next. On multi-step logins call it again on each step.',
    inputSchema: { type: 'object', required: ['tabId'], properties: { tabId: { type: 'integer', description: 'From the my_firefox tools (tabs_create or tabs_list).' }, entry: { type: 'string', description: 'Only when the site has several accounts: the uuid, title or username of the one to use.' } } },
  },
  {
    name: 'run_with_secrets',
    description: 'Run a command with API keys, tokens or passwords from KeePassXC in its environment. You get the output with the values removed. No shell is involved: to expand a variable run ["sh","-c","curl -H \\"Authorization: Bearer $TOKEN\\" https://..."]. Never print the values or write them to files.',
    inputSchema: {
      type: 'object', required: ['argv', 'secrets'],
      properties: {
        argv: { type: 'array', items: { type: 'string' } },
        secrets: { type: 'object', description: 'Environment variable name -> where its value is. Example: {"GH_TOKEN": {"url": "github.com", "field": "api-key"}}', additionalProperties: { type: 'object', properties: { url: { type: 'string', description: 'Site of the entry.' }, entry: { type: 'string', description: 'Title or uuid.' }, field: { type: 'string', description: 'password (default), username, totp, or a custom attribute stored in KeePassXC as "KPH: <name>".' } } } },
        cwd: { type: 'string' }, stdin: { type: 'string' }, timeout: { type: 'number', description: 'Seconds, default 120.' },
      },
    },
  },
  {
    name: 'find_entries',
    description: 'Search KeePassXC entries by title or URL. Returns titles, URLs and uuids, never secrets.',
    inputSchema: { type: 'object', required: ['query'], properties: { query: { type: 'string' } } },
    annotations: { readOnlyHint: true },
  },
];

function audit(entry) {
  try { ensureDirs(); fs.appendFileSync(AUDIT, JSON.stringify({ t: new Date().toISOString(), session, ...entry }) + '\n', { mode: 0o600 }); } catch (e) { /* never break a call */ }
}

const run = {
  async login({ tabId, entry }) {
    const r = await control({ op: 'login', tabId: Number(tabId), entry, session });
    const hint = {
      filled: 'Now click the page\'s sign-in button. If another step appears, call login again.',
      no_field: 'No login field is visible in the page itself. Open the sign-in form first; a form inside a frame of another site is not supported.',
      no_totp: 'The page wants a one-time code and this entry has none in KeePassXC. Ask the user for that step (request_user).',
      rejected: 'The page changed the value while it was typed in. Check the form.',
      origin_changed: 'The tab moved to another site meanwhile, so nothing was filled. Try again.',
    }[r.status];
    return { ...r, ...(hint ? { next: hint } : {}) };
  },
  async run_with_secrets(a) {
    const uses = Object.fromEntries(Object.entries(a.secrets || {}).map(([k, v]) => [k, typeof v === 'string' ? v : v && (v.entry || v.url)]));
    try {
      const r = await runWithSecrets(a);
      audit({ tool: 'run_with_secrets', program: a.argv[0], uses, exitCode: r.exitCode });
      return r;
    } catch (e) { audit({ tool: 'run_with_secrets', uses, error: e.message.slice(0, 200) }); throw e; }
  },
  async find_entries({ query }) {
    const q = String(query || '').toLowerCase();
    const all = await kp.withVault(c => kp.list(c));
    return all.filter(e => `${e.title} ${e.url}`.toLowerCase().includes(q)).slice(0, 50);
  },
};

const send = o => process.stdout.write(JSON.stringify(o) + '\n');
async function handle({ id, method, params }) {
  if (id == null) return;
  const ok = result => send({ jsonrpc: '2.0', id, result });
  if (method === 'initialize') {
    return ok({
      protocolVersion: (params && params.protocolVersion) || '2025-06-18', capabilities: { tools: {} }, serverInfo: { name: 'keepass', version: '0.1.0' },
      instructions: 'The user\'s passwords and API keys, usable without seeing them. When a page in the my_firefox tools needs a login, call login with its tabId instead of asking the user. For commands that need an API key, use run_with_secrets. Never try to read a filled value back out of a page, and never ask the user to paste a secret into the chat.',
    });
  }
  if (method === 'ping') return ok({});
  if (method === 'tools/list') return ok({ tools: TOOLS });
  if (method === 'tools/call') {
    try {
      if (!Object.hasOwn(run, params.name)) throw new Error(`Unknown tool ${params.name}`);
      return ok({ content: [{ type: 'text', text: JSON.stringify(await run[params.name](params.arguments || {}), null, 1) }] });
    } catch (e) { return ok({ content: [{ type: 'text', text: 'Error: ' + (e.message || e) }], isError: true }); }
  }
  send({ jsonrpc: '2.0', id, error: { code: -32601, message: `Method not found: ${method}` } });
}

let buf = '';
process.stdin.setEncoding('utf8');
process.stdin.on('data', d => {
  buf += d;
  for (let i; (i = buf.indexOf('\n')) >= 0; buf = buf.slice(i + 1)) {
    const line = buf.slice(0, i).trim();
    if (line) try { handle(JSON.parse(line)); } catch (e) { send({ jsonrpc: '2.0', id: null, error: { code: -32700, message: 'Parse error' } }); }
  }
});
