// Connects to the native host, finds tabs, runs sign-ins and keeps the open questions.
// Everything lives in memory only; a stopped background loses its sign-ins on purpose.
import { isSafeOrigin, looksSameSite, matchTabs, parse } from './address.js';
import { judge } from './judge.js';

const api = globalThis.browser ?? globalThis.chrome;
const HOST = 'yggdrasil_host', PROTOCOL = 1;
const QUIET = 5000, CHECK = 250, PROBE = 5000, REACT = 15000, REACT_AT_MOST = 30000, SETTLE = 1000, PAGE_SILENT = 7000;
const FILES = ['words.js', 'fields.js', 'page.js'];

// --- connection

let host = null, welcome = false, closed = null, trouble = null; // closed: why no answers are taken from here; trouble: why there is no connection

function browserName() {
  if (api.runtime.getURL('').startsWith('moz-')) return 'firefox';
  if (navigator.brave) return 'brave';
  const brands = (navigator.userAgentData?.brands ?? []).map(b => b.brand);
  return brands.includes('Microsoft Edge') ? 'edge' : brands.includes('Google Chrome') ? 'chrome' : 'chromium';
}

// The door of the tree: ajar while Yggdrasil is connected, grey and shut while it is not.
// One change at a time: the browser loads the images first, so a later call could be overtaken.
let icon = Promise.resolve();
function showIcon() {
  icon = icon.then(() => {
    const name = welcome ? 'icon' : 'off';
    return api.action.setIcon({ path: { 16: `${name}16.png`, 32: `${name}32.png`, 48: `${name}48.png` } });
  }).catch(() => {});
}

function connect() {
  if (host) return;
  let port;
  try { port = api.runtime.connectNative(HOST); } catch { trouble = 'no_host'; return tellPopups(); }
  host = port;
  port.onMessage.addListener(m => { if (host === port) receive(m).catch(() => {}); });
  port.onDisconnect.addListener(() => {
    void api.runtime.lastError; // read, so that the browser does not log it
    if (host !== port) return;
    if (!welcome) trouble ??= 'no_host';
    host = null; welcome = false;
    showIcon();
    for (const op of ops.values()) finish(op, 'ended');
    setApprovals([]);
    asked.clear();
  });
  send({ type: 'hello', protocol: PROTOCOL, role: 'browser', browser: browserName(), version: api.runtime.getManifest().version });
}
function send(m) { try { host?.postMessage(m); } catch { /* disconnected; the alarm connects again */ } }

async function receive(m) {
  switch (m?.type) {
    case 'welcome': welcome = true; showIcon(); trouble = null; closed = m.may_answer === false ? m.reason ?? 'remote_controlled' : null; tellPopups(); break;
    case 'ping': send({ type: 'pong' }); break;
    case 'find_tabs': await findTabs(m); break;
    case 'start': await start(m); break;
    case 'fill': fill(m); break;
    case 'end': if (ops.has(m.id)) finish(ops.get(m.id), 'ended'); break;
    case 'approvals': if (Array.isArray(m.items)) setApprovals(m.items); break;
    case 'rules': answerPopup(m); break;
    case 'error': failed(m); break;
  }
}

function failed(m) {
  if (asked.has(m.id)) return answerPopup(m);
  if (!welcome) { trouble = m.code; return tellPopups(); }
  if (['remote_controlled', 'terminal_only'].includes(m.code)) { closed = m.code; return tellPopups(); }
  // It names a question: the rule of an "Always allow" or "Never" was not saved.
  notice = `Your answer counts this once, but it could not be saved as a rule. ${m.message}`;
  tellPopups();
  if (!popups.size) notify('problem', notice);
}

// --- tabs

/** May we work on pages of this address? A pattern cannot name a port. */
async function hasAccess(url) {
  const u = parse(url);
  if (!u) return false;
  try { return await api.permissions.contains({ origins: [`${u.protocol}//${u.hostname}/*`] }); } catch { return false; }
}

