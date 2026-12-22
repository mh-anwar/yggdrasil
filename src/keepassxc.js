'use strict';
// Client for KeePassXC's browser-integration protocol, the one its own browser
// extension uses (keepassxc src/browser/BrowserAction.cpp). JSON over a unix
// socket; after the key exchange every message is a NaCl box, and each reply
// uses the request's nonce plus one.
const fs = require('fs');
const net = require('net');
const path = require('path');
const nacl = require('tweetnacl');
const { ASSOCIATION, ensureDirs } = require('./paths');

const SOCKET = 'org.keepassxc.KeePassXC.BrowserServer';
const b64 = u8 => Buffer.from(u8).toString('base64');
const unb64 = s => new Uint8Array(Buffer.from(String(s), 'base64'));
const CODE = { LOCKED: '1', DENIED: '6', NOT_PAIRED: '8', NO_LOGINS: '15', LISTING_OFF: '19' };

class KeePassXCError extends Error {
  constructor(message, code) { super(message); this.code = code == null ? undefined : String(code); }
}

function socketPath() {
  const run = process.env.XDG_RUNTIME_DIR || `/run/user/${process.getuid()}`;
  const found = [path.join(run, 'app/org.keepassxc.KeePassXC', SOCKET), path.join(run, SOCKET)].find(p => fs.existsSync(p));
  if (!found) throw new KeePassXCError('KeePassXC is not running, or its browser integration is off.');
  return found;
}

function nextNonce(nonce) {
  const n = Uint8Array.from(nonce);
  for (let i = 0; i < n.length; i++) { n[i] = (n[i] + 1) & 255; if (n[i]) break; }
  return n;
}

// Splits a stream of back-to-back JSON objects (KeePassXC sends no separator).
function takeObject(text) {
  let depth = 0, inStr = false, esc = false, start = -1;
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (inStr) { if (esc) esc = false; else if (c === '\\') esc = true; else if (c === '"') inStr = false; continue; }
    if (c === '"') inStr = true;
    else if (c === '{') { if (depth++ === 0) start = i; }
    else if (c === '}' && --depth === 0) return [JSON.parse(text.slice(start, i + 1)), text.slice(i + 1)];
  }
  return null;
}

class Connection {
  static async open() {
    const c = new Connection();
    c.keys = nacl.box.keyPair();
    c.clientID = b64(nacl.randomBytes(24));
    c.waiting = [];
    c.sock = net.connect(socketPath());
    await new Promise((res, rej) => { c.sock.once('connect', res); c.sock.once('error', e => rej(new KeePassXCError(`Cannot reach KeePassXC: ${e.message}`))); });
    c.sock.setEncoding('utf8');
    let buf = '';
    c.sock.on('data', d => {
      buf += d;
      for (let got; (got = takeObject(buf)); buf = got[1]) {
        // Unasked-for notices (database-locked, ...) match no waiting request.
        const i = c.waiting.findIndex(w => w.action === got[0].action);
        if (i >= 0) c.waiting.splice(i, 1)[0].resolve(got[0]);
      }
    });
    const fail = () => { for (const w of c.waiting.splice(0)) w.reject(new KeePassXCError('KeePassXC closed the connection.')); };
    c.sock.on('close', fail);
    c.sock.on('error', fail);
    const nonce = nacl.randomBytes(24);
    const r = await c.exchange({ action: 'change-public-keys', publicKey: b64(c.keys.publicKey), nonce: b64(nonce), clientID: c.clientID }, nonce);
    c.serverKey = unb64(r.publicKey);
    return c;
  }

  close() { this.sock.destroy(); }

  async exchange(msg, nonce, timeoutMs = 120000) {
    const reply = await new Promise((resolve, reject) => {
      const w = { action: msg.action };
      const timer = setTimeout(() => { this.waiting.splice(this.waiting.indexOf(w), 1); reject(new KeePassXCError('KeePassXC did not answer. A dialog of its own may be waiting on the screen.')); }, timeoutMs);
      w.resolve = v => { clearTimeout(timer); resolve(v); };
      w.reject = e => { clearTimeout(timer); reject(e); };
      this.waiting.push(w);
      this.sock.write(JSON.stringify(msg));
    });
    if (reply.errorCode != null) throw new KeePassXCError(reply.error || 'KeePassXC refused the request.', reply.errorCode);
    if (b64(nextNonce(nonce)) !== reply.nonce) throw new KeePassXCError('KeePassXC sent a reply with the wrong nonce.');
    return reply;
  }

  async request(action, params = {}, { unlock = false, timeoutMs } = {}) {
    const nonce = nacl.randomBytes(24);
    const box = nacl.box(new Uint8Array(Buffer.from(JSON.stringify({ action, ...params }))), nonce, this.serverKey, this.keys.secretKey);
    const reply = await this.exchange({ action, message: b64(box), nonce: b64(nonce), clientID: this.clientID, triggerUnlock: String(unlock) }, nonce, timeoutMs);
    const plain = nacl.box.open(unb64(reply.message), unb64(reply.nonce), this.serverKey, this.keys.secretKey);
    if (!plain) throw new KeePassXCError('Could not decrypt the reply from KeePassXC.');
    const msg = JSON.parse(Buffer.from(plain).toString('utf8'));
    if (String(msg.success) !== 'true') throw new KeePassXCError(msg.error || 'KeePassXC refused the request.', msg.errorCode);
    return msg;
  }
}

