// Runs the cases in each browser. Both browsers at the same time, the cases of one browser one after the other.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import cases, { SECRETS } from './cases.mjs';
import popupCases from './popup-cases.mjs';
import { Browser } from './harness.mjs';

const only = process.env.YGG_ONLY;

const kinds = ['firefox', 'chromium'].filter(k => !process.env.YGG_BROWSER || process.env.YGG_BROWSER === k);
await test('in browsers', { concurrency: 2 }, all => Promise.all(kinds.map(kind => all.test(kind, async t => {
  const b = new Browser(kind);
  t.after(() => b.stop());
  await b.start();
  const open = b.open.bind(b), tabs = [];
  b.opened = 0;
  b.open = async url => { b.opened++; const id = await open(url); tabs.push(id); return id; };
  await b.open(`${b.http}/start/`);
  await b.events(); b.opened = 0;
  let failed = 0;
  for (const [name, fn] of [...cases, ...popupCases]) {
    if (only && !new RegExp(only).test(name)) continue;
    await t.test(name, { timeout: 100000 }, async () => {
      try { await fn(b); } catch (e) { failed++; throw e; } finally { for (const id of tabs.splice(0)) await b.help('tabs', 'remove', id).catch(() => {}); }
    });
  }
  await t.test('no message to the daemon carried a secret or text of a page', () => {
    const all = b.everything.join('\n');
    for (const s of [...SECRETS, ...SECRETS.map(x => JSON.stringify(x).slice(1, -1)), 'mo@example.com', 'Welcome', 'Login', 'notification']) assert.ok(!all.includes(s), 'found in a message');
    for (const m of b.everything.map(x => JSON.parse(x))) if (m.type === 'form') assert.deepEqual(Object.keys(m).filter(k => k !== 'stale'), ['type', 'id', 'step', 'origin', 'action_origin', 'needs', 'rejected']);
  });
  if (kind === 'chromium') await t.test('the extension made no request except for its own files', () => {
    assert.deepEqual(b.requests.filter(u => !u.startsWith('chrome-extension://')), []);
  });
  await b.quit(); b.stopped = true;
  await t.test('no secret in the console or in any file of the profile', () => {
    const files = b.leftovers();
    assert.ok(files.length > 20);
    const found = new Set();
    for (const [name, data] of files) for (const s of SECRETS) for (const form of [Buffer.from(s), Buffer.from(s, 'utf16le'), Buffer.from(JSON.stringify(s).slice(1, -1)), Buffer.from(encodeURIComponent(s))]) if (data.includes(form)) found.add(`${name}: secret ${SECRETS.indexOf(s)}`);
    assert.deepEqual([...found], []);
  });
}))));