async function findTabs({ id, url, tab_id, private_only }) {
  let reply = { match: 'none', tabs: [] };
  try {
    const tabs = await api.tabs.query({});
    reply = matchTabs(url, tabs, tab_id, private_only === true);
    if (reply.match === 'none' && parse(url) && !await hasAccess(url)) {
      // Addresses of such tabs are hidden from us. Naming one lets the daemon say what is wrong.
      const hidden = tabs.find(t => !t.url && (tab_id === undefined || t.id === tab_id));
      if (hidden) reply = { match: 'origin', tabs: [{ tab_id: hidden.id, origin: parse(url).origin, access: false }] };
    }
  } catch { /* answered as none */ }
  send({ type: 'tabs', id, match: reply.match, tabs: reply.tabs });
}

// --- sign-ins

/** id -> { id, tabId, origin, step, phase, port, doc, ... }; phases: probe, ask, filling, watch, ending */
const ops = new Map();
let ticking = 0;

async function start(m) {
  if (ops.has(m.id)) return;
  const op = {
    privateOnly: m.private_only === true,
    id: m.id, tabId: m.tab_id, origin: m.origin, step: 0, phase: 'probe', since: Date.now(), port: null, doc: 0, docOrigin: null, filledDoc: -1,
    given: new Set(), sending: [], values: [], filled: null, settling: false, needs: [], action: null, submitAt: 0, moved: Date.now(), route: 0, gone: false, loading: false,
    streak: { key: '', n: 0 }, injecting: 0, blocked: false, weak: null, waiter: null, unseen: false,
  };
  const busy = [...ops.values()].some(o => o.tabId === op.tabId);
  ops.set(op.id, op);
  if (busy) return finish(op, 'error', 'tab_busy');
  if (!isSafeOrigin(op.origin)) return finish(op, 'error', 'not_https');
  let tab = null;
  try { tab = await api.tabs.get(op.tabId); } catch { /* closed */ }
  if (op.phase !== 'probe') return;
  if (!tab) return finish(op, 'error', 'no_tab');
  if (op.privateOnly && tab.incognito !== true) return finish(op, 'error', 'private_tab_only');
  if (tab.discarded) return finish(op, 'error', 'tab_not_loaded'); // no script can run there, and loading it is not ours to decide
  if (!await hasAccess(op.origin)) return finish(op, 'error', 'no_site_access');
  if (op.phase !== 'probe') return;
  if (parse(tab.url)?.origin !== op.origin) return finish(op, 'error', 'no_tab');
  if (!ticking) ticking = setInterval(() => { for (const o of ops.values()) tick(o); }, CHECK);
  tick(op);
}

function tick(op) {
  const now = Date.now();
  if (op.phase === 'ending') return;
  if (op.phase === 'ask') return; // nothing is in the page; the daemon ends this when its time is up
  if (op.port) { try { op.port.postMessage({ t: 'check' }); } catch { /* onDisconnect follows */ } } else inject(op);
  if (op.phase === 'probe' && now - op.since > PROBE) {
    return op.given.size ? finish(op, 'failed', 'page_closed') : finish(op, 'error', op.blocked ? 'no_site_access' : op.unseen ? 'tab_hidden' : 'no_form');
  }
  if (op.phase === 'filling' && now - op.since > PAGE_SILENT) return finish(op, 'failed', 'unclear');
  if (op.phase === 'watch' && (now - Math.max(op.submitAt, op.moved) > REACT || now - op.submitAt > REACT_AT_MOST)) {
    return op.weak ? finish(op, op.weak.outcome, op.weak.reason) : finish(op, 'failed', 'unclear');
  }
}

function inject(op) {
  if (Date.now() - op.injecting < 2000) return;
  op.injecting = Date.now();
  api.scripting.executeScript({ target: { tabId: op.tabId, frameIds: [0] }, files: FILES, injectImmediately: true })
    .then(() => { op.blocked = false; }, () => { op.injecting = 0; op.blocked = true; });
}

