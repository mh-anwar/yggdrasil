// Runs the cases in each browser. Both browsers at the same time, the cases of one browser one after the other.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import cases, { SECRETS } from './cases.mjs';
import popupCases from './popup-cases.mjs';
import realPopupCases from './real-popup-cases.mjs';
import { DIST } from './built.mjs';
import { Browser } from './harness.mjs';
import { testBuild } from './test-build.mjs';

const only = process.env.YGG_ONLY;

const forTests = fs.mkdtempSync(path.join(os.tmpdir(), 'yt-'));
testBuild(DIST, forTests);
process.on('exit', () => fs.rmSync(forTests, { recursive: true, force: true }));
const kinds = ['firefox', 'chromium'].filter(k => !process.env.YGG_BROWSER || process.env.YGG_BROWSER === k);
const runs = kinds.flatMap(kind => [[kind, kind, DIST, [...cases, ...realPopupCases]], [`${kind}, popup`, kind, forTests, popupCases]])
  .map(([title, kind, dist, list]) => [title, kind, dist, only ? list.filter(([name]) => new RegExp(only).test(name)) : list]).filter(r => r[3].length);
await test('in browsers', { concurrency: 2 }, all => Promise.all(runs.map(([title, kind, dist, list]) => all.test(title, async t => {
  const b = new Browser(kind, dist);
  t.after(() => b.stop());
  await b.start();
  const open = b.open.bind(b), tabs = [];
  b.opened = 0;
  b.open = async url => { b.opened++; const id = await open(url); tabs.push(id); return id; };
  await b.open(`${b.http}/start/`);
  await b.events(); b.opened = 0;
  for (const [name, fn] of list) {
    await t.test(name, { timeout: 100000 }, async () => {
      try { await fn(b); } finally { for (const id of tabs.splice(0)) await b.help('tabs', 'remove', id).catch(() => {}); }
    });
  }
  await t.test('no message to the daemon carried a secret or text of a page', () => {
    const all = b.everything.join('\n');
    for (const s of [...SECRETS, ...SECRETS.map(x => JSON.stringify(x).slice(1, -1)), 'mo@example.com', 'Welcome', 'Login', 'notification']) assert.ok(!all.includes(s), 'found in a message');
    for (const m of b.everything.map(x => JSON.parse(x))) if (m.type === 'form') assert.deepEqual(Object.keys(m).filter(k => k !== 'stale' && !(k === 'filled' && m.filled.every(f => ['username', 'password', 'code'].includes(f)))), ['type', 'id', 'step', 'origin', 'action_origin', 'needs', 'rejected']);
  });
  if (kind === 'chromium') await t.test('the extension made no request except for its own files', () => {
    assert.deepEqual(b.requests.filter(u => !u.startsWith('chrome-extension://')), []);
  });
  await b.quit(); b.stopped = true;
  await t.test('no secret in the console or in any file of the profile', () => {
    const files = b.leftovers();
    assert.ok(files.length > 20);
    const found = new Set();
    // The part without special characters as well: a console writes those in its own way.
    const wanted = [...SECRETS, 'test-Passw0rd'];
    for (const [name, data] of files) for (const s of wanted) for (const form of [Buffer.from(s), Buffer.from(s, 'utf16le'), Buffer.from(JSON.stringify(s).slice(1, -1)), Buffer.from(encodeURIComponent(s))]) for (let at = -1; (at = data.indexOf(form, at + 1)) >= 0;) {
      // Six digits also turn up by chance inside the many long numbers and time stamps of a profile.
      const digit = i => data[i] >= 48 && data[i] <= 57;
      if (/^\d+$/.test(s) && (digit(at - 1) || digit(at + form.length))) continue;
      found.add(`${name}: secret ${wanted.indexOf(s)} in ${JSON.stringify(data.subarray(Math.max(0, at - 30), at + form.length + 30).toString('latin1'))}`);
    }
    assert.deepEqual([...found], []);
  });
}))));
