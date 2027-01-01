// Who may use the popup, checked with the extension as it is packaged. Runs last: these cases open tabs and windows.
import assert from 'node:assert/strict';
import { ended, form, PW, USER, WELCOME, clean } from './cases.mjs';
import { fixture, sleep, until } from './harness.mjs';

const cases = [];
const test = (name, fn) => cases.push([name, fn]);
export default cases;

const question = fixture('messages/approvals.json').message.items[0];
const ask = (b, ...items) => b.daemon.send({ type: 'approvals', items });
const sent = b => b.daemon.seen.filter(m => ['answer', 'get_rules', 'put_rule', 'delete_rule', 'sign_ins'].includes(m.type)).length;
const popups = async b => (await b.help('tabs', 'query', {})).filter(t => t.url.includes('/popup.html'));

const connects = `(() => { const port = (window.wrappedJSObject?.browser ?? globalThis.browser ?? chrome).runtime.connect({ name: 'popup' }); setTimeout(() => { port.postMessage({ t: 'answer', id: 'x', decision: 'allow_always' }); port.postMessage({ t: 'put_rule', rule: { agent: '*', site: '*', use: '*', action: 'allow' } }); port.postMessage({ t: 'get_rules' }); port.postMessage({ t: 'sign_ins', mode: 'allow' }); }, 700); return 1; })()`; // later, when somebody would be listening
const refused = p => until('the refusal', () => p.js(`document.getElementById('trouble').textContent.includes('toolbar')`));

for (const query of ['', '?window']) {
  test(`the popup opened as an ordinary tab (popup.html${query}) can do nothing`, async b => {
    const before = sent(b);
    ask(b, { ...question, id: 'x' });
    const p = await b.popup(query);
    try {
      await refused(p);
      await sleep(800);
      assert.equal(await p.js(`document.querySelectorAll('article').length`), 0);
      await p.js(connects); // as a tool could that speaks to our background directly
      await sleep(2200);
      assert.equal(sent(b), before);
    } finally { await p.close(); ask(b); }
  });
}

test('a click on the notification opens nothing', async b => {
  ask(b, { ...question, id: 'note' });
  await sleep(300);
  await b.events();
  await b.clickNotification('note');
  await sleep(1500);
  assert.deepEqual(await b.events(), []);
  assert.deepEqual(await popups(b), []);
  ask(b);
});

test('the popup of the toolbar button works, again and again', async b => {
  for (const n of [1, 2, 3]) {
    ask(b, { ...question, id: 'real' + n });
    const p = await b.toolbarPopup();
    await until('the question', () => p.js(`document.querySelectorAll('article').length === 1`));
    await sleep(450);
    const answer = b.daemon.next(m => m.type === 'answer', 8000, 'answer');
    await p.click(`[data-id=real${n}] [data-decision=refuse]`);
    assert.deepEqual(await answer, { type: 'answer', id: 'real' + n, decision: 'refuse' });
    await p.close();
  }
  ask(b);
});

test('the popup in a hidden page of the developer tools, which is in no tab either, can do nothing', async b => {
  if (b.kind !== 'chromium') return; // Firefox has no such pages
  const before = sent(b);
  ask(b, { ...question, id: 'x' });
  const p = await b.popup('', { hidden: true });
  await refused(p);
  await p.js(connects);
  await sleep(2200);
  assert.equal(sent(b), before);
  // Also not in the shadow of the real one.
  const real = await b.toolbarPopup();
  await until('the question', () => real.js(`document.querySelectorAll('article').length === 1`));
  await p.js(connects);
  await sleep(2200);
  assert.equal(sent(b), before);
  await real.close(); await p.close(); ask(b);
});

test('a form that waits for the tab to be shown: works after somebody showed it; invisible fields are not filled there either', async b => {
  const page = `<title>x</title><div id=box style="opacity:0">${form()}</div><script>const show = () => { if (!document.hidden) document.getElementById('box').style.opacity = 1; }; document.addEventListener('visibilitychange', show); show();</script>`;
  const mount = b.mount({ '/': page, '/never': form().replace('<form', '<form style="opacity:0"'), 'POST /in': WELCOME }), values = { username: USER, password: PW };
  const tab = await b.open(`${b.http}/${mount}/`);
  ended(await b.signIn(tab, { values }), 'error', 'tab_hidden');
  await b.help('tabs', 'update', tab, { active: true }); // what the agent does with its own tool
  ended(await b.signIn(tab, { values }), 'signed_in');
  assert.equal(b.posts(mount)[0].params.p, PW);
  await clean(b, tab);
  const never = await b.open(`${b.http}/${mount}/never`);
  await b.help('tabs', 'update', never, { active: true });
  ended(await b.signIn(never, { values }), 'error', 'no_form');
});

test('an update waits for open questions', async b => {
  if (b.kind !== 'chromium') return; // the event cannot be made in Firefox
  ask(b, { ...question, id: 'update' });
  await sleep(300);
  const old = b.daemon;
  await b.inWorker(`chrome.runtime.onUpdateAvailable.dispatch({ version: '9' })`);
  await sleep(2500);
  assert.equal(b.daemon, old);
  assert.equal(old.closed, false);
  ask(b);
  await until('the reload', () => old.closed, 8000);
});
