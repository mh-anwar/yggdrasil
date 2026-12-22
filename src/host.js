#!/usr/bin/env node
'use strict';
// What Firefox starts for the Vulpine add-on. It runs Vulpine's own bridge
// unchanged as a child process and sits between the two:
//
//   Firefox add-on <--native messaging--> host.js <--same protocol--> vulpine/host/bridge.js <--> agents
//
// From here it (1) fills logins from KeePassXC into a page without any agent
// seeing them, (2) removes those secrets from everything the pages send back,
// and (3) keeps the agents' window out of the user's way under i3.
const fs = require('fs');
const net = require('net');
const path = require('path');
const { spawn } = require('child_process');
const P = require('./paths');
const kp = require('./keepassxc');
const { Redactor } = require('./redact');
const { locationCode, fillCode } = require('./fill');
const i3 = require('./i3');

P.ensureDirs();
const redactor = new Redactor();
const append = (file, line) => {
  try {
    if (fs.existsSync(file) && fs.statSync(file).size > 5e6) fs.renameSync(file, file + '.old');
    fs.appendFileSync(file, line + '\n', { mode: 0o600 });
  } catch (e) { /* logging never breaks the bridge */ }
};
const log = m => append(path.join(P.STATE, 'host.log'), `${new Date().toISOString()} [${process.pid}] ${redactor.text(String(m))}`);

function reader(onMessage) {
  let chunks = [], size = 0;
  return d => {
    chunks.push(d); size += d.length;
    for (;;) {
      if (size < 4) return;
      let buf = chunks.length > 1 ? Buffer.concat(chunks) : chunks[0];
      chunks = [buf];
      const len = buf.readUInt32LE(0);
      if (buf.length < 4 + len) return;
      const body = buf.subarray(4, 4 + len);
      buf = buf.subarray(4 + len);
      chunks = [buf]; size = buf.length;
      let m;
      try { m = JSON.parse(body.toString('utf8')); } catch (e) { log('bad message: ' + e.message); continue; }
      onMessage(m);
    }
  };
}
function write(stream, obj) {
  const b = Buffer.from(JSON.stringify(obj)), h = Buffer.alloc(4);
  h.writeUInt32LE(b.length, 0);
  stream.write(Buffer.concat([h, b]));
}

// A socket file left by a crash blocks the next start; one that answers belongs to another Firefox.
async function freeSocket(file) {
  if (!fs.existsSync(file)) return true;
  const alive = await new Promise(res => { const s = net.connect(file); s.once('connect', () => { s.destroy(); res(true); }); s.once('error', () => res(false)); });
  if (!alive) fs.rmSync(file, { force: true });
  return !alive;
}

// ---------------------------------------------------------------- Firefox <-> Vulpine's bridge
let bridge;
const mine = new Map(); // id -> resolve/reject of commands sent from here
let nextId = 0;
const opening = new Map(); // bridge command id -> what i3.js does once the tab is open

function runInTab(tabId, code) {
  const id = `ak-${++nextId}`;
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => { mine.delete(id); reject(new Error('The page did not answer within 20 s.')); }, 20000);
    mine.set(id, { resolve: v => { clearTimeout(timer); resolve(v); }, reject: e => { clearTimeout(timer); reject(e); } });
    write(process.stdout, { id, method: 'javascript_exec', params: { tabId, code }, session: null });
  });
}

function fromFirefox(m) {
  const own = mine.get(m.id);
  if (own) {
    mine.delete(m.id);
    if (m.error != null) own.reject(new Error(m.error)); else own.resolve(m.result);
    return;
  }
  const done = opening.get(m.id);
  opening.delete(m.id);
  if (done) done();
  write(bridge.stdin, redactor.deep(m));
}

