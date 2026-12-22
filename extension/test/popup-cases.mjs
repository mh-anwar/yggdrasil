// The popup, with real mouse and keyboard events. Runs last: opening it changes tabs.
import assert from 'node:assert/strict';
import { fixture, sleep, until } from './harness.mjs';

const cases = [];
const test = (name, fn) => cases.push([name, fn]);
export default cases;

const question = fixture('messages/approvals.json').message.items[0], command = fixture('messages/approvals-command.json').message.items[0];
const EVIL = '<img src=x onerror="window.hacked=1"><b>bold</b>\u202Egnp.exe';
const ask = (b, ...items) => b.daemon.send({ type: 'approvals', items });
const nextAnswer = b => b.daemon.next(m => m.type === 'answer', 8000, 'answer');
const texts = p => p.js(`document.getElementById('questions').innerText.replace(/\\s+/g, ' ')`);
const button = (id, d) => `[data-id="${id}"] [data-decision="${d}"]`;
const shown = (p, n) => until(`${n} questions`, async () => await p.js(`document.querySelectorAll('article').length`) === n);

async function withPopup(b, fn, query) {
  const p = await b.popup(query);
  try { await until('the popup', () => p.js(`document.readyState === 'complete' && document.getElementById('trouble').hidden`)); await fn(p); } finally { await p.close(); ask(b); }
}

test('popup: a question, each kind of answer', b => withPopup(b, async p => {
  assert.equal(await p.js(`document.getElementById('none').hidden`), false);
  for (const decision of ['allow_once', 'allow_always', 'refuse', 'never']) {
    const q = { ...question, id: 'q-' + decision };
    ask(b, q);
    await shown(p, 1);
    assert.equal(await p.js(`document.querySelector('article h2').textContent`), 'claude wants to sign in to github.com');
    const [text, notes] = await p.ask(`Promise.all([api.action.getBadgeText({}), api.notifications.getAll()])`);
    assert.equal(text, '1');
    if (b.kind === 'chromium') assert.deepEqual(Object.keys(notes), [q.id]); // a headless Firefox shows none
    assert.match(await texts(p), /claude wants to sign in to github\.com.*mo@example\.com.*GitHub/);
    await sleep(450);
    const answer = nextAnswer(b);
    await p.click(button(q.id, decision));
    assert.deepEqual(await answer, { type: 'answer', id: q.id, decision, ...(decision.startsWith('allow') ? { account_id: question.accounts[0].id } : {}) });
    await shown(p, 0);
    ask(b);
  }
}));

test('popup: a command says what it may do', b => withPopup(b, async p => {
  ask(b, command);
  await shown(p, 1);
  assert.match(await texts(p), /It gets: the field api-key as API_TOKEN the user name as API_USER/);
  assert.match(await texts(p), /codex wants to use a key for api\.example\.com.*Program: curl.*This program can read the key\. Allow only if you trust the agent with it\./);
}));

test('popup: a command says which fields it gets, and the login password stands out', b => withPopup(b, async p => {
  ask(b, { ...command, keys: [{ variable: 'GH_TOKEN', field: 'api-key' }, { variable: 'PW', field: 'password' }, { variable: 'U', field: 'username' }, { variable: EVIL, field: EVIL }] });
  await shown(p, 1);
  assert.deepEqual((await p.js(`[...document.querySelectorAll('.keys li')].map(l => l.textContent)`)).slice(0, 3), ['the field api-key as GH_TOKEN', 'the login password as PW', 'the user name as U']);
  assert.equal(await p.js(`document.querySelectorAll('.keys img, .keys b').length`), 0);
  assert.deepEqual(await p.js(`[...document.querySelectorAll('.keys strong')].map(s => s.textContent)`), ['the login password']);
  assert.notEqual(await p.js(`getComputedStyle(document.querySelector('.keys strong')).color`), await p.js(`getComputedStyle(document.body).color`));
  if (process.env.YGG_SHOTS) { ask(b, { ...command, id: 'pic', always: false, keys: [{ variable: 'GH_TOKEN', field: 'password' }, { variable: 'K', field: 'api-key' }] }); await shown(p, 1); await sleep(100); await p.shot(`${process.env.YGG_SHOTS}/${b.kind}-keys.png`); }
}));

test('popup: no "Always allow" where another rule would override it', b => withPopup(b, async p => {
  const buttons = () => p.js(`[...document.querySelectorAll('[data-decision]')].map(x => x.dataset.decision)`);
  ask(b, { ...question, always: false });
  await shown(p, 1);
  assert.deepEqual(await buttons(), ['allow_once', 'refuse', 'never']);
  assert.match(await texts(p), /Another rule asks every time/);
  for (const [id, always] of [['yes', { always: true }], ['missing', {}]]) {
    ask(b, { ...question, id, ...always });
    await until('the other question', () => p.js(`!!document.querySelector('[data-id=${id}]')`));
    assert.deepEqual(await buttons(), ['allow_once', 'allow_always', 'refuse', 'never']);
    assert.doesNotMatch(await texts(p), /Another rule/);
  }
}));