/** A port belongs to one document, so what is sent through it cannot reach a page that replaced that document. */
function pageConnected(port) {
  const s = port.sender;
  const op = [...ops.values()].find(o => o.tabId === s?.tab?.id && !o.port && ['probe', 'watch'].includes(o.phase));
  if (!op || s.id !== api.runtime.id || s.frameId !== 0 || !s.origin || parse(s.url)?.origin !== s.origin) return port.disconnect();
  // Check the browser's sender on every document, including after a redirect.
  if (op.privateOnly && s.tab.incognito !== true) { port.disconnect(); return finish(op, 'error', 'private_tab_only'); }
  op.injecting = 0;
  if (op.step === 0 && s.origin !== op.origin) { port.disconnect(); return finish(op, 'error', 'no_tab'); }
  op.port = port; op.doc++; op.docOrigin = s.origin; op.moved = Date.now(); op.streak = { key: '', n: 0 }; op.route = 0; op.gone = false; op.weak = null;
  port.onMessage.addListener(m => { if (op.port === port) fromPage(op, m); });
  port.onDisconnect.addListener(() => {
    void api.runtime.lastError;
    if (op.port !== port) return;
    op.port = null;
    op.waiter?.({ ok: true });
    if (op.phase === 'filling' && op.settling) submitted(op); // the code sent itself, and this is the answer
    else if (op.phase === 'filling') finish(op, 'failed', 'page_closed');
  });
  if (op.phase !== 'ending') port.postMessage({ t: 'check' });
}

function fromPage(op, m) {
  if (m.t === 'cleared') return op.waiter?.(m);
  if (op.phase === 'ending') return;
  if (m.t === 'refused') return op.phase === 'watch' ? finish(op, 'failed', 'unclear') : finish(op, m.outcome, m.reason);
  if (m.t === 'stale' && op.phase === 'filling') return ask(op, { stale: true });
  if (m.t === 'settling') { op.settling = true; op.sending = m.filled; return; }
  if (m.t === 'pressed' && op.phase === 'filling') { op.sending = m.filled; return submitted(op); } // the page may have sent itself before all was typed
  if (m.t === 'seen' && op.phase === 'probe') return offered(op, m);
  if (m.t === 'seen' && op.phase === 'watch') return watched(op, m);
}

function submitted(op) {
  for (const n of op.sending) op.given.add(n);
  op.filled = [...op.sending];
  if (op.needs.includes('username')) op.given.add('username'); // an entry without one: asking again would not help
  op.settling = false;
  op.phase = 'watch'; op.submitAt = Date.now(); op.streak = { key: '', n: 0 }; op.weak = null;
}

/** The same thing seen twice in a row? */
function twice(op, key) {
  op.streak = op.streak.key === key ? { key, n: op.streak.n + 1 } : { key, n: 1 };
  return op.streak.n >= 2;
}

// Two different prompts can have the same verdict ("ask for the next form").
const formKey = m => [m.route, m.needs, m.action, m.sendable, m.codeBy];

function offered(op, m) {
  op.unseen = m.unseen.length > 0; // browsers stop animations in hidden tabs, so some forms never appear there
  const ready = m.ready === 'complete' || Date.now() - op.moved > 2500;
  const settled = twice(op, JSON.stringify([formKey(m), m.problem, m.waitsFor, !!m.captcha, m.codeish]));
  if (!ready || !settled) return;
  if (m.problem) return finish(op, 'error', m.problem);
  if (m.needs.length) {
    if (m.codeBy) return finish(op, 'needs_user', m.codeBy);
    return ask(op, { form: m });
  }
  // Called again while the site still waits for the user: saying "no form" would read as success.
  if (Date.now() - op.moved > 1500) {
    if (m.captcha) return finish(op, 'needs_user', 'captcha');
    if (m.waitsFor && !m.busy) return finish(op, 'needs_user', m.waitsFor);
    if (m.codeish && !m.busy) return finish(op, 'needs_user', 'unknown');
  }
}

function watched(op, m) {
  if (m.route !== op.route || m.gone !== op.gone) { op.route = m.route; op.gone = m.gone; op.moved = Date.now(); }
  const changed = op.doc !== op.filledDoc;
  const v = judge({ ...m, busy: m.busy || op.loading }, {
    given: op.given, changed, sameSite: looksSameSite(op.filledOrigin, op.docOrigin), age: Date.now() - op.submitAt,
  });
  op.weak = v?.weak ?? null;
  const settled = twice(op, JSON.stringify(v?.form ? [v, formKey(m)] : v));
  if (v?.soon && settled && !op.loading && Date.now() - Math.max(op.moved, op.submitAt) > QUIET) return finish(op, v.weak.outcome, v.weak.reason);
  if (!v || v.weak || !settled) return;
  if (Date.now() - op.moved < SETTLE && (changed || !v.form)) return;
  if (v.form) return ask(op, { form: m, rejected: v.rejected });
  finish(op, v.outcome, v.reason);
}

