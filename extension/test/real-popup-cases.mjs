// Who may use the popup, checked with the extension as it is packaged. Runs last: these cases open tabs and windows.
import assert from 'node:assert/strict';
import { fixture, sleep, until } from './harness.mjs';

const cases = [];
const test = (name, fn) => cases.push([name, fn]);
export default cases;

const question = fixture('messages/approvals.json').message.items[0];
const ask = (b, ...items) => b.daemon.send({ type: 'approvals', items });
const sent = b => b.daemon.seen.filter(m => ['answer', 'get_rules', 'put_rule', 'delete_rule'].includes(m.type)).length;
const popups = async b => (await b.help('tabs', 'query', {})).filter(t => t.url.includes('/popup.html'));

for (const query of ['', '?window']) {
  test(`the popup opened as an ordinary tab (popup.html${query}) can do nothing`, async b => {
    const before = sent(b);
    ask(b, { ...question, id: 'tab' + query.length });
    const p = await b.popup(query);
    try {
      await until('the refusal', () => p.js(`document.getElementById('trouble').textContent.includes('toolbar')`));
      await sleep(800);
      assert.equal(await p.js(`document.querySelectorAll('article').length`), 0);
      // As a tool could that speaks to our background directly.
      await p.js(`(() => { const port = (window.wrappedJSObject?.browser ?? globalThis.browser ?? chrome).runtime.connect({ name: 'popup' }); port.postMessage({ t: 'answer', id: 'tab${query.length}', decision: 'allow_always' }); port.postMessage({ t: 'put_rule', rule: { agent: '*', site: '*', use: '*', action: 'allow' } }); port.postMessage({ t: 'get_rules' }); return 1; })()`);
      await sleep(500);
      assert.equal(sent(b), before);
    } finally { await p.close(); ask(b); }
  });
}

test('a click on the notification opens one window that works, once, for answers only, and closes', async b => {
  ask(b, { ...question, id: 'note' });
  await sleep(300);
  await b.clickNotification('note');
  const tab = await until('the window', async () => (await popups(b))[0]);
  const p = await b.attach(tab);
  await until('the question', () => p.js(`document.querySelectorAll('article').length === 1`));
  assert.equal(await p.js(`document.getElementById('rules-box').hidden`), true);
  const before = sent(b);
  await p.js(`(() => { const port = (window.wrappedJSObject?.browser ?? globalThis.browser ?? chrome).runtime.connect({ name: 'popup' }); port.postMessage({ t: 'answer', id: 'note', decision: 'allow_always' }); return 1; })()`); // the permission is used up
  await sleep(400);
  assert.equal(sent(b), before);
  const other = await b.popup('?window');
  await until('the refusal', () => other.js(`document.getElementById('trouble').textContent.includes('toolbar')`));
  await other.close();
  const q = await b.attach(tab), answer = b.daemon.next(m => m.type === 'answer', 8000, 'answer');
  await q.click('[data-id=note] [data-decision=allow_once]');
  assert.equal((await answer).decision, 'allow_once');
  ask(b);
  await until('the window to close', async () => !(await popups(b)).length, 5000);
  await b.detach();
});

test('the popup of the toolbar button works', async b => {
  if (b.kind !== 'chromium') return; // Firefox gives a test no way into its popup panel
  ask(b, { ...question, id: 'real' });
  const p = await b.toolbarPopup();
  await until('the question', () => p.js(`document.querySelectorAll('article').length === 1`));
  await sleep(450);
  const answer = b.daemon.next(m => m.type === 'answer', 8000, 'answer');
  await p.click('[data-id=real] [data-decision=refuse]');
  assert.deepEqual(await answer, { type: 'answer', id: 'real', decision: 'refuse' });
  await p.close();
  ask(b);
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