for (const query of ['', '?window']) for (const withId of [true, false]) {
  test(`popup: a rule that could not be saved is shown${query && ', the small window stays open'}${withId ? '' : ' (error without id)'}`, b => withPopup(b, async p => {
    const q = { ...question, id: 'save' + ++b.count };
    ask(b, q);
    await shown(p, 1);
    await sleep(450);
    const answer = nextAnswer(b);
    await p.click(button(q.id, 'allow_always'));
    await answer;
    ask(b);
    b.daemon.send({ ...fixture('messages/error-rule_not_saved.json').message, id: withId ? q.id : undefined });
    await until('the notice', () => p.js(`!document.getElementById('notice').hidden && document.getElementById('notice').textContent.includes('could not be saved as a rule. Something went wrong')`));
    await sleep(query ? 2000 : 0);
    assert.equal(await p.js(`document.getElementById('notice').hidden`), false);
    ask(b, { ...question, id: 'after' + ++b.count });
    await shown(p, 1);
    await sleep(450);
    await p.click(`[data-decision=refuse]`);
    await until('no notice', () => p.js(`document.getElementById('notice').hidden`));
  }, query));
}

test('popup: several accounts, one has to be picked', b => withPopup(b, async p => {
  const q = { ...question, id: 'many', accounts: [question.accounts[0], { id: 'keepassxc:2', account: 'work@example.com', name: 'GitHub work' }] };
  ask(b, q);
  await shown(p, 1);
  assert.deepEqual(await p.js(`[...document.querySelectorAll('[data-decision]')].map(x => x.disabled)`), [true, true, false, false]);
  await sleep(450);
  await p.click(`[data-id=many] label:nth-of-type(2) input`);
  const answer = nextAnswer(b);
  await p.click(button('many', 'allow_once'));
  assert.deepEqual(await answer, { type: 'answer', id: 'many', decision: 'allow_once', account_id: 'keepassxc:2' });
}));

test('popup: keyboard only', b => withPopup(b, async p => {
  ask(b, { ...question, id: 'keys' });
  await shown(p, 1);
  assert.equal(await p.js(`document.activeElement.dataset.decision`), 'allow_once');
  await sleep(450);
  await p.key(b.kind === 'firefox' ? '\uE004' : 'Tab'); await p.key(b.kind === 'firefox' ? '\uE004' : 'Tab');
  assert.equal(await p.js(`document.activeElement.dataset.decision`), 'refuse');
  const answer = nextAnswer(b);
  await p.key(b.kind === 'firefox' ? '\uE007' : 'Enter');
  assert.deepEqual(await answer, { type: 'answer', id: 'keys', decision: 'refuse' });
}));

test('popup: names are shown as text, never as markup', b => withPopup(b, async p => {
  ask(b, { ...command, id: 'evil', site: EVIL, program: EVIL, accounts: [{ id: 'x', account: EVIL, name: EVIL }] });
  await shown(p, 1);
  await sleep(300);
  assert.equal(await p.js(`document.querySelectorAll('#questions img, #questions b').length`), 0);
  assert.ok((await p.js(`document.getElementById('questions').textContent`)).includes(EVIL));
}));

test('popup: a script cannot answer, and neither can a click right after the page moved', b => withPopup(b, async p => {
  const seen = () => b.daemon.seen.filter(m => m.type === 'answer').length, before = seen();
  ask(b, { ...question, id: 'one' }, { ...question, id: 'two' });
  await shown(p, 2);
  await sleep(450);
  await p.js(`document.querySelectorAll('button[data-decision]').forEach(x => x.click())`);
  await sleep(300);
  assert.equal(seen(), before);
  await p.js(`window.addEventListener('mousedown', () => {}, { once: true })`);
  ask(b, { ...question, id: 'two' }); // the first one is gone, the second one moves up under the pointer
  await shown(p, 1);
  if (b.kind === 'chromium') { // fast enough only there
    await p.click(button('two', 'allow_always'));
    await sleep(200);
    assert.equal(seen(), before);
  }
}));