/** Reports what the page asks for and waits for "fill". */
function ask(op, { form, rejected = false, stale = false }) {
  if (form) {
    if (!isSafeOrigin(op.docOrigin)) return finish(op, op.step ? 'needs_user' : 'error', op.step ? 'other_site' : 'not_https');
    if (!isSafeOrigin(form.action)) return finish(op, 'error', 'cross_site_form');
    if (!form.sendable) return finish(op, 'error', 'no_submit');
    op.needs = form.needs; op.action = form.action;
  }
  op.phase = 'ask';
  op.step++;
  send({ type: 'form', id: op.id, step: op.step, origin: op.docOrigin, action_origin: op.action, needs: op.needs, rejected, ...(stale ? { stale: true } : op.filled && op.values.some(k => !op.filled.includes(k)) ? { filled: op.filled } : {}) }); // only if something is missing
  op.filled = null;
}

function fill(m) {
  const op = ops.get(m.id);
  if (!op || op.phase !== 'ask' || m.step !== op.step) return;
  if (!m.values || typeof m.values !== 'object' || !Object.entries(m.values).every(([k, v]) => op.needs.includes(k) && typeof v === 'string' && v)) return finish(op, 'error', 'bad_request');
  if (m.origin !== op.docOrigin) return finish(op, 'failed', 'page_closed');
  op.since = Date.now(); op.values = Object.keys(m.values);
  if (!op.port) { // the page was replaced while the daemon was busy: look again and ask anew
    op.filled = [];
    op.phase = 'probe'; op.streak = { key: '', n: 0 };
    return tick(op);
  }
  op.phase = 'filling'; op.settling = false; op.sending = [];
  op.filledDoc = op.doc; op.filledOrigin = op.docOrigin;
  try { op.port.postMessage({ t: 'fill', origin: m.origin, action: op.action, needs: op.needs, values: m.values, expires_at: m.expires_at }); } catch { finish(op, 'failed', 'page_closed'); }
}

const wait = ms => new Promise(r => setTimeout(r, ms));

/** Asks the page to empty its fields and to look again a moment later, because frameworks write old values back. */
async function wipe(op) {
  if (!op.port) return true; // the document is gone, and emptied its fields as it left
  const touched = op.filledDoc === op.doc;
  let good = 0;
  for (let round = 0; round < 6 && good < 2; round++) {
    if (round) await wait(100);
    if (!op.port) return true;
    const reply = await new Promise(resolve => {
      op.waiter = resolve;
      try { op.port.postMessage({ t: 'end' }); } catch { resolve({ ok: true }); }
      setTimeout(() => resolve(null), 700);
    });
    op.waiter = null;
    if (!reply) return !touched;
    good = reply.ok ? good + 1 : 0;
    if (!reply.touched && reply.ok) return true;
  }
  return good >= 2;
}

async function finish(op, outcome, reason) {
  if (op.phase === 'ending') return;
  op.phase = 'ending';
  const cleared = await wipe(op);
  ops.delete(op.id);
  if (!ops.size) { clearInterval(ticking); ticking = 0; }
  const port = op.port;
  op.port = null;
  try { port?.disconnect(); } catch { /* already gone */ }
  send({ type: 'done', id: op.id, outcome, ...(reason ? { reason } : {}), cleared });
  updateWhenQuiet();
}

const inTab = id => [...ops.values()].filter(o => o.tabId === id);
api.tabs.onRemoved.addListener(id => { for (const op of inTab(id)) op.step ? finish(op, 'failed', 'page_closed') : finish(op, 'error', 'no_tab'); });
api.tabs.onUpdated.addListener((id, change) => { if (change.status) for (const op of inTab(id)) op.loading = change.status === 'loading'; });

// --- questions

let approvals = [];
let notice = null; // shown until the next answer
const popups = new Set(), asked = new Map(); // request id -> the popup that sent it
let requests = 0;

