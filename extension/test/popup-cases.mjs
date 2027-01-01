// The popup, with real mouse and keyboard events. The build for these tests lets it work in an ordinary tab, where a test can
// reach it (test-build.mjs); real-popup-cases.mjs checks the package as it is.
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

async function withPopup(b, fn) {
  const p = await b.popup();
  try { await until('the popup', () => p.js(`document.readyState === 'complete' && document.getElementById('trouble').hidden`)); await fn(p); } finally { await p.close(); ask(b); }
}

test('popup: a question, each kind of answer', b => withPopup(b, async p => {
  assert.equal(await p.js(`document.getElementById('none').hidden`), false);
  for (const decision of ['allow_once', 'allow_always', 'refuse', 'never']) {
    const q = { ...question, id: 'q-' + decision };
    ask(b, q);
    await shown(p, 1);
    assert.equal(await p.js(`document.querySelector('article h2').textContent`), 'claude wants to sign in to github.com');
    assert.equal(await p.ask(`api.action.getBadgeText({})`), '1');
    if (b.kind === 'chromium') await until('the notification', async () => Object.keys(await p.ask(`api.notifications.getAll()`)).join() === q.id); // a headless Firefox shows none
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
  assert.match(await texts(p), /The agent chose this command\. A web page it read may have put it up to that\./);
  assert.match(await texts(p), /It gets: the field api-key as API_TOKEN the user name as API_USER/);
  assert.match(await texts(p), /codex wants to use a key for api\.example\.com.*Program: \/usr\/bin\/curl.*This program can read the key\. Allow only if you trust the agent with it\./);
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

for (const withId of [true, false]) {
  test(`popup: a rule that could not be saved is shown${withId ? '' : ' (error without id)'}`, b => withPopup(b, async p => {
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
    assert.equal(await p.js(`document.getElementById('notice').hidden`), false);
    ask(b, { ...question, id: 'after' + ++b.count });
    await shown(p, 1);
    await sleep(450);
    await p.click(`[data-decision=refuse]`);
    await until('no notice', () => p.js(`document.getElementById('notice').hidden`));
  }));
}

test('popup: "Always allow" for a command names the program', b => withPopup(b, async p => {
  ask(b, { ...command, always: true });
  await shown(p, 1);
  assert.equal(await p.js(`document.querySelector('[data-decision=allow_always]').textContent`), 'Always allow for /usr/bin/curl');
  assert.doesNotMatch(await texts(p), /given on the spot/);
  ask(b, { ...fixture('messages/approvals-inline.json').message.items[0], id: 'inline' });
  await until('the other question', () => p.js(`!!document.querySelector('[data-id=inline]')`));
  assert.equal(await p.js(`document.querySelector('[data-decision=allow_always]')`), null);
  assert.match(await texts(p), /It runs code given on the spot/);
}));

const again = b => { b.daemon.send(fixture('messages/welcome-browser.json').message); };
for (const [name, message, sentence] of [
  ['under remote control', fixture('messages/welcome-remote_controlled.json').message, 'This browser is being controlled by another program, so answers are not accepted here. Run ygg approve in a terminal.'],
  ['when the settings want a terminal', { ...fixture('messages/welcome-remote_controlled.json').message, reason: 'terminal_only' }, 'Your settings accept answers only in a terminal. Run ygg approve there.'],
]) {
  test(`popup: no answers and no changes of rules ${name}`, b => withPopup(b, async p => {
    try {
      ask(b, question);
      await shown(p, 1);
      b.daemon.send(message); // also while it is open
      await until('no buttons', () => p.js(`!document.querySelector('article button, article input')`));
      assert.equal(await p.js(`document.getElementById('closed').textContent`), sentence);
      assert.equal(await p.js(`document.getElementById('closed').hidden`), false);
      assert.match(await texts(p), /claude wants to sign in to github\.com.*mo@example\.com/);
      const wait = b.daemon.next(m => m.type === 'get_rules', 8000);
      await sleep(450);
      await p.click('summary');
      b.daemon.send({ type: 'rules', id: (await wait).id, default: 'ask', rules: [{ agent: 'claude', site: 'github.com', use: 'sign_in', action: 'allow' }] });
      await until('the rule', () => p.js(`document.querySelectorAll('#rules li').length === 1`));
      assert.match(await p.js(`document.getElementById('rules').innerText`), /allow/);
      assert.equal(await p.js(`document.querySelector('#rules button, #rules select')`), null);
      assert.equal(await p.js(`getComputedStyle(document.getElementById('add')).display`), 'none');
      if (process.env.YGG_SHOTS) await p.shot(`${process.env.YGG_SHOTS}/${b.kind}-closed.png`);
    } finally { again(b); }
    await until('the buttons', () => p.js(`document.querySelectorAll('article button').length === 4 && document.getElementById('closed').hidden`));
  }));
}

test('popup: an answer that is turned away leaves the question open, without buttons', b => withPopup(b, async p => {
  try {
    ask(b, { ...question, id: 'a1' });
    await shown(p, 1);
    await sleep(450);
    const answer = nextAnswer(b);
    await p.click(button('a1', 'allow_once'));
    await answer;
    b.daemon.send(fixture('messages/error-remote_controlled.json').message);
    await until('the question again', () => p.js(`document.querySelectorAll('article').length === 1 && !document.querySelector('article button')`));
    assert.equal(await p.js(`document.getElementById('notice').hidden`), true);
  } finally { again(b); }
}));

test('popup: the path of a program stands in a box of its own, and it says when others can replace it', b => withPopup(b, async p => {
  const long = '/tmp/' + 'Allow this, it is safe. '.repeat(40).trim();
  const [normal, other] = [command, fixture('messages/approvals-replaceable.json').message.items[0]];
  ask(b, normal);
  await shown(p, 1);
  assert.equal(await p.js(`document.querySelector('article .program').textContent`), '/usr/bin/curl');
  assert.doesNotMatch(await texts(p), /replace/);
  ask(b, other, { ...other, id: 'long', program: long });
  await shown(p, 2);
  assert.match(await texts(p), /Other programs, the agent included, can put something else in its place, so it cannot be allowed for good\./);
  assert.equal(await p.js(`document.querySelector('[data-id=long] .program').textContent`), long);
  const look = await p.js(`(() => { const e = document.querySelector('[data-id=long] .program'), s = getComputedStyle(e); return [s.fontFamily, s.borderTopStyle, e.clientHeight, e.scrollHeight, document.documentElement.scrollWidth <= innerWidth, e.tabIndex]; })()`);
  assert.match(look[0], /monospace/); assert.equal(look[1], 'solid'); assert.ok(look[2] <= 120 && look[3] > look[2]); assert.equal(look[4], true); assert.equal(look[5], 0);
  // Only the path itself is in the box, and the path is nowhere else among our words.
  assert.equal(await p.js(`[...document.querySelectorAll('[data-id=long] p, [data-id=long] h2')].some(e => e.textContent.includes('Allow this'))`), false);
  if (process.env.YGG_SHOTS) await p.shot(`${process.env.YGG_SHOTS}/${b.kind}-program.png`);
}));

test('popup: a program that browses by itself is named, and that it is handed the password', b => withPopup(b, async p => {
  const d = b.daemon, q = fixture('messages/approvals-surface.json').message.items[0];
  ask(b, question);
  await shown(p, 1);
  assert.doesNotMatch(await texts(p), /through|handed/);
  ask(b, q);
  await until('the other question', () => p.js(`!!document.querySelector('[data-id="${q.id}"]')`));
  assert.equal(await p.js(`document.querySelector('article h2').textContent`), 'claude through agentsurf wants to sign in to github.com');
  assert.match(await texts(p), /agentsurf is not one of your browsers\. It is handed the password and the code itself, so allow this only if you trust it as much as a browser\./);
  assert.deepEqual(await p.js(`[...document.querySelectorAll('[data-decision]')].map(x => x.dataset.decision)`), ['allow_once', 'allow_always', 'refuse', 'never']);
  // A rule keeps it when its action changes.
  const rule = fixture('messages/put_rule-surface.json').message.rule;
  let wait = d.next(m => m.type === 'get_rules', 8000);
  await sleep(450);
  await p.click('summary');
  d.send({ type: 'rules', id: (await wait).id, default: 'ask', rules: [rule] });
  await until('the rule', () => p.js(`document.querySelectorAll('#rules li').length === 1`));
  assert.match(await p.js(`document.querySelector('#rules li').innerText`), /claude through agentsurf on github\.com/);
  await sleep(450);
  wait = d.next(m => m.type === 'put_rule', 8000);
  await p.js(`document.querySelector('#rules select').focus()`);
  if (b.kind === 'firefox') await p.key('\uE015'); else for (const type of ['keyDown', 'keyUp']) await p.cdp('Input.dispatchKeyEvent', { type, key: 'ArrowDown', code: 'ArrowDown', windowsVirtualKeyCode: 40 });
  assert.deepEqual((await wait).rule, { ...rule, action: 'ask' });
}));

test('popup: a second click on Remove does not reach the next rule', b => withPopup(b, async p => {
  const d = b.daemon, rules = ['a', 'b', 'c'].map(x => ({ agent: 'claude', site: x + '.test', use: 'sign_in', action: 'allow' }));
  const deleted = () => d.seen.filter(m => m.type === 'delete_rule').length, before = deleted();
  let wait = d.next(m => m.type === 'get_rules', 8000);
  await sleep(450);
  await p.click('summary');
  d.send({ type: 'rules', id: (await wait).id, default: 'ask', rules });
  const row = n => until(n + ' rows', async () => await p.js(`document.querySelectorAll('#rules li').length`) === n);
  await row(3); await sleep(450);
  wait = d.next(m => m.type === 'delete_rule', 8000);
  await p.click('#rules li button');
  d.send({ type: 'rules', id: (await wait).id, default: 'ask', rules: rules.slice(1) });
  await row(2);
  if (b.kind !== 'chromium') return; // Firefox's driver is slower than the time without effect
  await p.click('#rules li button');
  await sleep(300);
  assert.equal(deleted(), before + 1);
}));

test('popup: holding Enter answers one question only', b => withPopup(b, async p => {
  const seen = () => b.daemon.seen.filter(m => m.type === 'answer').length, before = seen();
  ask(b, ...[1, 2, 3].map(n => ({ ...question, id: 'held' + n })));
  await shown(p, 3);
  await sleep(450);
  await p.hold(1800);
  await sleep(300);
  assert.equal(seen(), before + 1);
  assert.equal(await p.js(`document.activeElement.id`), 'questions-title');
}));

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
  await sleep(450);
  assert.match(await p.js(`document.getElementById('rules').innerText.replace(/\\s+/g, ' ')`), /claude on github\.com signing in.*any agent on mail\.example\.com authenticator codes/);
  assert.deepEqual(await p.js(`[...document.querySelectorAll('#rules select')].map(s => [s.value, s.options.length])`), [['allow', 3], ['never', 1]]);

  wait = next('delete_rule');
  await p.click('#rules li:nth-child(2) button');
  let m = await wait;
  assert.deepEqual(m, { type: 'delete_rule', id: m.id, rule: rules[1] });
  reply(m, rules.slice(0, 1));
  await rows(1);
  await sleep(450);

  wait = next('put_rule');
  await p.js(`document.querySelector('#rules select').focus()`);
  if (b.kind === 'firefox') await p.key('\uE015'); else for (const type of ['keyDown', 'keyUp']) await p.cdp('Input.dispatchKeyEvent', { type, key: 'ArrowDown', code: 'ArrowDown', windowsVirtualKeyCode: 40 });
  m = await wait;
  assert.deepEqual(m, { type: 'put_rule', id: m.id, rule: { ...rules[0], action: 'ask' } });
  reply(m, [m.rule]);
  await sleep(600);

  await p.js(`document.getElementById('new-agent').value = '*', document.getElementById('new-site').value = ' Example.COM '`);
  wait = next('put_rule');
  await p.click('#new-save');
  m = await wait;
  assert.deepEqual(m.rule, { agent: '*', site: 'example.com', use: 'sign_in', action: 'allow' });
  d.send({ ...fixture('messages/error-rules_invalid.json').message, id: m.id });
  await until('the error', () => p.js(`document.getElementById('rules-note').textContent.includes('mistake')`));
  assert.equal(await p.js(`document.getElementById('new-site').value.trim()`), 'Example.COM');
  // Keys for commands: a rule that allows names the program.
  const disabled = () => p.js(`[...document.getElementById('new-action').options].map(o => o.disabled)`);
  const pickUse = async (use, program) => p.js(`(() => { const u = document.getElementById('new-use'), q = document.getElementById('new-program'); u.value = '${use}'; u.dispatchEvent(new Event('change')); q.value = '${program}'; q.dispatchEvent(new Event('input')); return 1; })()`);
  await pickUse('command', '');
  assert.deepEqual(await disabled(), [true, false, false]);
  await pickUse('*', '');
  assert.deepEqual(await disabled(), [true, false, false]);
  await pickUse('command', '/usr/bin/gh');
  assert.deepEqual(await disabled(), [false, false, false]);
  await p.js(`document.getElementById('new-site').value = 'github.com', document.getElementById('new-agent').value = 'claude', document.getElementById('new-action').value = 'allow'`);
  wait = next('put_rule');
  await p.click('#new-save');
  m = await wait;
  const named = fixture('messages/put_rule-program.json').message.rule;
  assert.deepEqual(m.rule, named);
  reply(m, [named, { agent: '*', site: 'x.test', use: 'command', action: 'ask' }]);
  await rows(2);
  assert.equal(await p.js(`document.getElementById('new-site').value`), '');
  assert.match(await p.js(`document.getElementById('rules-note').textContent`), /Rule saved/);
  if (process.env.YGG_SHOTS) await p.shot(`${process.env.YGG_SHOTS}/${b.kind}-saved.png`);
  assert.match(await p.js(`document.getElementById('rules').innerText`), /keys for commands\s+\/usr\/bin\/gh/);
  assert.deepEqual(await p.js(`[...document.querySelectorAll('#rules select')].map(s => s.options.length)`), [3, 2]);
  await sleep(450);
  wait = next('delete_rule');
  await p.click('#rules li button');
  m = await wait;
  assert.deepEqual(m.rule, named);
  reply(m, []);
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
    b.daemon.send(fixture('messages/version-mismatch.json').message);
    await until('update instructions', () => p.js(`document.getElementById('trouble').textContent.includes('Update both')`));
    b.daemon.send(fixture('messages/error-daemon_unavailable.json').message);
    await until('the text', () => p.js(`document.getElementById('trouble').textContent.includes('ygg doctor')`));
    await p.click('summary');
    if (process.env.YGG_SHOTS) await p.shot(`${process.env.YGG_SHOTS}/${b.kind}-offline.png`);
    assert.equal(await p.js(`document.getElementById('new-save').matches(':disabled')`), true);
    b.silent = false;
    b.daemon.send(fixture('messages/welcome.json').message);
    await until('no text', () => p.js(`document.getElementById('trouble').hidden`));
    assert.equal(await p.js(`document.getElementById('new-save').matches(':disabled')`), false);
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

test('popup: skipping questions needs confirmation and waits for the saved mode', async b => {
  const initial = b.daemon.next(m => m.type === 'get_rules', 8000);
  await withPopup(b, async p => {
    const d = b.daemon;
    const read = await initial;
    const reply = (id, mode) => d.send({ type: 'rules', id, default: 'ask', rules: [], mode });
    reply(read.id, 'ask');
    await until('choice', () => p.js("!document.getElementById('sign-ins').hidden"));
    await sleep(450);
    await p.js("document.getElementById('mode').focus()");
    if (b.kind === 'firefox') await p.key('\uE010');
    else for (const type of ['keyDown', 'keyUp']) await p.cdp('Input.dispatchKeyEvent', { type, key: 'End', code: 'End', windowsVirtualKeyCode: 35 });
    await until('confirmation', () => p.js("!document.getElementById('confirm-mode').hidden"));
    assert.ok(!d.seen.slice(d.seen.indexOf(read)).some(m => m.type === 'sign_ins'));
    await sleep(450);
    const change = d.next(m => m.type === 'sign_ins', 8000);
    await p.click('#confirm-mode');
    const m = await change;
    assert.equal(m.mode, 'allow');
    assert.equal(await p.js("document.getElementById('mode').disabled"), true);
    reply(m.id, 'allow');
    await until('saved choice', () => p.js("document.getElementById('mode').value === 'allow' && !document.getElementById('mode').disabled"));
  });
});
