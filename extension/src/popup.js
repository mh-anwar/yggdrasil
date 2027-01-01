// The questions and the rules. Names of entries and sites are only ever set as text.
const api = globalThis.browser ?? globalThis.chrome;
const $ = id => document.getElementById(id);
const GUARD = 400; // ms without effect after the page moved under the pointer

const TROUBLE = {
  no_host: 'Yggdrasil is not connected. Install the program and run "ygg install".',
  daemon_unavailable: 'Yggdrasil could not start. Run ygg doctor in a terminal to check the installation.',
  version_mismatch: 'Update both Yggdrasil and its browser extension so their versions match.',
};
const CLOSED = {
  remote_controlled: 'This browser is being controlled by another program, so answers are not accepted here. Run ygg approve in a terminal.',
  terminal_only: 'Your settings accept answers only in a terminal. Run ygg approve there.',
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
/** Paths are picked by the agent, so they never stand among our own words. */
const path = s => make('div', { class: 'program', tabindex: 0, role: 'textbox', 'aria-readonly': 'true', 'aria-label': 'Path of the program' }, s);

let port, movedAt = 0;
// A key that is held down must not answer one question after the other.
addEventListener('keydown', e => { if (e.repeat && ['Enter', ' '].includes(e.key)) e.preventDefault(); }, true);
/** Only what the user does counts, and only once the page has stood still. */
function press(el, type, act) {
  el.addEventListener(type, e => { if (e.isTrusted && performance.now() - movedAt > GUARD) act(); });
  return el;
}

// --- questions
/** An agent may come through a program that browses by itself. */
const who = x => [name(x.agent === '*' ? 'any agent' : x.agent), ...(x.through ? [' through ', name(x.through)] : [])];
const cards = new Map(), answered = new Set();
let latest = [], closed = null; // the last list from the daemon; why no answers are taken from here

function card(q) {
  const command = q.use === 'command', several = q.accounts.length > 1, one = q.accounts[0];
  let account = several ? null : one?.id;
  const title = [...who(q), command ? ' wants to use a key for ' : ' wants to sign in to ', name(q.site)];
  const label = a => [name(a.account || a.name || 'no user name'), a.account && a.name ? make('span', { class: 'quiet' }, ' (', name(a.name), ')') : ''];
  const always = q.always !== false;
  const allow = [['allow_once', 'Allow once', 'main'], ...(always ? [['allow_always', command ? make('span', null, 'Always allow for ', make('code', null, q.program)) : 'Always allow', '']] : [])];
  const buttons = [...allow, ['refuse', 'Not now', ''], ['never', 'Never', 'never']].map(([decision, text, cls]) => {
    const b = make('button', { class: cls || undefined, 'data-decision': decision }, text);
    b.disabled = several && decision.startsWith('allow');
    return press(b, 'click', () => {
      port.postMessage({ t: 'answer', id: q.id, decision, ...(decision.startsWith('allow') && account ? { account_id: account } : {}) });
      answered.add(q.id);
      $('notice').hidden = true;
      show(latest);
      $('questions-title').focus();
    });
  });
  const accounts = several && !closed
    ? make('fieldset', null, make('legend', null, 'Which account?'), ...q.accounts.map(a => {
      const radio = make('input', { type: 'radio', name: 'account-' + q.id });
      radio.addEventListener('change', () => { account = a.id; for (const b of buttons) b.disabled = false; });
      return make('label', null, radio, make('span', null, ...label(a)));
    }))
    : make('div', null, ...q.accounts.map(a => make('p', null, 'Account: ', ...label(a))));
  const what = { password: () => make('strong', { class: 'password' }, 'the login password'), username: () => 'the user name' };
  const keys = (command && q.keys) || [];
  const wanted = keys.length ? [make('p', null, 'It gets:'), make('ul', { class: 'keys' }, ...keys.map(k => make('li', null, what[k.field]?.() ?? make('span', null, 'the field ', name(k.field)), ' as ', name(k.variable))))] : [];
  const program = command ? [...wanted, make('p', null, 'Program:'), path(q.program), make('p', null, 'The agent chose this command. A web page it read may have put it up to that.'), make('p', null, 'This program can read the key. Allow only if you trust the agent with it.')] : [];
  const why = [
    ...(q.inline ? ['It runs code given on the spot, so it cannot be allowed for good.'] : []),
    ...(q.replaceable ? ['Other programs, the agent included, can put something else in its place, so it cannot be allowed for good.'] : []),
  ];
  if (!always && !why.length) why.push('Another rule asks every time, or this address is shared by many owners, so it cannot be allowed for good.');
  const surface = q.through ? [make('p', null, name(q.through), ' is not one of your browsers. It is handed the password and the code itself, so allow this only if you trust it as much as a browser.')] : [];
  const h = make('h2', { id: 'title-' + q.id }, ...title);
  return { q, el: make('article', { 'aria-labelledby': h.id, 'data-id': q.id }, h, accounts, ...surface, ...program, ...why.map(t => make('p', { class: 'quiet' }, t)), closed ? '' : make('div', { class: 'answers' }, ...buttons)) };
}

function show(list) {
  $('closed').textContent = CLOSED[closed] ?? '';
  $('closed').hidden = !closed;
  $('add').hidden = !!closed;
  const open = list.filter(q => !answered.has(q.id));
  let moved = false;
  for (const [id, c] of cards) if (!open.some(q => q.id === id)) { c.el.remove(); cards.delete(id); moved = true; }
  for (const q of open) if (!cards.has(q.id)) { const c = card(q); cards.set(q.id, c); $('questions').append(c.el); moved = true; } // at the end: nothing shifts
  if (!moved) return;
  movedAt = performance.now();
  $('none').hidden = open.length > 0;
  if (!document.activeElement || document.activeElement === document.body) $('questions').querySelector('input, button:enabled')?.focus();
}

// --- rules
const askRules = () => port.postMessage({ t: 'get_rules' });
const put = rule => port.postMessage({ t: 'put_rule', rule });

/** Codes can only be kept back, and a key may only be allowed for a named program. */
const actionsFor = r => (r.use === 'code' ? ['never'] : r.use === '*' || (r.use === 'command' && !r.program) ? ['ask', 'never'] : ['allow', 'ask', 'never']);

let draft = 0;
$('add').addEventListener('input', () => draft++);

let currentMode;
addEventListener('focus', () => { if (currentMode && !$('mode').disabled) askRules(); });
function showMode(mode, pending = false) {
  currentMode = mode;
  $('sign-ins').hidden = !mode;
  $('mode').disabled = !!closed || pending;
  $('mode').value = pending ? 'allow' : mode;
  $('confirm-mode').hidden = $('cancel-mode').hidden = !pending;
  $('mode-note').textContent = pending
    ? 'Any agent can sign in to saved sites, including sensitive accounts. This stays on after restart.'
    : mode === 'allow'
      ? 'Any agent can sign in to saved sites. Ask and never rules still apply. KeePassXC may still ask.'
      : mode === 'check' ? 'Claude checks ordinary sign-ins until Yggdrasil stops.'
      : 'Rules still apply. For “Ask only when unsure”, run ygg auto check in your terminal.';
}
function changeMode(mode) {
  showMode(currentMode);
  $('mode').disabled = true;
  port.postMessage({ t: 'sign_ins', mode });
}
$('mode').addEventListener('change', e => {
  if (!e.isTrusted || closed || performance.now() - movedAt <= GUARD) return showMode(currentMode);
  if ($('mode').value === 'allow') {
    showMode(currentMode, true);
    movedAt = performance.now();
  } else changeMode('ask');
});
press($('confirm-mode'), 'click', () => changeMode('allow'));
press($('cancel-mode'), 'click', () => showMode(currentMode));

function showRules({ rules, default: other, draft: saved, mode }) {
  showMode(other === 'never' && mode !== 'allow' ? undefined : mode);
  if (saved === draft) $('new-site').value = '';
  movedAt = performance.now();
  const fallback = mode === 'allow' ? 'Without a rule, browser sign-ins are allowed. Other requests still ask.'
    : mode === 'check' ? 'Claude checks sign-ins without a rule. Commands still ask.'
    : `Everything without a rule: ${other === 'never' ? 'never' : 'ask'}.`;
  $('rules-note').textContent = (saved === undefined ? '' : 'Rule saved. ') + fallback;
  $('rules').replaceChildren(...rules.map(r => {
    const use = USES[r.use] ?? r.use, what = `${r.agent}${r.through ? ' through ' + r.through : ''}, ${r.site}, ${use}${r.program ? ', ' + r.program : ''}`;
    const select = make('select', { 'aria-label': 'Answer for ' + what }, ...actionsFor(r).map(a => make('option', { value: a, selected: a === r.action }, a)));
    press(select, 'change', () => put({ ...r, action: select.value }));
    const remove = press(make('button', { 'aria-label': 'Remove the rule for ' + what }, 'Remove'), 'click', () => port.postMessage({ t: 'delete_rule', rule: r }));
    return make('li', null, make('span', null, ...who(r), ' on ', name(r.site === '*' ? 'any site' : r.site), make('span', { class: 'quiet' }, use), r.program ? path(r.program) : ''), ...(closed ? [make('span', null, r.action)] : [select, remove]));
  }));
}
$('rules-box').addEventListener('toggle', () => { if ($('rules-box').open) askRules(); });
const newRule = () => {
  const use = $('new-use').value, program = $('new-program').value.trim();
  return { agent: $('new-agent').value.trim(), site: $('new-site').value.trim().toLowerCase(), use, ...(use === 'command' && program ? { program } : {}), action: $('new-action').value };
};
function limitNewRule() {
  const rule = newRule(), actions = actionsFor(rule);
  $('new-program').parentNode.hidden = rule.use !== 'command';
  for (const o of $('new-action').options) o.disabled = !actions.includes(o.value);
  if (!actions.includes(rule.action)) $('new-action').value = actions[0];
}
for (const [id, type] of [['new-use', 'change'], ['new-program', 'input']]) $(id).addEventListener(type, limitNewRule);
limitNewRule();
press($('new-save'), 'click', () => {
  const rule = newRule();
  if (!rule.site || !rule.agent) { $('rules-note').textContent = 'Please enter an agent and a site.'; return; }
  port.postMessage({ t: 'put_rule', rule, draft });
});

// --- access to sites
const everywhere = { origins: api.runtime.getManifest().host_permissions };
const checkAccess = async () => { $('access').hidden = await api.permissions.contains(everywhere).catch(() => true); };
$('grant').addEventListener('click', () => { api.permissions.request(everywhere).then(checkAccess, () => {}); });
checkAccess();

// --- connection
function rulesAvailable(connected) {
  if (connected && $('add').disabled) $('rules-note').textContent = '';
  $('add').disabled = !connected;
  if (!connected) {
    showMode(undefined);
    $('rules').replaceChildren();
    $('rules-note').textContent = 'Reconnect to Yggdrasil to view or change rules.';
  }
}

function open() {
  rulesAvailable(false);
  port = api.runtime.connect({ name: 'popup' });
  let refused = false;
  port.onMessage.addListener(m => {
    if (m.t === 'refused') {
      refused = true;
      $('trouble').textContent = 'This page works only from the toolbar button of the browser.';
      $('trouble').hidden = false;
      for (const el of document.querySelectorAll('section, details')) el.hidden = true;
    } else if (m.t === 'state') {
      $('trouble').textContent = m.connected ? '' : TROUBLE[m.trouble] ?? 'Connecting…';
      $('trouble').hidden = m.connected;
      rulesAvailable(m.connected);
      if (m.connected && !currentMode) askRules();
      if (m.closed !== closed) { // every card is made anew, with or without buttons
        closed = m.closed;
        answered.clear();
        for (const c of cards.values()) c.el.remove();
        cards.clear();
        showMode(currentMode);
        if ($('rules-box').open) askRules();
      }
      $('notice').textContent = m.notice ?? '';
      $('notice').hidden = !m.notice;
      show(latest = m.approvals);
    } else if (m.t === 'rules') showRules(m);
    else if (m.t === 'error') {
      $('rules-note').textContent = m.message;
      $('notice').textContent = m.message;
      $('notice').hidden = false;
      if (m.code === 'rules_invalid') showMode(undefined);
      else askRules();
    }
  });
  port.onDisconnect.addListener(() => {
    if (refused) return;
    rulesAvailable(false);
    setTimeout(open, 500);
  });
}
open();