test('popup: rules are listed, changed, removed and added', b => withPopup(b, async p => {
  const d = b.daemon, rules = [{ agent: 'claude', site: 'github.com', use: 'sign_in', action: 'allow' }, { agent: '*', site: 'mail.example.com', use: 'code', action: 'never' }];
  const next = type => d.next(m => m.type === type, 8000, type);
  const reply = (m, list) => d.send({ type: 'rules', id: m.id, default: 'ask', rules: list });
  const rows = n => until(`${n} rules`, async () => await p.js(`document.querySelectorAll('#rules li').length`) === n);
  let wait = next('get_rules');
  await sleep(450);
  await p.click('summary');
  reply(await wait, rules);
  await rows(2);
  assert.match(await p.js(`document.getElementById('rules').innerText.replace(/\\s+/g, ' ')`), /claude on github\.com signing in.*any agent on mail\.example\.com authenticator codes/);
  assert.deepEqual(await p.js(`[...document.querySelectorAll('#rules select')].map(s => [s.value, s.options.length])`), [['allow', 3], ['never', 1]]);

  wait = next('delete_rule');
  await p.click('#rules li:nth-child(2) button');
  let m = await wait;
  assert.deepEqual(m, { type: 'delete_rule', id: m.id, rule: rules[1] });
  reply(m, rules.slice(0, 1));
  await rows(1);

  wait = next('put_rule');
  await p.js(`document.querySelector('#rules select').focus()`);
  if (b.kind === 'firefox') await p.key('\uE015'); else for (const type of ['keyDown', 'keyUp']) await p.cdp('Input.dispatchKeyEvent', { type, key: 'ArrowDown', code: 'ArrowDown', windowsVirtualKeyCode: 40 });
  m = await wait;
  assert.deepEqual(m, { type: 'put_rule', id: m.id, rule: { ...rules[0], action: 'ask' } });
  reply(m, [m.rule]);

  await p.js(`document.getElementById('new-agent').value = '*', document.getElementById('new-site').value = ' Example.COM '`);
  wait = next('put_rule');
  await p.click('#new-save');
  m = await wait;
  assert.deepEqual(m.rule, { agent: '*', site: 'example.com', use: 'sign_in', action: 'allow' });
  d.send({ ...fixture('messages/error-rules_invalid.json').message, id: m.id });
  await until('the error', () => p.js(`document.getElementById('rules-note').textContent.includes('mistake')`));
  if (process.env.YGG_SHOTS) await p.shot(`${process.env.YGG_SHOTS}/${b.kind}-rules.png`);
}));

test('popup: looks, for a person to judge (YGG_SHOTS=folder)', b => withPopup(b, async p => {
  ask(b, { ...question, accounts: [question.accounts[0], { id: 'keepassxc:2', account: 'work@example.com', name: 'GitHub work' }] }, command);
  await shown(p, 2);
  const wide = await p.js(`[document.documentElement.scrollWidth, innerWidth]`);
  assert.ok(wide[0] <= wide[1]);
  assert.match(await p.js(`getComputedStyle(document.body).fontFamily`), /system-ui/);
  if (!process.env.YGG_SHOTS) return;
  await p.shot(`${process.env.YGG_SHOTS}/${b.kind}.png`);
  if (p.cdp) { await p.cdp('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value: 'dark' }] }); await p.shot(`${process.env.YGG_SHOTS}/${b.kind}-dark.png`); }
}));

test('popup: dark and light have readable colours', b => b.kind !== 'chromium' || withPopup(b, async p => {
  ask(b, question);
  await shown(p, 1);
  for (const value of ['light', 'dark']) {
    await p.cdp('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value }] });
    const pairs = await p.js(`[['body', 'color', 'body'], ['.quiet', 'color', 'body'], ['.main', 'color', '.main'], ['.never', 'color', 'body']].map(([a, k, on]) => { const c = document.createElement('canvas').getContext('2d', { willReadFrequently: true }); const rgb = v => { c.fillStyle = v; c.fillRect(0, 0, 1, 1); return [...c.getImageData(0, 0, 1, 1).data].slice(0, 3); }; return [a, rgb(getComputedStyle(document.querySelector(a))[k]), rgb(getComputedStyle(document.querySelector(on)).backgroundColor)]; })`);
    const light = c => { const [r, g, v] = c.map(x => { x /= 255; return x <= 0.04045 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4; }); return 0.2126 * r + 0.7152 * g + 0.0722 * v; };
    for (const [what, a, c] of pairs) { const [x, y] = [light(a), light(c)].sort((m, n) => n - m); assert.ok((x + 0.05) / (y + 0.05) >= 4.5, `${value} ${what} ${a} ${c}`); }
  }
}));

test('popup: says so when the program is missing', async b => {
  b.silent = true;
  const old = b.daemon;
  process.kill(old.pid, 'SIGKILL');
  await until('the old connection to close', () => old.closed);
  const p = await b.popup();
  try {
    await until('a new connection', () => b.daemon !== old && b.daemon.seen.length);
    b.daemon.send(fixture('messages/error-daemon_unavailable.json').message);
    await until('the text', () => p.js(`document.getElementById('trouble').textContent === 'Yggdrasil could not start.'`));
    b.silent = false;
    b.daemon.send(fixture('messages/welcome.json').message);
    await until('no text', () => p.js(`document.getElementById('trouble').hidden`));
  } finally { b.silent = false; await p.close(); }
});

// Last, because the extension is gone afterwards.
test('the extension stops while a page is filled: the page empties itself', async b => {
  const mount = b.mount({ '/': '<title>x</title><form method=post action=in><input name=u autocomplete=username><input name=p type=password><button disabled>Sign in</button></form>' }), tab = await b.open(`${b.http}/${mount}/`);
  b.signIn(tab, { values: { username: 'mo', password: 'test-Passw0rd' } }).catch(() => {});
  await until('the value', () => b.eval(tab, 'document.forms[0].p.value !== ""'));
  await b.kill();
  await until('an empty field', () => b.eval(tab, 'document.forms[0].p.value === ""'), 1500);
});