function setApprovals(items) {
  const known = new Set(approvals.map(a => a.id));
  for (const a of approvals) if (!items.some(i => i.id === a.id)) api.notifications.clear(a.id).catch(() => {});
  approvals = items;
  api.action.setBadgeText({ text: items.length ? String(items.length) : '' }).catch(() => {});
  api.action.setBadgeBackgroundColor({ color: '#b3261e' }).catch(() => {});
  for (const a of items) {
    if (known.has(a.id)) continue;
    const agent = a.through ? `${a.agent} through ${a.through}` : a.agent;
    const message = a.use === 'command' ? `${agent} wants to use a key for ${a.site} in a command` : `${agent} wants to sign in to ${a.site}`;
    notify(a.id, `${message}. To answer, ${closed ? 'run "ygg approve" in a terminal' : 'click the Yggdrasil button in the toolbar, or run "ygg approve"'}.`);
  }
  tellPopups();
  updateWhenQuiet();
}
function notify(id, message) {
  try { api.notifications.create(id, { type: 'basic', iconUrl: api.runtime.getURL('icon128.png'), title: 'Yggdrasil', message }).catch(() => {}); } catch { /* switched off by the user */ }
}
api.notifications.onClicked.addListener(id => { api.notifications.clear(id).catch(() => {}); });

// Browser tools can open popup.html in a tab, or in a page nobody sees, and click there like a user. The real popup is in no
// tab, and the browser lists it as a popup.
async function isToolbarPopup() {
  for (let i = 0; i < 10; i++) {
    const open = await api.runtime.getContexts({ contextTypes: ['POPUP'] }).catch(() => null);
    if (open && open.length > popups.size) return true;
    await wait(100); // one that was just closed may still be in our list, or a new one not yet in the browser's
  }
  return false;
}
function refusePopup(port) { try { port.postMessage({ t: 'refused' }); port.disconnect(); } catch { /* closed */ } }

const state = () => ({ t: 'state', connected: welcome, trouble, closed, approvals, notice });
function tellPopups() { for (const p of popups) { try { p.postMessage(state()); } catch { popups.delete(p); } } }
function answerPopup(m) {
  const { port, draft } = asked.get(m.id) ?? {};
  asked.delete(m.id);
  if (['remote_controlled', 'terminal_only'].includes(m.code)) { closed = m.code; tellPopups(); }
  try { port?.postMessage(m.type === 'rules' ? { t: 'rules', draft, mode: m.mode, default: m.default, rules: m.rules } : { t: 'error', code: m.code, message: m.message }); } catch { /* closed */ }
}

async function popupConnected(port) {
  let gone = false;
  port.onDisconnect.addListener(() => { gone = true; popups.delete(port); });
  if (port.sender.tab || !await isToolbarPopup()) return refusePopup(port);
  if (gone) return;
  popups.add(port);
  port.onMessage.addListener(m => {
    if (m.t === 'answer') {
      notice = null;
      send({ type: 'answer', id: m.id, decision: m.decision, ...(m.account_id ? { account_id: m.account_id } : {}) });
    } else if (['get_rules', 'put_rule', 'delete_rule', 'sign_ins'].includes(m.t)) {
      if (!welcome) return;
      const id = 'r' + ++requests;
      asked.set(id, { port, draft: m.draft });
      send({ type: m.t, id, ...(m.t === 'sign_ins' ? { mode: m.mode } : {}), ...(m.rule ? { rule: m.rule } : {}) });
    }
  });
  connect();
  try { port.postMessage(state()); } catch { popups.delete(port); }
}

api.runtime.onConnect.addListener(port => {
  const s = port.sender;
  if (port.name === 'popup' && s?.id === api.runtime.id && s.url?.split(/[?#]/)[0] === api.runtime.getURL('popup.html')) popupConnected(port);
  else if (port.name === 'page') pageConnected(port);
  else port.disconnect();
});

// --- start

// An update would tear page.js out of a page it has filled and drop open questions, so it waits for a quiet moment.
let updating = false, updateTimer = 0;
const isQuiet = () => !ops.size && !approvals.length;
function updateWhenQuiet() {
  if (!updating || !isQuiet()) return;
  clearTimeout(updateTimer);
  updateTimer = setTimeout(() => { if (isQuiet()) api.runtime.reload(); }, 1000);
}
api.runtime.onUpdateAvailable.addListener(() => { updating = true; updateWhenQuiet(); });

api.runtime.onInstalled.addListener(connect);
api.runtime.onStartup.addListener(connect);
api.alarms.onAlarm.addListener(connect);
api.alarms.create('connect', { periodInMinutes: 1 });
showIcon();
connect();
