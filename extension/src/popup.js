// The questions and the rules. Names of entries and sites are only ever set as text.
const api = globalThis.browser ?? globalThis.chrome;
const $ = id => document.getElementById(id);
const inWindow = location.search === '?window';
const GUARD = 400; // ms without effect after the page moved under the pointer

const TROUBLE = {
  no_host: 'Yggdrasil is not connected. Install the program and run "ygg install".',
  daemon_unavailable: 'Yggdrasil could not start.',
  version_mismatch: 'The program and this extension speak different versions. Please update Yggdrasil.',
};
const USES = { sign_in: 'signing in', command: 'keys for commands', code: 'authenticator codes', '*': 'everything' };

/** make('p', {class: 'x'}, 'text', node): strings become text, never markup. */
function make(tag, attributes, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attributes ?? {})) if (v !== undefined && v !== false) el.setAttribute(k, v === true ? '' : v);
  el.append(...children.map(c => (typeof c === 'object' ? c : String(c))));
  return el;
}
const name = s => make('bdi', null, s);

let port, movedAt = 0;
/** Only what the user does counts, and only once the page has stood still. */
function press(el, type, act) {
  el.addEventListener(type, e => { if (e.isTrusted && performance.now() - movedAt > GUARD) act(); });
  return el;
}

// --- questions
const cards = new Map(), answered = new Set();
let latest = [], closing = 0; // the last list from the daemon; the timer that closes the small window

function card(q) {
  const command = q.use === 'command', several = q.accounts.length > 1, one = q.accounts[0];
  let account = several ? null : one?.id;
  const title = command ? ['', name(q.agent), ' wants to use a key for ', name(q.site)] : ['', name(q.agent), ' wants to sign in to ', name(q.site)];
  const label = a => [name(a.account || a.name || 'no user name'), a.account && a.name ? make('span', { class: 'quiet' }, ' (', name(a.name), ')') : ''];
  const always = q.always !== false;
  const allow = [['allow_once', 'Allow once', 'main'], ...(always ? [['allow_always', 'Always allow', '']] : [])];
  const buttons = [...allow, ['refuse', 'Not now', ''], ['never', 'Never', 'never']].map(([decision, text, cls]) => {
    const b = make('button', { class: cls || undefined, 'data-decision': decision }, text);
    b.disabled = several && decision.startsWith('allow');
    return press(b, 'click', () => {
      port.postMessage({ t: 'answer', id: q.id, decision, ...(decision.startsWith('allow') && account ? { account_id: account } : {}) });
      answered.add(q.id);
      $('notice').hidden = true;
      show(latest);
    });
  });
  const accounts = several
    ? make('fieldset', null, make('legend', null, 'Which account?'), ...q.accounts.map(a => {
      const radio = make('input', { type: 'radio', name: 'account-' + q.id });
      radio.addEventListener('change', () => { account = a.id; for (const b of buttons) b.disabled = false; });
      return make('label', null, radio, make('span', null, ...label(a)));
    }))
    : one ? make('p', null, 'Account: ', ...label(one)) : '';
  const what = { password: () => make('strong', { class: 'password' }, 'the login password'), username: () => 'the user name' };
  const keys = (command && q.keys) || [];
  const wanted = keys.length ? [make('p', null, 'It gets:'), make('ul', { class: 'keys' }, ...keys.map(k => make('li', null, what[k.field]?.() ?? make('span', null, 'the field ', name(k.field)), ' as ', name(k.variable))))] : [];
  const program = command ? [...wanted, make('p', null, 'Program: ', name(q.program)), make('p', null, 'This program can read the key. Allow only if you trust the agent with it.')] : [];
  const h = make('h2', { id: 'title-' + q.id }, ...title);
  return { q, el: make('article', { 'aria-labelledby': h.id, 'data-id': q.id }, h, accounts, ...program, ...(always ? [] : [make('p', { class: 'quiet' }, 'Another rule asks every time, or this address is shared by many owners, so it cannot be allowed for good.')]), make('div', { class: 'answers' }, ...buttons)) };
}

