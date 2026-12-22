'use strict';
// Runs a command with KeePassXC values in its environment and returns its
// output with those values removed.
const { spawn } = require('child_process');
const kp = require('./keepassxc');
const { Redactor } = require('./redact');

const LIMIT = 200000;

// secrets: { ENV_NAME: { url | entry, field } }
async function resolveSecrets(secrets) {
  return kp.withVault(async (c, assoc) => {
    const out = {};
    for (const [name, spec] of Object.entries(secrets)) {
      if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(name)) throw new Error(`"${name}" is not a valid environment variable name.`);
      const s = typeof spec === 'string' ? { entry: spec } : spec || {};
      let e;
      if (s.url) {
        const url = /^[a-z]+:\/\//i.test(s.url) ? s.url : 'https://' + s.url;
        if (!/^https?:\/\//i.test(url)) throw new Error('url has to be a web address.');
        e = kp.choose(await kp.getLogins(c, assoc, url), s.entry, s.url);
      } else if (s.entry) e = kp.choose(await kp.byName(c, assoc, s.entry), null, `"${s.entry}"`);
      else throw new Error(`${name}: give an entry (title or uuid) or a url.`);
      const v = kp.field(e, s.field || 'password');
      if (!v) throw new Error(`"${e.name}" has no ${s.field || 'password'}. Custom attributes can only be read if their name starts with "KPH: ".`);
      out[name] = v;
    }
    return out;
  });
}

async function runWithSecrets({ argv, secrets, cwd, stdin, timeout = 120 }) {
  if (!Array.isArray(argv) || !argv.length) throw new Error('argv has to be a list: the program, then its arguments.');
  const values = await resolveSecrets(secrets || {});
  const redactor = new Redactor();
  for (const v of Object.values(values)) redactor.add(v);
  return new Promise((resolve, reject) => {
    const p = spawn(argv[0], argv.slice(1).map(String), { cwd, env: { ...process.env, ...values }, stdio: ['pipe', 'pipe', 'pipe'], detached: true });
    const out = { stdout: [], stderr: [] };
    let timedOut = false;
    const timer = setTimeout(() => { timedOut = true; try { process.kill(-p.pid, 'SIGKILL'); } catch (e) { /* gone */ } }, Math.min(timeout, 1800) * 1000);
    p.on('error', e => { clearTimeout(timer); reject(new Error(redactor.text(e.message))); });
    for (const k of ['stdout', 'stderr']) p[k].on('data', d => out[k].push(d));
    p.stdin.on('error', () => {});
    p.stdin.end(stdin || '');
    p.on('close', code => {
      clearTimeout(timer);
      // Cleaned as a whole, before cutting, so no secret hides on a boundary.
      const text = k => { const t = redactor.text(Buffer.concat(out[k]).toString('utf8')); return t.length > LIMIT ? t.slice(0, LIMIT) + '\n[cut]' : t; };
      resolve({ exitCode: code, ...(timedOut ? { timedOut } : {}), stdout: text('stdout'), stderr: text('stderr') });
    });
  });
}

module.exports = { runWithSecrets };