async function fromBridge(m) {
  if (m.method === 'tabs_create' && !(m.params && m.params.active)) {
    const spot = await i3.prepare(log);
    opening.set(m.id, spot.done);
    // Without "active" the add-on focuses the user's last Firefox window after
    // opening its own, which pulls them there from another app or workspace.
    // For a new window, active changes nothing else.
    if (spot.fresh) m.params = { ...m.params, active: true };
  }
  write(process.stdout, m);
}

// ---------------------------------------------------------------- login
async function login({ tabId, entry, session }) {
  if (!Number.isInteger(tabId)) throw new Error('tabId is required (from tabs_create or tabs_list).');
  const where = JSON.parse(await runInTab(tabId, locationCode()));
  if (!/^https?:/.test(where.url)) throw new Error('This tab does not show a web page.');
  const page = new URL(where.url);
  const audit = r => append(P.AUDIT, JSON.stringify({ t: new Date().toISOString(), tool: 'login', session, site: page.host, ...r }));
  try {
    // Only entries KeePassXC itself matches to this address: a look-alike site gets nothing.
    const e = await kp.withVault(async (c, assoc) => kp.choose(await kp.getLogins(c, assoc, page.origin + page.pathname), entry, page.host));
    // Known to the redactor before the page ever gets them.
    redactor.add(e.password);
    if (e.totp) redactor.add(e.totp, 120000);
    const r = JSON.parse(await runInTab(tabId, fillCode({ origin: where.origin, username: e.login, password: e.password, totp: e.totp })));
    audit({ entry: e.name, uuid: e.uuid, status: r.status, filled: r.filled });
    return { ...r, site: page.host, entry: kp.describe(e) };
  } catch (err) {
    audit({ error: redactor.text(err.message).slice(0, 200) });
    throw err;
  }
}

function serveControl() {
  const server = net.createServer(sock => {
    let buf = '';
    sock.setEncoding('utf8');
    sock.on('error', () => {});
    sock.on('data', async d => {
      buf += d;
      const i = buf.indexOf('\n');
      if (i < 0) return;
      const line = buf.slice(0, i);
      buf = '';
      let out;
      try {
        const m = JSON.parse(line);
        if (m.op === 'login') out = { result: await login(m) };
        else if (m.op === 'status') out = { result: { pid: process.pid, addon: addonVersion } };
        else throw new Error('unknown operation');
      } catch (e) { out = { error: redactor.text(String(e.message || e)) }; }
      sock.end(JSON.stringify(redactor.deep(out)) + '\n');
    });
  });
  server.on('error', e => log('control socket: ' + e.message));
  server.listen(P.CONTROL, () => fs.chmodSync(P.CONTROL, 0o600));
}

let addonVersion = null;
(async () => {
  const queue = [];
  let ready = false;
  const handle = m => { if (m.type === 'hello') addonVersion = m.version; if (ready) fromFirefox(m); else queue.push(m); };
  process.stdin.on('data', reader(handle));
  const quit = () => { if (bridge) bridge.kill(); process.exit(0); };
  process.stdin.on('end', quit);
  process.on('SIGTERM', quit);

  const ours = await freeSocket(P.CONTROL);
  if (!ours) { log('another Firefox already runs the agents\' bridge; this one stays out'); process.exit(0); }
  await freeSocket(P.vulpineEnv.FIREFOX_BRIDGE_PIPE);
  bridge = spawn(process.execPath, [path.join(P.VULPINE, 'host/bridge.js')], { env: { ...process.env, ...P.vulpineEnv }, stdio: ['pipe', 'pipe', 'ignore'] });
  bridge.on('exit', code => { log(`vulpine bridge exited (${code})`); process.exit(1); }); // the add-on starts it all again
  bridge.stdin.on('error', () => {});
  // In order: a command must not overtake one that is waiting for i3.
  let chain = Promise.resolve();
  bridge.stdout.on('data', reader(m => { chain = chain.then(() => fromBridge(m)).catch(e => log(e.message)); }));
  serveControl();
  ready = true;
  queue.splice(0).forEach(fromFirefox);
  log('started');
})();