function show(list) {
  const open = list.filter(q => !answered.has(q.id));
  let moved = false;
  for (const [id, c] of cards) if (!open.some(q => q.id === id)) { c.el.remove(); cards.delete(id); moved = true; }
  for (const q of open) if (!cards.has(q.id)) { const c = card(q); cards.set(q.id, c); $('questions').append(c.el); moved = true; } // at the end: nothing shifts
  if (!moved) return;
  movedAt = performance.now();
  $('none').hidden = open.length > 0;
  clearTimeout(closing);
  // Not at once: the daemon may still say that a rule could not be saved.
  if (!open.length && inWindow && answered.size) closing = setTimeout(() => window.close(), 1500);
  if (!document.activeElement || document.activeElement === document.body) $('questions').querySelector('input, button:enabled')?.focus();
}

// --- rules
const askRules = () => port.postMessage({ t: 'get_rules' });
const put = rule => port.postMessage({ t: 'put_rule', rule });

function showRules({ rules, default: other }) {
  $('rules-note').textContent = `Everything without a rule: ${other === 'never' ? 'never' : 'ask'}.`;
  $('rules').replaceChildren(...rules.map(r => {
    const what = `${r.agent}, ${r.site}, ${USES[r.use] ?? r.use}`;
    const select = make('select', { 'aria-label': 'Answer for ' + what }, ...(r.use === 'code' ? ['never'] : ['allow', 'ask', 'never']).map(a => make('option', { value: a, selected: a === r.action }, a)));
    press(select, 'change', () => put({ agent: r.agent, site: r.site, use: r.use, action: select.value }));
    const remove = press(make('button', { 'aria-label': 'Remove the rule for ' + what }, 'Remove'), 'click', () => port.postMessage({ t: 'delete_rule', rule: r }));
    return make('li', null, make('span', null, name(r.agent === '*' ? 'any agent' : r.agent), ' on ', name(r.site === '*' ? 'any site' : r.site), make('span', { class: 'quiet' }, USES[r.use] ?? r.use)), select, remove);
  }));
}
$('rules-box').addEventListener('toggle', () => { if ($('rules-box').open) askRules(); });
$('new-use').addEventListener('change', () => {
  const code = $('new-use').value === 'code'; // codes can only be kept back
  for (const o of $('new-action').options) o.disabled = code && o.value !== 'never';
  if (code) $('new-action').value = 'never';
});
press($('new-save'), 'click', () => {
  const site = $('new-site').value.trim().toLowerCase(), agent = $('new-agent').value.trim();
  if (!site || !agent) { $('rules-note').textContent = 'Please enter an agent and a site.'; return; }
  put({ agent, site, use: $('new-use').value, action: $('new-action').value });
  $('new-site').value = '';
});

// --- access to sites
const everywhere = { origins: api.runtime.getManifest().host_permissions };
const checkAccess = async () => { $('access').hidden = await api.permissions.contains(everywhere).catch(() => true); };
$('grant').addEventListener('click', () => { api.permissions.request(everywhere).then(checkAccess, () => {}); });
checkAccess();

// --- connection
function open() {
  port = api.runtime.connect({ name: 'popup' });
  port.onMessage.addListener(m => {
    if (m.t === 'state') {
      $('trouble').textContent = m.connected ? '' : TROUBLE[m.trouble] ?? 'Connecting…';
      $('trouble').hidden = m.connected;
      if (m.connected && $('rules-box').open && !$('rules').childElementCount) askRules();
      for (const id of m.unsaved) answered.delete(id); // if it is still open, it has to be answered again
      $('notice').textContent = m.notice ?? '';
      $('notice').hidden = !m.notice;
      show(latest = m.approvals);
      if (m.notice) clearTimeout(closing);
    } else if (m.t === 'rules') showRules(m);
    else if (m.t === 'error') { $('rules-note').textContent = m.message; if (m.code !== 'rules_invalid') askRules(); }
  });
  port.onDisconnect.addListener(() => setTimeout(open, 500)); // the background was restarted
}
open();
