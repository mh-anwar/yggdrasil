// Checks the tests: takes one protection at a time out of a copy of the extension and expects the named cases to fail.
//   node extension/test/mutations.mjs [firefox|chromium] [regexp of names]      YGG_SHARD=1/3: only every third
import { spawnSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

const HERE = import.meta.dirname, kind = process.argv[2] ?? 'chromium', only = new RegExp(process.argv[3] ?? '');
const T = fs.mkdtempSync(path.join(os.tmpdir(), 'ym-'));
process.env.YGG_OUT = path.join(T, 'dist'); // several of these may run at the same time
await import('../build.mjs');

/** [protection, cases that must fail, [file, text, replacement]...] */
const MUTATIONS = [
  ['values only for the origin they were asked for', '^sent on to another site', ['background.js', 'if (m.origin !== op.docOrigin)', 'if (false)'], ['background.js', "t: 'fill', origin: m.origin", "t: 'fill', origin: op.docOrigin"]],
  ['the origin of the first page', '^start: wrong origin', ['background.js', "if (parse(tab.url)?.origin !== op.origin)", 'if (false)'], ['background.js', 'if (op.step === 0 && s.origin !== op.origin)', 'if (false)']],
  ['https only', '^access taken|^sent on to a page', ['address.js', "return u.protocol === 'https:' || [", 'return true || [']],
  ['no form to an unsafe address', 'without encryption', ['background.js', 'if (!isSafeOrigin(form.action))', 'if (false)']],
  ['the target is looked at again after typing', '^target changed when the (user name|password)', ['page.js', 'if (found.target.origin !== m.action)', 'if (false)'], ['page.js', 'if (to.origin !== guard.action)', 'if (false)'], ['page.js', 'targetOf(form, button).origin !== guard.action', 'false']],
  ['the target is looked at when the form is sent', '^target changed when the form is sent', ['page.js', 'if (to.origin !== guard.action)', 'if (false)'], ['page.js', 'targetOf(form, button).origin !== guard.action', 'false']],
  ['the target is looked at although the event is hidden', '^target changed when the form is sent, hiding', ['page.js', 'safely(() => w.stop())', '0']],
  ['no password in an address', 'into the address', ['page.js', '(to.get && guard.secret)', 'false']],
  ['clobbered properties', '^an input named "action"', ['page.js', "attr = (el, name) => rawAttr(el, name)", "attr = (el, name) => (name === 'action' ? String(el.action?.value ?? el.action) : rawAttr(el, name))"]],
  ['only visible fields', '(hidden|transparent) password', ['page.js', 'if (r.width <= 1', 'return true; if (r.width <= 1']],
  ['only type=password', 'shown as plain text|turned into plain text', ['page.js', "if (found.password && found.password.type !== 'password')", 'if (false)'], ['fields.js', "const secret = all.filter(d => d.type === 'password'", "const secret = all.filter(d => (d.type === 'password' || has(d, 'current-password'))"]],
  ['sign-up forms', '^nothing filled: sign-up form with one', ['page.js', "!== 'current-password' && signsUp()", "!== 'current-password' && false"]],
  ['only values that were asked for', '^a fill with a wrong step', ['background.js', 'op.needs.includes(k) && ', '']],
  ['the step has to fit', '^a fill with a wrong step', ['background.js', '|| m.step !== op.step', '']],
  ['emptied in the same turn', '^normal form', ['page.js', 'if (!script) wipe(false);', ''], ['page.js', 'function onHide() { quit(false);', 'function onHide() { over = true;'], ['page.js', 'port.onDisconnect.addListener(() => quit(true));', '']],
  ['emptied after 5 s', '^scripted form that never answers', ['page.js', '|| performance.now() - sent.at > HOLD', '']],
  ['emptied on leaving', '^navigated while filled', ['page.js', 'function onHide() { quit(false);', 'function onHide() { over = true;'], ['page.js', 'port.onDisconnect.addListener(() => quit(true));', '']],
  ['emptied on "end"', '^end (while filled|after a scripted)', ['page.js', "wipe('always');", '']],
  ['emptied when the connection breaks', '^native host killed', ['background.js', "for (const op of ops.values()) finish(op, 'ended');", 'ops.clear();']],
  ['emptied when the extension stops', '^the extension stops', ['page.js', 'port.onDisconnect.addListener(() => quit(true));', '']],
  ['frameworks drop their copy', '^React-style controlled', ['page.js', "wipe('always');", 'wipe(false);'], ['page.js', '    wipe(events);', '    wipe(false);']],
  ['values written back are noticed', '^a page that writes the password back', ['page.js', 'ok: before && isClean()', 'ok: isClean()']],
  ['old codes are not sent', '^code (about to|that) expire', ['page.js', '!(Date.now() < m.expires_at - CODE_MARGIN)', 'false']],
  ['a code is sent once', '^React-style boxes', ['page.js', 'if (sentItself()) return pressed();', ''], ['page.js', 'else if (movedOn()) pressed();', '']],
  ['listeners survive document.open()', '^written page', ['page.js', 'function listen(field) {', 'let heard = 0; function listen(field) { if (heard++) return;']],
  ['the form is looked at although the event was never seen', 'caught by the window', ['page.js', 'if (really) guard.blocked =', 'if (really && e) guard.blocked ='], ['page.js', 'targetOf(form, button).origin !== guard.action', 'false']],
  ['a code field gets a second to send itself', '^one code field', ['page.js', 'if (!guard.codeOnly) return press();', 'return press();']],
  ['shadowed parentNode', '^fields and forms named', ['page.js', 'const up = n => parentOf(n)', 'const up = n => n.parentNode']],
  ['names actually filled', '^(only the user name was given|page that sends the form as soon)', ['background.js', 'op.sending = m.filled; return submitted', 'op.sending = op.needs; return submitted']],
  ['sleeping tabs', '^a tab the browser has put', ['background.js', 'if (tab.discarded)', 'if (false)']],
  ['an update waits', '^an update waits', ['background.js', '!ops.size && !approvals.length', '!ops.size']],
  ['the popup is refused in a tab', '^the popup opened as an ordinary', ['background.js', 'if (port.sender.tab || !await isToolbarPopup()) return refusePopup(port);', '']],
  ['the popup is refused in a hidden page', '^the popup in a hidden page', ['background.js', 'open && open.length > popups.size', 'true']],
  ['the popup is refused beside the real one', '^the popup in a hidden page', ['background.js', 'open && open.length > popups.size', 'open && open.length > 0']],
  ['the form is looked at again after the focus', '^page that changes the form when', ['page.js', 'const bad = over ? null : broken(step);', 'const bad = null;']],
  ['unseen fields are named', 'tab is shown', ['page.js', 'unseen: unseenIn(all)', 'unseen: []']],
  ['failure words', '^(failure|second)', ['page.js', 'W.saysFailed(text) && visible(el)', 'false']],
  ['something about a code is not success', '^something about a code', ['page.js', 'seen.codeish = isCodeish(all);', '']],
  ['sign-up pages with a neutral button', '^sign-up page', ['page.js', '(!W.isLogin(says) && isSignUpPage(all))', 'false']],
  ['every window is stopped', '^form in a frame', ['page.js', 'new Set([window, windowOf(form), ...frames])', '[windowOf(form)]']],
  ['heard also after the page wrote itself anew', '^page that writes itself anew', ['page.js', 'listen(found.main); // the page may', '// the page may']],
  ['popup: no buttons in a browser that may not answer', '^popup: no answers', ['popup.js', "closed ? '' : make('div', { class: 'answers' }", "make('div', { class: 'answers' }"]],
  ['popup: a second click on Remove', '^popup: a second click', ['popup.js', 'function showRules({ rules, default: other }) {\n  movedAt = performance.now();', 'function showRules({ rules, default: other }) {']],
  ['popup: a held key', '^popup: holding', ['popup.js', 'if (e.repeat && ', 'if (false && '], ['popup.js', "$('questions-title').focus();", "$('questions').querySelector('button:enabled')?.focus();"]],
  ['nothing half filled', '(six boxes for|too short)', ['page.js', '!found.fits(v.code)', 'false']],
  ['no new window', 'opens a new window', ['page.js', "away: !(", 'away: false && !(']],
  ['text of other frames', '^frame of another site', ['background.js', 'frameIds: [0]', 'allFrames: true'], ['background.js', 's.frameId !== 0 || ', 's.frameId === 0 || '], ['background.js', 'if (op.step === 0 && s.origin !== op.origin)', 'if (false)']],
  ['no tab is activated', '^(normal form|no tab was)', ['background.js', "  op.phase = 'ask';", "  op.phase = 'ask'; api.tabs.update(op.tabId, { active: true });"]],
  ['no focus', '^a required box', ['page.js', '!HTMLFormElement.prototype.checkValidity.call(form)', 'false']],
  ['nothing in the console', '^normal form$', ['page.js', "guard = { form", "console.log(m.values.password); guard = { form"]],
  ['no text of the page in messages', '^normal form$', ['background.js', "send({ type: 'form',", "send({ type: 'form', title: 'Login',"]],
  ['codes are not remembered by the browser', '^Steam', ['page.js', "setAttr(el, 'autocomplete', 'off')", '0']],
  ['popup: names are text', '^popup: names', ['popup.js', "const name = s => make('bdi', null, s);", "const name = s => { const e = make('bdi'); e.innerHTML = s; return e; };"]],
  ['popup: only real clicks', '^popup: a script', ['popup.js', 'e.isTrusted && ', '']],
  ['popup: no click right after a move', '^popup: a script', ['popup.js', 'performance.now() - movedAt > GUARD', 'true']],
  ['popup: an account has to be picked', '^popup: several', ['popup.js', "b.disabled = several && decision.startsWith('allow');", '']],
];

/** Firefox: cannot be told that an update waits; hides clobbered properties and forgets emptied fields by itself; its driver is too slow to click right after a move. */
const ONLY_CHROMIUM = ['shadowed parentNode', 'the popup is refused in a hidden page', 'the popup is refused beside the real one', 'an update waits', 'popup: a second click on Remove', 'clobbered properties', 'codes are not remembered by the browser', 'popup: no click right after a move'];

const [shard, shards] = (process.env.YGG_SHARD ?? '1/1').split('/').map(Number);
let bad = 0;
MUTATIONS.forEach(([name, cases, ...changes], i) => {
  if (i % shards !== shard % shards || !only.test(name) || (kind === 'firefox' && ONLY_CHROMIUM.includes(name))) return;
  const dist = path.join(T, String(i));
  fs.cpSync(path.join(T, 'dist'), dist, { recursive: true });
  for (const [file, from, to] of changes) {
    const f = path.join(dist, kind, file), text = fs.readFileSync(f, 'utf8');
    if (!text.includes(from)) throw new Error(`${name}: "${from}" is not in ${file} any more`);
    fs.writeFileSync(f, text.replace(from, () => to));
  }
  const r = spawnSync(process.execPath, [path.join(HERE, 'browsers.mjs')], { env: { ...process.env, YGG_DIST: dist, YGG_BROWSER: kind, YGG_ONLY: cases }, encoding: 'utf8', timeout: 180000 });
  const failed = [...new Set([...r.stdout.matchAll(/^ {2,}(?:✖ |not ok \d+ - )(.*?)(?: \([\d.]+ms\))?$/gm)].map(m => m[1]))];
  if (!failed.length) bad++;
  console.log(`${failed.length ? 'red  ' : 'GREEN'} ${name}: ${failed.join(' | ')}`);
});
fs.rmSync(T, { recursive: true, force: true });
console.log(bad ? `${bad} protections are not tested` : 'every protection is tested');
process.exit(bad ? 1 : 0);