function loadAssociation() {
  try { return JSON.parse(fs.readFileSync(ASSOCIATION, 'utf8')); } catch (e) { return null; }
}

// Once: KeePassXC shows its own dialog, where the user names and approves the connection.
async function pair() {
  const c = await Connection.open();
  try {
    const idKey = b64(nacl.box.keyPair().publicKey);
    const r = await c.request('associate', { key: b64(c.keys.publicKey), idKey }, { unlock: true, timeoutMs: 600000 });
    ensureDirs();
    fs.writeFileSync(ASSOCIATION, JSON.stringify({ id: r.id, idKey }), { mode: 0o600 });
    return r.id;
  } finally { c.close(); }
}

async function withVault(fn) {
  const assoc = loadAssociation();
  if (!assoc) throw new KeePassXCError('Not paired with KeePassXC yet. The user has to run `agent-keys pair` once.');
  const c = await Connection.open();
  try {
    await c.request('test-associate', { id: assoc.id, key: assoc.idKey });
    return await fn(c, assoc);
  } catch (e) {
    if (e.code === CODE.LOCKED) throw new KeePassXCError('KeePassXC is locked. Ask the user to unlock it, then try again.', e.code);
    if (e.code === CODE.NOT_PAIRED) throw new KeePassXCError('KeePassXC does not recognise this pairing (a different database is open?). The user has to run `agent-keys pair`.', e.code);
    throw e;
  } finally { c.close(); }
}

async function getLogins(c, assoc, url) {
  try {
    const r = await c.request('get-logins', { id: assoc.id, url, submitUrl: '', keys: [{ id: assoc.id, key: assoc.idKey }] });
    return r.entries || [];
  } catch (e) {
    if (e.code === CODE.NO_LOGINS) return [];
    throw e;
  }
}

// Title, URL and uuid of every entry: no secrets.
async function list(c) {
  try {
    return (await c.request('get-database-entries')).entries || [];
  } catch (e) {
    if (e.code !== CODE.LISTING_OFF) throw e;
    throw new KeePassXCError('Looking up entries by name is off. Use the site\'s url instead, or ask the user to tick Settings > Browser Integration > Advanced > "Allow limited access to all entries" (get-database-entries) in KeePassXC.', e.code);
  }
}

// entry: a title or uuid. KeePassXC 2.8.0 CRASHES when an entry without a URL
// is fetched by uuid or path (keepassxreboot/keepassxc#13865), so the URL is
// always checked first and by-path is never used.
async function byName(c, assoc, entry) {
  const want = String(entry).trim();
  const all = await list(c);
  let hits = all.filter(e => e.uuid === want.toLowerCase());
  if (!hits.length) hits = all.filter(e => e.title === want);
  if (!hits.length) hits = all.filter(e => e.title.toLowerCase() === want.toLowerCase());
  if (!hits.length) throw new KeePassXCError(`No KeePassXC entry is called "${want}". find_entries searches titles and URLs.`);
  const usable = hits.filter(e => String(e.url || '').trim());
  if (!usable.length) throw new KeePassXCError(`The entry "${want}" has no URL, and fetching it by name would crash KeePassXC (its bug #13865). Ask the user to give the entry any URL, e.g. https://api.example.com.`);
  const out = [];
  for (const h of usable) out.push(...await getLogins(c, assoc, `keepassxc://by-uuid/${h.uuid}`));
  return out;
}

const describe = e => ({ title: e.name, username: e.login, uuid: e.uuid, group: e.group });

// Exactly one entry, or an error that lists the choices (never a password).
function choose(entries, entry, what) {
  let hits = entries;
  if (entry) {
    const w = String(entry).trim().toLowerCase();
    hits = entries.filter(e => e.uuid === w);
    if (!hits.length) hits = entries.filter(e => e.name.toLowerCase() === w || e.login.toLowerCase() === w);
  }
  if (hits.length === 1) return hits[0];
  if (!entries.length) throw new KeePassXCError(`KeePassXC has no entry for ${what}.`);
  throw new KeePassXCError(`${hits.length ? 'Several entries match' : `No entry "${entry}" for`} ${what}. Pass entry with one of these uuids: ${JSON.stringify((hits.length ? hits : entries).map(describe))}`);
}

// A named value of an entry. Custom attributes are readable only if named "KPH: ...".
function field(e, name = 'password') {
  if (name === 'password') return e.password;
  if (name === 'username') return e.login;
  if (name === 'totp') return e.totp;
  for (const o of e.stringFields || []) for (const [k, v] of Object.entries(o)) if (k === name || k === `KPH: ${name}`) return v;
  return undefined;
}

module.exports = { Connection, KeePassXCError, CODE, pair, withVault, getLogins, list, byName, choose, field, describe, loadAssociation, takeObject, nextNonce };
