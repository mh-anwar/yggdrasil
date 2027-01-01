// The extension makes no network request and runs no foreign code: nothing in its source could.
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { test } from 'node:test';
import { DIST } from './built.mjs';
import { fixture } from './harness.mjs';

const ROOT = path.join(import.meta.dirname, '..'), SRC = path.join(ROOT, 'src');
const FORBIDDEN = {
  fetch: /\bfetch\b/, XMLHttpRequest: /XMLHttpRequest/, WebSocket: /WebSocket/, EventSource: /EventSource/, WebTransport: /WebTransport/, WebRTC: /RTCPeerConnection/, sendBeacon: /sendBeacon/,
  importScripts: /importScripts/, eval: /\beval\b/, Function: /\bnew Function\b|\bFunction\s*\(/, innerHTML: /innerHTML|outerHTML|insertAdjacentHTML|document\.write|setHTML|srcdoc/, 'dynamic import': /\bimport\s*\(/,
  storage: /\bstorage\b|localStorage|sessionStorage|indexedDB|\bcaches\b|document\.cookie/, address: /https?:\/\/|\bwss?:\/\//i, console: /\bconsole\b/, focus: /\.(focus|select)\(\)/, 'tab change': /tabs\.(create|update|highlight|duplicate|move)|windows\.update/, clipboard: /clipboard/,
};
const scan = (name, text) => Object.entries(FORBIDDEN).filter(([, re]) => re.test(text)).map(([what]) => `${name}: ${what}`);

test('scan: the source holds nothing that could talk to a network, run text or take the focus', () => {
  const found = [];
  for (const f of fs.readdirSync(SRC)) if (/\.(js|html|css)$/.test(f)) found.push(...scan(f, fs.readFileSync(path.join(SRC, f), 'utf8')));
  // The popup puts the focus on its own first button; it is open only because the user opened it.
  assert.deepEqual(found, ['popup.js: focus']);
});

test('scan: finds each forbidden thing when it is there', () => {
  for (const s of ['fetch(x)', 'new XMLHttpRequest', 'new WebSocket(u)', 'new EventSource(u)', 'new WebTransport(u)', 'new RTCPeerConnection', 'navigator.sendBeacon(u)', 'importScripts("a")', 'eval(s)', 'new Function(s)', 'a.innerHTML = s', 'await import("./a.js")', 'api.storage.sync', '"https://example.com"', 'console.log(1)', 'el.focus()', 'api.tabs.update(1, { active: true })']) assert.equal(scan('x', s).length > 0, true, s);
});

test('manifests: word for word those of the architecture', () => {
  const doc = fs.readFileSync(path.join(ROOT, '../docs/ARCHITECTURE.md'), 'utf8').split('## 9. Extension manifests')[1].split('\n## 10.')[0];
  const shared = JSON.parse(/```json\n([\s\S]*?)```/.exec(doc)[1]);
  const [ffBackground, crBackground, gecko, crRest] = [...doc.split('| Firefox adds')[1].matchAll(/`("(?:background|browser_specific_settings|key|minimum_chrome_version)"[^`]*)`/g)].map(m => m[1]);
  const part = s => JSON.parse(`{${s}}`), key = fixture('extension-ids.json').chromium_manifest_key;
  const built = b => JSON.parse(fs.readFileSync(path.join(DIST, b, 'manifest.json'), 'utf8'));
  assert.deepEqual(built('firefox'), { ...shared, ...part(ffBackground), ...part(gecko) });
  const chrome = { ...part(crBackground), ...part(crRest), ...part(/`("minimum_chrome_version"[^`]*)`/.exec(doc)[1]), key };
  assert.deepEqual(built('chromium'), { ...shared, ...chrome });
});

test('the page scripts that are injected are all in the package', () => {
  const files = JSON.parse(/FILES = (\[.*?\])/.exec(fs.readFileSync(path.join(SRC, 'background.js'), 'utf8'))[1].replaceAll("'", '"'));
  for (const b of ['firefox', 'chromium']) for (const f of [...files, 'icon16.png', 'icon32.png', 'icon48.png', 'icon128.png', 'off16.png', 'off32.png', 'off48.png', 'popup.html']) assert.ok(fs.existsSync(path.join(DIST, b, f)), f);
});
