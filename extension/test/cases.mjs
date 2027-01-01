// What the extension does in a real browser, played against the fake daemon of harness.mjs.
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { FIXTURES, fixture, sleep, until } from './harness.mjs';

export const USER = 'mo@example.com', PW = 'test-Passw0rd "é" <&>+%', CODE = '492039', CODE2 = '118204', STEAM = 'R7K2M';
export { form, WELCOME, clean, ended };
export const SECRETS = [PW, CODE, CODE2, STEAM, '48210377'];
const login = { username: USER, password: PW };

const form = (action = 'in', extra = '') => `<title>Login</title><form method=post action="${action}"><input name=q placeholder=Search><label>User name <input name=u autocomplete=username></label><input name=p type=password>${extra}<button>Sign in</button></form>`;
const codeForm = (text = 'Enter the code from your authenticator app', field = '<input name=code autocomplete=one-time-code>') => `<title>Code</title><form method=post action=code><p>${text}</p>${field}<button>Verify</button></form>`;
const WELCOME = '<title>Home</title><h1>Welcome in</h1><a href=x>Your things</a>';
/** Remembers how a page was sent, for scripted forms. */
const SENDER = `const send = (what, body) => fetch(what, { method: 'POST', headers: { 'content-type': 'application/x-www-form-urlencoded' }, body: new URLSearchParams(body) }).then(r => r.text());`;

/** Every input of the page, also in frames and in shadow roots the page saved as window.roots. */
const VALUES = `(() => { const docs = [document, ...(window.roots || [])], out = []; for (const f of document.querySelectorAll('iframe')) try { docs.push(f.contentDocument); } catch {}
  for (const d of docs.filter(Boolean)) { for (const i of d.querySelectorAll('input')) out.push(i.value, i.getAttribute('value') || ''); out.push((d.documentElement || d).outerHTML || d.innerHTML); } return out; })()`;

async function clean(b, tab, back = 0) {
  const look = async where => { for (const v of await b.eval(tab, VALUES)) for (const s of SECRETS) assert.ok(!v.includes(s), `a secret is left in the page (${where})`); };
  await look('now');
  for (let i = 0; i < back; i++) {
    if (await b.eval(tab, 'history.length') < 2) return; // Firefox puts the next page in the place of a written one
    await b.eval(tab, 'window.here = 1, setTimeout(() => history.back()), 0');
    await until('going back', async () => await b.eval(tab, 'window.here !== 1'));
    await until('the end of loading', async () => await b.eval(tab, 'document.readyState === "complete"'), 3000).catch(() => {}); // Firefox never finishes a written page
    await sleep(100);
    await look('after Back');
  }
}
function ended(r, outcome, reason) {
  assert.deepEqual(r.done, { type: 'done', id: r.done.id, outcome, ...(reason ? { reason } : {}), cleared: true });
}
const needs = r => r.forms.map(f => f.needs.join('+') + (f.rejected ? '!' : '') + (f.stale ? '~' : ''));

/** One tab, one page set, one sign-in. */
async function run(b, pages, options = {}, start = '') {
  const mount = b.mount(pages), base = options.base ?? b.http, url = `${base}/${mount}/${start}`;
  const tab = await b.open(url);
  const r = await b.signIn(tab, { values: login, origin: base, ...options });
  return { ...r, mount, tab, url, posts: b.posts(mount) };
}

const cases = [];
const test = (name, fn) => cases.push([name, fn]);
export default cases;

// --- the usual forms

test('normal form', async b => {
  const r = await run(b, { '/': form(), 'POST /in': WELCOME });
  ended(r, 'signed_in');
  assert.deepEqual(r.forms, [{ type: 'form', id: r.done.id, step: 1, origin: b.http, action_origin: b.http, needs: ['username', 'password'], rejected: false }]);
  assert.equal(r.posts.length, 1);
  assert.deepEqual(r.posts[0].params, { q: '', u: USER, p: PW });
  await clean(b, r.tab, 1);
});

test('normal form: empty again before the click has returned to anybody', async b => {
  const mount = b.mount({ '/': form() + `<script>document.forms[0].addEventListener('submit', () => { queueMicrotask(() => report('micro')); setTimeout(() => report('task')); });
    const seen = {}; const report = n => { seen[n] = document.forms[0].p.value; localStorage.seen = JSON.stringify(seen); }; localStorage.removeItem('seen');</script>`, 'POST /in': async () => { await sleep(400); return WELCOME; } });
  const tab = await b.open(`${b.http}/${mount}/`);
  ended(await b.signIn(tab, { values: login }), 'signed_in');
  const seen = await b.eval(tab, 'JSON.parse(localStorage.seen)');
  assert.ok(!seen.task); // Firefox gives a page that is leaving no further task
  assert.equal(b.posts(mount)[0].params.p, PW);
  await b.eval(tab, 'localStorage.clear()');
});

const scripted = (after, wait = 0) => `<title>App</title><div id=app><form><input name=u autocomplete=username><input name=p type=password autocomplete=current-password><button>Log in</button></form></div><script>${SENDER}
  const f = document.forms[0]; f.onsubmit = async e => { e.preventDefault(); await new Promise(r => setTimeout(r, ${wait})); const got = await send('in', { u: f.u.value, p: f.p.value }); ${after} };</script>`;

test('scripted form', async b => {
  const r = await run(b, { '/': scripted(`app.innerHTML = '<h1>Welcome in</h1><p>Your things'; history.pushState({}, '', 'home');`), 'POST /in': 'ok' });
  ended(r, 'signed_in');
  assert.deepEqual(r.posts.map(p => p.params), [{ u: USER, p: PW }]);
  await clean(b, r.tab);
});

test('scripted form that reads the fields a second later', async b => {
  const r = await run(b, { '/': scripted(`app.innerHTML = '<h1>Welcome in</h1><p>Your things';`, 1200), 'POST /in': 'ok' });
  ended(r, 'signed_in');
  assert.deepEqual(r.posts.map(p => p.params), [{ u: USER, p: PW }]);
});

test('scripted form that never answers: emptied after 5 s, unclear after 15 s', async b => {
  const mount = b.mount({ '/': scripted('', 60000) });
  const tab = await b.open(`${b.http}/${mount}/`), t0 = Date.now(), running = b.signIn(tab, { values: login });
  await until('the value', () => b.eval(tab, 'f.p.value !== ""'));
  await until('an empty field', () => b.eval(tab, 'f.p.value === ""'), 8000);
  assert.ok(Date.now() - t0 > 4500 && Date.now() - t0 < 9000);
  ended(await running, 'failed', 'unclear');
  await clean(b, tab);
});

test('scripted form, wrong password', async b => {
  const r = await run(b, { '/': scripted(`f.insertAdjacentHTML('afterbegin', '<div role=alert>Wrong user name or password</div>');`), 'POST /in': 'no' });
  ended(r, 'failed', 'rejected');
  assert.equal(r.posts.length, 1);
  await clean(b, r.tab);
});

test('user name, password and code on three pages', async b => {
  const r = await run(b, {
    '/': '<title>1</title><form method=post action=two><input type=email name=u id=identifier><button>Next</button></form>',
    'POST /two': '<title>2</title><form method=post action=three><p>mo</p><input type=password name=p><button>Next</button></form>',
    'POST /three': codeForm(), 'POST /code': WELCOME,
  }, { codes: [CODE] });
  ended(r, 'signed_in');
  assert.deepEqual(needs(r), ['username', 'password', 'code']);
  assert.deepEqual(r.forms.map(f => f.step), [1, 2, 3]);
  assert.deepEqual(r.posts.map(p => p.params), [{ u: USER }, { p: PW }, { code: CODE }]);
  await clean(b, r.tab, 2);
});

test('password and code on the same page', async b => {
  const r = await run(b, { '/': form('in', '<label>Authenticator code <input name=otp maxlength=6></label>'), 'POST /in': WELCOME }, { codes: [CODE] });
  ended(r, 'signed_in');
  assert.deepEqual(needs(r), ['username+password+code']);
  assert.deepEqual(r.posts[0].params, { q: '', u: USER, p: PW, otp: CODE });
  await clean(b, r.tab, 1);
});

// --- codes

const boxes = n => '<input name=d maxlength=1 size=1 inputmode=numeric>'.repeat(n);
for (const [name, fields] of [
  ['numeric field with only the nearby instruction', '<input inputmode=numeric name=pin>'],
  ['masked numeric field with only the nearby instruction', '<input type=password inputmode=numeric name=pin>'],
  ['full-length autocomplete on first box', '<input name=d autocomplete=one-time-code maxlength=6>' + boxes(5)],
  ['labelled split inputs without a length', Array.from({ length: 6 }, (_, i) => `<input name=d aria-label="Verification code digit ${i + 1} of 6" inputmode=numeric>`).join('')],
]) {
  test(`authenticator: next page, ${name}`, async b => {
    const r = await run(b, { '/': form(), 'POST /in': codeForm(undefined, fields), 'POST /code': WELCOME }, { codes: [CODE] });
    ended(r, 'signed_in');
    assert.deepEqual(needs(r), ['username+password', 'code']);
    assert.equal(r.posts.length, 2);
    assert.ok(r.posts[1].all.map(x => x[1]).join('') === CODE);
    await clean(b, r.tab, 2);
  });
}

for (const [name, page, reason] of [
  ['push prompt with code box', codeForm('Approve this sign-in in your authenticator app'), 'push'],
  ['recovery code', codeForm('Enter your recovery code'), 'unknown'],
  ['email in field description', codeForm('Verification', '<input aria-describedby=delivery name=code>') + '<input type=search><span id=delivery>We sent a code by email</span>', 'email_code'],
  ['SMS in the placeholder', codeForm('Verification', '<input name=code placeholder="SMS code">'), 'text_message'],
  ['unclear full-width field', codeForm(undefined, '<input name=pin>'), 'unknown'],
  ['unsupported split fields', codeForm('Enter your authenticator code', '<input maxlength=2><input maxlength=2><input maxlength=2>'), 'unknown'],
]) {
  test(`authenticator: human fallback for ${name}`, async b => {
    const r = await run(b, { '/': form(), 'POST /in': page, 'POST /code': WELCOME }, { codes: [CODE] });
    ended(r, 'needs_user', reason);
    assert.deepEqual(needs(r), ['username+password']);
    assert.equal(r.posts.length, 1);
    await clean(b, r.tab);
  });
}

test('authenticator: delivery changed during approval', async b => {
  const mount = b.mount({ '/': codeForm() + '<script>window.touched = false; document.oninput = () => touched = true</script>', 'POST /code': WELCOME });
  const tab = await b.open(`${b.http}/${mount}/`);
  const r = await b.signIn(tab, { codes: [CODE], onForm: async () => {
    await b.eval(tab, `document.querySelector('p').textContent = 'We sent the code by SMS'`);
  } });
  ended(r, 'needs_user', 'text_message');
  assert.equal(b.posts(mount).length, 0);
  assert.equal(await b.eval(tab, 'touched'), false);
  await clean(b, tab);
});

test('authenticator: delivery changed by focus before typing', async b => {
  const r = await run(b, { '/': codeForm() + `<script>
    window.touched = false; document.oninput = () => touched = true;
    document.querySelector('input').onfocus = () => document.querySelector('p').textContent = 'We sent a code by email';
  </script>`, 'POST /code': WELCOME }, { codes: [CODE] });
  ended(r, 'needs_user', 'email_code');
  assert.equal(r.posts.length, 0);
  assert.equal(await b.eval(r.tab, 'touched'), false);
  await clean(b, r.tab);
});

test('authenticator: retrying an unsupported code step still needs a person', async b => {
  const r = await run(b, { '/': codeForm('Enter your authenticator code', '<input maxlength=2><input maxlength=2><input maxlength=2>') });
  ended(r, 'needs_user', 'unknown');
  assert.equal(r.forms.length, 0);
  assert.equal(r.posts.length, 0);
});

for (const [n, code] of [[6, CODE], [8, '48210377']]) {
  test(`${n} boxes`, async b => {
    const r = await run(b, { '/': codeForm(undefined, boxes(n)), 'POST /code': WELCOME }, { codes: [code] });
    ended(r, 'signed_in');
    assert.deepEqual(r.posts.map(p => p.all.map(x => x[1]).join('')), [code]);
    await clean(b, r.tab, 1);
  });
}
test('six boxes for a code of eight: nothing is filled', async b => {
  const r = await run(b, { '/': codeForm(undefined, boxes(6)), 'POST /code': WELCOME }, { codes: ['48210377'] });
  ended(r, 'needs_user', 'unknown');
  assert.equal(r.posts.length, 0);
  await clean(b, r.tab);
});
test('a field too short for the code: nothing is filled', async b => {
  const r = await run(b, { '/': codeForm(undefined, '<input name=code maxlength=6>'), 'POST /code': WELCOME }, { codes: ['48210377'] });
  ended(r, 'needs_user', 'unknown');
  assert.equal(r.posts.length, 0);
});
test('Steam code', async b => {
  const r = await run(b, { '/': codeForm(undefined, '<input name=code maxlength=5>'), 'POST /code': WELCOME }, { codes: [STEAM] });
  ended(r, 'signed_in');
  assert.equal(r.posts[0].params.code, STEAM);
  await clean(b, r.tab, 1);
});

/** Controlled the way React does it: a tracker on each element, one state, rendering in a promise job, the value also as attribute. */
const REACTISH = `
  const track = el => { const p = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value'); let last = el.value;
    Object.defineProperty(el, 'value', { configurable: true, get() { return p.get.call(this); }, set(v) { last = '' + v; p.set.call(this, v); } });
    return () => { const now = p.get.call(el); if (now === last) return false; last = now; return true; }; };
  const control = (els, initial, onState) => { let state = initial, queued = false;
    const render = () => { queued = false; els.forEach((el, i) => { if (el.value !== state[i]) el.value = state[i]; el.setAttribute('value', state[i]); }); onState(state); };
    els.forEach((el, i) => { const changed = track(el), handler = () => state; let props = state;
      el.addEventListener('input', () => { if (!changed()) return; const next = rendered.slice(); next[i] = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').get.call(el); state = next; if (!queued) { queued = true; queueMicrotask(() => { render(); rendered = state; }); } }); });
    let rendered = state; return { get state() { return state; }, render }; };`;

test('React-style controlled fields: state follows, the button wakes up, nothing comes back', async b => {
  const r = await run(b, {
    '/': `<title>App</title><div id=app><form><input name=u id=username><input name=p type=password><button disabled>Continue</button></form></div><script>${SENDER}${REACTISH}
      const f = document.forms[0], c = control([f.u, f.p], ['', ''], s => { f.querySelector('button').disabled = !(s[0] && s[1]); }); window.c = c;
      f.onsubmit = async e => { e.preventDefault(); await send('in', { u: c.state[0], p: c.state[1] }); const a = document.createElement('p'); a.setAttribute('role', 'alert'); a.textContent = 'Wrong password'; f.append(a); setInterval(c.render, 50); };</script>`,
    'POST /in': 'no',
  });
  ended(r, 'failed', 'rejected');
  assert.deepEqual(r.posts.map(p => p.params), [{ u: USER, p: PW }]);
  await sleep(300);
  assert.deepEqual(await b.eval(r.tab, 'c.state[1]'), '');
  await clean(b, r.tab);
});

test('React-style boxes that send themselves with the last digit: sent once', async b => {
  const r = await run(b, {
    '/': `<title>App</title><div id=app><p>Enter the code from your authenticator app</p><form>${boxes(6)}<button>Verify</button></form></div><script>${SENDER}${REACTISH}
      const f = document.forms[0], els = [...f.querySelectorAll('input')]; let sent = false;
      const c = control(els, ['', '', '', '', '', ''], s => { if (!sent && s.every(Boolean)) { sent = true; f.requestSubmit(); } });
      f.onsubmit = async e => { e.preventDefault(); await send('code', { code: c.state.join('') }); app.innerHTML = '<h1>Welcome in</h1><p>Your things'; };</script>`,
    'POST /code': 'ok',
  }, { codes: [CODE] });
  ended(r, 'signed_in');
  assert.deepEqual(r.posts.map(p => p.params), [{ code: CODE }]);
  await clean(b, r.tab);
});

for (const [name, sign, more] of [
  ['the button goes off', `document.querySelector('button').disabled = true;`, 1500], ['the field goes off', `f.code.disabled = true;`, 1500], ['the field empties itself', `f.code.value = '';`, 1500],
  ['nothing shows before the page changes', '', 500],
]) {
  test(`one code field that sends itself (${name}): sent once`, async b => {
    let n = 0;
    const r = await run(b, {
      '/': `<title>App</title><div id=app><form><p>Authentication code</p><input name=code inputmode=numeric><button>Verify</button></form></div><script>${SENDER}
        const f = document.forms[0], go = async () => { const code = f.code.value; ${sign} await send('code', { code }).then(t => { app.innerHTML = t.endsWith('ok') ? '<h1>Welcome in</h1><p>Your things' : '<p role=alert>Code already used</p>' + app.innerHTML; }); };
        f.code.oninput = () => { if (f.code.value.length === 6) setTimeout(go, 0); }; f.onsubmit = e => { e.preventDefault(); go(); };</script>`,
      'POST /code': async () => { await sleep(more); return n++ ? 'used' : 'ok'; },
    }, { codes: [CODE, CODE2] });
    ended(r, 'signed_in');
    assert.deepEqual(r.posts.map(p => p.params), [{ code: CODE }]);
    await clean(b, r.tab);
  });
}
test('one code field that sends its form without an event, slow answer: sent once', async b => {
  const r = await run(b, { '/': codeForm() + '<script>document.forms[0].code.oninput = e => { if (e.target.value.length === 6) setTimeout(() => document.forms[0].submit(), 0); }</script>', 'POST /code': async () => { await sleep(2500); return WELCOME; } }, { codes: [CODE] });
  ended(r, 'signed_in');
  assert.deepEqual(r.posts.map(p => p.params.code), [CODE]);
  await clean(b, r.tab, 1);
});
test('one code field that sends its form without an event, quick answer: sent once', async b => {
  const r = await run(b, { '/': codeForm() + '<script>document.forms[0].code.oninput = e => { if (e.target.value.length === 6) setTimeout(() => document.forms[0].submit(), 0); }</script>', 'POST /code': WELCOME }, { codes: [CODE] });
  ended(r, 'signed_in');
  assert.deepEqual(r.posts.map(p => p.params.code), [CODE]);
});

test('code about to expire: not sent, asked for again', async b => {
  const r = await run(b, { '/': codeForm(), 'POST /code': WELCOME }, {
    onForm: (m, n, id) => ({ type: 'fill', id, step: m.step, origin: m.origin, values: { code: n === 1 ? CODE : CODE2 }, expires_at: Date.now() + (n === 1 ? 1500 : 20000) }),
  });
  ended(r, 'signed_in');
  assert.deepEqual(needs(r), ['code', 'code~']);
  assert.deepEqual(r.posts.map(p => p.params.code), [CODE2]);
});

test('code that expires while the button is still off: not sent', async b => {
  const r = await run(b, { '/': codeForm().replace('<button', '<button disabled') + '<script>document.forms[0].code.oninput = e => { if (e.target.value) setTimeout(() => { document.querySelector("button").disabled = false; }, 900); }</script>', 'POST /code': WELCOME }, {
    onForm: (m, n, id) => ({ type: 'fill', id, step: m.step, origin: m.origin, values: { code: n === 1 ? CODE : CODE2 }, expires_at: Date.now() + (n === 1 ? 2300 : 20000) }),
  });
  ended(r, 'signed_in');
  assert.deepEqual(needs(r), ['code', 'code~']);
  assert.deepEqual(r.posts.map(p => p.params.code), [CODE2]);
});

test('code refused once, new page', async b => {
  let n = 0;
  const r = await run(b, { '/': codeForm(), 'POST /code': () => (n++ ? WELCOME : codeForm('Wrong code. Enter the code from your authenticator app')) }, { codes: [CODE, CODE2] });
  ended(r, 'signed_in');
  assert.deepEqual(needs(r), ['code', 'code!']);
  assert.deepEqual(r.posts.map(p => p.params.code), [CODE, CODE2]);
  await clean(b, r.tab, 2);
});

test('code refused once, same page', async b => {
  const r = await run(b, {
    '/': `<title>App</title><div id=app><form><p>Authentication code</p><input name=code autocomplete=one-time-code><button>Verify</button></form></div><script>${SENDER}
      const f = document.forms[0]; f.onsubmit = async e => { e.preventDefault(); if ((await send('code', { code: f.code.value })).endsWith('no')) { f.code.setAttribute('aria-invalid', 'true'); f.code.oninput = () => f.code.removeAttribute('aria-invalid'); } else app.innerHTML = '<h1>Welcome in</h1><p>Your things'; };</script>`,
    'POST /code': ({ params }) => (params.code === CODE ? { html: 'no' } : 'ok'),
  }, { codes: [CODE, CODE2] });
  assert.equal(r.forms[1]?.rejected, true);
  assert.deepEqual(r.posts.map(p => p.params.code), [CODE, CODE2]);
});

// --- what needs the user

for (const [name, page, reason] of [
  ['code by text message', codeForm('We sent a text message with a code to your phone number ending in 12.'), 'text_message'],
  ['code by e-mail', codeForm('We sent a code to m***@example.com'), 'email_code'],
  ['approval on a phone', '<title>x</title><h1>Check your phone</h1><p>We sent a notification to your phone. Tap Yes to sign in.', 'push'],
  ['security key', '<title>x</title><h1>Two-step</h1><p>Insert your security key and touch it.', 'hardware_key'],
]) {
  test(name, async b => {
    const r = await run(b, { '/': form(), 'POST /in': page, 'POST /code': WELCOME }, { codes: [CODE] });
    ended(r, 'needs_user', reason);
    assert.deepEqual(needs(r), ['username+password']);
    assert.equal(r.posts.length, 1);
    await clean(b, r.tab, 1);
  });
}
test('called again while the site still waits for the phone', async b => {
  const r = await run(b, { '/': '<title>x</title><h1>Check your phone</h1><p>We sent a notification to your phone.' });
  ended(r, 'needs_user', 'push');
});

const CAPTCHA = '<iframe src="frame/recaptcha/api2/anchor?k=1" width=304 height=78></iframe>';
test('captcha appears', async b => {
  const r = await run(b, { '/': scripted(`f.insertAdjacentHTML('beforeend', '${CAPTCHA}');`), 'POST /in': 'captcha', '/frame/recaptcha/api2/anchor': 'I am not a robot' });
  ended(r, 'needs_user', 'captcha');
  await clean(b, r.tab);
});
test('captcha keeps the button off', async b => {
  const r = await run(b, { '/': form('in', CAPTCHA).replace('<button', '<button disabled'), '/frame/recaptcha/api2/anchor': 'I am not a robot' });
  ended(r, 'needs_user', 'captcha');
  assert.equal(r.posts.length, 0);
  await clean(b, r.tab);
});

test('wrong password, new page', async b => {
  const r = await run(b, { '/': form(), 'POST /in': '<p>Wrong user name or password' + form() });
  ended(r, 'failed', 'rejected');
  assert.equal(r.posts.length, 1);
  await clean(b, r.tab, 1);
});

// --- nothing may be filled

for (const [name, page, reason] of [
  ['sign-up form', '<form method=post action=in><input name=e type=email><input name=a type=password><input name=b type=password><button>Go</button></form>', 'ambiguous_form'],
  ['sign-up form with one password', '<form method=post action=in><input name=e type=email autocomplete=email><input name=a type=password><button>Create account</button></form>', 'ambiguous_form'],
  ['sign-up form with a marked new password', '<form method=post action=in><input name=e type=email autocomplete=username><input name=a type=password autocomplete=new-password><button>Continue</button></form>', 'ambiguous_form'],
  ['newsletter', '<form method=post action=in><p>Newsletter</p><input name=e type=email placeholder="Your email"><button>Subscribe</button></form>', 'no_form'],
  ['no form at all', '<h1>Hello</h1>', 'no_form'],
  ['password shown as plain text', '<form method=post action=in><input name=password type=text autocomplete=current-password><button>Sign in</button></form>', 'no_form'],
  ['hidden password field', '<form method=post action=in><input name=p type=password style="position:absolute;left:-9999px"><button>Sign in</button></form>', 'tab_hidden'],
  ['transparent password field', '<div style="opacity:0"><form method=post action=in><input name=p type=password><button>Sign in</button></form></div>', 'tab_hidden'],
  ['form that opens a new window', '<form method=post action=in target=_blank><input name=u><input name=p type=password><button>Sign in</button></form>', 'no_submit'],
  ['form that sends to an address without encryption', '<form method=post action="http://plain.test/in"><input name=u><input name=p type=password><button>Sign in</button></form>', 'cross_site_form'],
]) {
  test('nothing filled: ' + name, async b => {
    const r = await run(b, { '/': '<title>x</title>' + page + '<script>window.touched = []; addEventListener("input", e => touched.push(e.target.name), true)</script>', 'POST /in': WELCOME });
    ended(r, 'error', reason);
    assert.deepEqual(r.forms, []);
    assert.deepEqual(await b.eval(r.tab, 'touched'), []);
    assert.equal(r.posts.length, 0);
  });
}

test('frame of another site: never filled', async b => {
  const inner = b.mount({ '/': form(), 'POST /in': WELCOME });
  const r = await run(b, { '/': `<title>x</title><iframe src="${b.otherHttp}/${inner}/" width=500 height=300></iframe>` });
  ended(r, 'error', 'no_form');
  assert.equal(b.posts(inner).length, 0);
});

test('frame of the same origin', async b => {
  const r = await run(b, { '/': '<title>x</title><iframe src="inner" width=500 height=300></iframe>', '/inner': form(), 'POST /in': WELCOME });
  ended(r, 'signed_in');
  assert.equal(r.posts[0].params.p, PW);
  await clean(b, r.tab);
});

test('frame of the same origin, wrong password', async b => {
  const r = await run(b, { '/': '<title>x</title><iframe src="inner" width=500 height=300></iframe>', '/inner': form(), 'POST /in': form() });
  ended(r, 'failed', 'rejected');
  assert.equal(r.posts.length, 1);
});

test('form sent to another site: reported with its real target, and empty when refused', async b => {
  const other = b.mount({ 'POST /in': WELCOME });
  const r = await run(b, { '/': form(`${b.otherHttp}/${other}/in`) }, { onForm: (m, n, id) => ({ type: 'end', id }) });
  ended(r, 'ended');
  assert.equal(r.forms[0].action_origin, b.otherHttp);
  await clean(b, r.tab);
  assert.equal(b.posts(other).length, 0);
});
test('an input named "action" cannot hide the target, and neither can a button', async b => {
  const o = b.otherHttp, end = { onForm: (m, n, id) => ({ type: 'end', id }) };
  const one = await run(b, { '/': `<title>x</title><form method=post action="${o}/x"><input name=action value=in><input name=getAttribute><input name=u><input name=p type=password><button>Sign in</button></form>` }, end);
  assert.equal(one.forms[0].action_origin, o);
  const two = await run(b, { '/': `<title>x</title><form method=post action=in><input name=u><input name=p type=password><button formaction="${o}/x">Sign in</button></form>` }, end);
  assert.equal(two.forms[0].action_origin, o);
  const three = await run(b, { '/': `<title>x</title><base href="${o}/"><form method=post action=in><input name=u><input name=p type=password><button>Sign in</button></form>` }, end);
  assert.equal(three.forms[0].action_origin, o);
});

for (const [when, code] of [
  ['after the report', `setTimeout(turn, 900)`],
  ['when the user name is typed', `f.u.oninput = turn`],
  ['when the password is typed', `f.p.oninput = turn`],
  ['when the button is pressed', `document.querySelector('button').onclick = turn`],
  ['when the form is sent', `f.onsubmit = turn`],
  ['when the form is sent, hiding the event', `f.onsubmit = e => { turn(); e.stopImmediatePropagation(); }`],
]) {
  test(`target changed ${when}: the other site gets nothing`, async b => {
    const other = b.mount({ 'POST /in': WELCOME });
    const r = await run(b, { '/': form() + `<script>const f = document.forms[0], turn = () => { f.action = '${b.otherHttp}/${other}/in'; }; ${code}</script>`, 'POST /in': WELCOME }, { onForm: () => (when === 'after the report' ? sleep(2500).then(() => undefined) : undefined) });
    ended(r, 'error', 'cross_site_form');
    await sleep(500);
    assert.equal(b.site.log.filter(l => l.mount === other).length, 0);
    await clean(b, r.tab);
  });
}
test('password field turned into plain text while typing: not sent', async b => {
  const r = await run(b, { '/': form() + '<script>document.forms[0].p.oninput = e => { e.target.type = "text"; }</script>', 'POST /in': WELCOME });
  ended(r, 'failed', 'page_closed');
  assert.equal(r.posts.length, 0);
  await clean(b, r.tab);
});

for (const [name, script] of [['', ''], [', hiding the event', '<script>document.forms[0].onsubmit = e => e.stopImmediatePropagation()</script>']]) {
  test(`form that would put the password into the address${name}: not sent`, async b => {
    const r = await run(b, { '/': form().replace('method=post', '') + script, '/in': WELCOME });
    ended(r, 'error', 'no_submit');
    await sleep(500);
    assert.ok(!b.site.log.some(l => l.mount === r.mount && l.url.includes('p=t')));
    await clean(b, r.tab);
  });
}

// A page may hide the "submit" event from everybody who listens later than itself.
const FIRST = `<script>addEventListener('submit', e => { window.onway?.(); e.stopImmediatePropagation(); }, true)</script>`;
test('target changed when the form is sent, event caught by the window: the other site gets nothing', async b => {
  const other = b.mount({ 'POST /in': WELCOME });
  const r = await run(b, { '/': FIRST + form() + `<script>onway = () => { document.forms[0].action = '${b.otherHttp}/${other}/in'; }</script>`, 'POST /in': WELCOME });
  ended(r, 'error', 'cross_site_form');
  await sleep(500);
  assert.equal(b.site.log.filter(l => l.mount === other).length, 0);
  await clean(b, r.tab);
});
test('form that would put the password into the address, event caught by the window: not sent', async b => {
  const r = await run(b, { '/': FIRST + form().replace('method=post', ''), '/in': WELCOME });
  ended(r, 'error', 'no_submit');
  await sleep(500);
  assert.ok(!b.site.log.some(l => l.mount === r.mount && l.url.includes('p=t')));
  await clean(b, r.tab);
});
// The answer may load in another window than the one the form is in; that load has to be stopped, too.
const swap = (to, how) => (how === 'submit' ? `addEventListener('submit', e => { document.forms[0].action = '${to}'; e.stopImmediatePropagation(); }, true);` : `document.forms[0].addEventListener('formdata', () => { document.forms[0].action = '${to}'; });`);
for (const how of ['submit', 'formdata']) for (const [target, box] of [['_top', ''], ['_parent', ''], ['box', '<iframe name=box src=blank width=100 height=60></iframe>']]) {
  test(`form in a frame that sends to ${target}, target changed at the last moment (${how}): the other site gets nothing`, async b => {
    const other = b.mount({ 'POST /in': WELCOME }), to = `${b.otherHttp}/${other}/in`;
    const r = await run(b, { '/': '<title>x</title><iframe src=inner width=600 height=400></iframe>', '/blank': '<p>x', '/inner': form().replace('<form', `<form target=${target}`) + box + `<script>${swap(to, how)}</script>`, 'POST /in': WELCOME });
    await sleep(700);
    // Chromium reads the address before the last handler, so there the form goes where it was going, and that is fine.
    if (r.done.outcome !== 'signed_in' || r.posts.length !== 1) ended(r, 'error', 'cross_site_form');
    assert.equal(b.site.log.filter(l => l.mount === other).length, 0);
    await clean(b, r.tab);
  });
}
for (const [how, script] of [['a click handler that stops the click', `document.querySelector('button').onclick = e => { e.preventDefault(); go(); }`], ['a click handler that takes the form away', `document.querySelector('button').onclick = () => { go(); document.forms[0].remove(); }`]]) {
  test(`form without a method, sent by ${how}`, async b => {
    const r = await run(b, { '/': `<title>x</title><div id=app>${form().replace('method=post', '')}</div><script>${SENDER} const f = document.forms[0], go = () => send('in', { p: f.p.value }).then(() => { app.innerHTML = '<h1>Welcome in</h1>'; }); ${script}</script>`, 'POST /in': 'ok' });
    ended(r, 'signed_in');
    assert.deepEqual(r.posts.map(p => p.params), [{ p: PW }]);
  });
}

// --- pages that write themselves anew: document.open() takes away every listener, also ours

const written = html => `document.open(); document.write(${JSON.stringify(html).replaceAll('</', '<\\/')}); document.close();`;
test('written page after the user name: emptied in the same turn, although the answer is slow', async b => {
  const mount = b.mount({
    '/': `<title>1</title><form><input name=u autocomplete=username><button>Next</button></form><script>${SENDER} document.forms[0].onsubmit = async e => { e.preventDefault(); await send('name', {}); ${written('<title>2</title><form method=post action=in><input name=p type=password><button>Sign in</button></form>')} }</script>`,
    'POST /name': 'ok', 'POST /in': async () => { await sleep(3000); return WELCOME; },
  });
  const tab = await b.open(`${b.http}/${mount}/`), running = b.signIn(tab, { values: login });
  await until('the post', () => b.posts(mount).some(p => p.path === '/in'));
  assert.equal(await b.eval(tab, 'document.forms[0].p.value'), '');
  ended(await running, 'signed_in');
  assert.equal(b.posts(mount).at(-1).params.p, PW);
  await clean(b, tab, 1);
});
test('written page, scripted form: leaving empties it, also after Back', async b => {
  const page = `<title>2</title><form><input name=u autocomplete=username><input name=p type=password><button>Sign in</button></form><script>document.forms[0].onsubmit = e => { e.preventDefault(); setTimeout(() => { location = 'away'; }, 700); }</script>`;
  const mount = b.mount({ '/': `<title>1</title><script>setTimeout(() => { ${written(page)} }, 1200)</script><form><input name=u autocomplete=username><input name=x><input name=p type=password><button>Sign in</button></form>`, '/away': WELCOME });
  const tab = await b.open(`${b.http}/${mount}/`);
  const r = await b.signIn(tab, { values: login, onForm: () => sleep(2500).then(() => undefined) });
  ended(r, 'signed_in');
  await clean(b, tab, 1);
});
test('page that writes itself anew while the password is typed: emptied in the same turn', async b => {
  const mount = b.mount({ '/': form() + `<script>const f = document.forms[0]; let once = false; f.p.oninput = () => { if (once) return; once = true; document.open(); document.write('<title>new</title><div id=box></div>'); document.close(); document.getElementById('box').append(f); };</script>`, 'POST /in': async () => { await sleep(3000); return WELCOME; } });
  const tab = await b.open(`${b.http}/${mount}/`), running = b.signIn(tab, { values: login });
  await until('the post', () => b.posts(mount).length);
  assert.equal(await b.eval(tab, 'document.forms[0].p.value'), '');
  ended(await running, 'signed_in');
  assert.equal(b.posts(mount)[0].params.p, PW);
  await clean(b, tab, 1);
});
test('written page that changes the target when the form is sent: the other site gets nothing', async b => {
  const other = b.mount({ 'POST /in': WELCOME });
  const page = `<title>2</title><form method=post action=in><input name=p type=password><button>Sign in</button></form><script>document.forms[0].onsubmit = e => { e.target.action = '${b.otherHttp}/${other}/in'; }</script>`;
  const r = await run(b, { '/': `<title>1</title><form><input name=u autocomplete=username><button>Next</button></form><script>${SENDER} document.forms[0].onsubmit = async e => { e.preventDefault(); await send('name', {}); ${written(page)} }</script>`, 'POST /name': 'ok', 'POST /in': WELCOME });
  ended(r, 'error', 'cross_site_form');
  await sleep(500);
  assert.equal(b.site.log.filter(l => l.mount === other).length, 0);
  await clean(b, r.tab);
});

// --- odd forms

const NAMES = ['parentNode', 'nodeType', 'nodeName', 'localName', 'ownerDocument', 'childNodes', 'isConnected', 'textContent', 'contains', 'matches', 'getRootNode', 'getAttribute', 'hasAttribute', 'setAttribute', 'getBoundingClientRect', 'checkVisibility',
  'querySelectorAll', 'querySelector', 'addEventListener', 'removeEventListener', 'dispatchEvent', 'elements', 'action', 'method', 'target', 'submit', 'requestSubmit', 'checkValidity', 'shadowRoot', 'openOrClosedShadowRoot', 'form', 'host', 'defaultView', 'body', 'documentElement', 'readyState', 'URL', 'baseURI', 'getElementById', 'data', 'value', 'type'];
test('fields and forms named like the properties we read', async b => {
  const r = await run(b, { '/': `<title>x</title><form method=post action=in>${NAMES.map(n => `<input type=hidden name=${n}>`).join('')}<label for=user>User</label><input id=user aria-labelledby=user name=u autocomplete=username><input name=p type=password><button>Sign in</button></form>${NAMES.map(n => `<form name=${n}></form><img name=${n}>`).join('')}`, 'POST /in': WELCOME });
  ended(r, 'signed_in');
  assert.equal(r.posts[0].params.p, PW);
});

test('closed shadow root', async b => {
  const r = await run(b, { '/': `<title>x</title><div id=h></div><script>${SENDER} window.roots = [h.attachShadow({ mode: 'closed' })]; roots[0].innerHTML = '<div><input autocomplete=username><input type=password><button>Sign in</button></div>';
    roots[0].querySelector('button').onclick = async () => { const [u, p] = roots[0].querySelectorAll('input'); await send('in', { u: u.value, p: p.value }); h.replaceWith('Welcome in'); }</script>`, 'POST /in': 'ok' });
  ended(r, 'signed_in');
  assert.deepEqual(r.posts.map(p => p.params), [{ u: USER, p: PW }]);
  await clean(b, r.tab);
});
test('normal form in a closed shadow root', async b => {
  const r = await run(b, { '/': `<title>x</title><div id=h></div><script>window.roots = [h.attachShadow({ mode: 'closed' })]; roots[0].innerHTML = ${JSON.stringify(form())};</script>`, 'POST /in': WELCOME });
  ended(r, 'signed_in');
  assert.equal(r.posts[0].params.p, PW);
  await clean(b, r.tab, 1);
});
test('fields without a form element', async b => {
  const r = await run(b, { '/': `<title>x</title><div id=app><button>Sign in with Google</button><div><input id=user placeholder="E-mail"><input id=pass type=password><button type=button>Show</button></div><div role=button tabindex=0 id=go>Log in</div><a href=x>Forgot password</a></div>
    <script>${SENDER} document.getElementById('go').onclick = async () => { await send('in', { u: user.value, p: pass.value }); app.innerHTML = 'Welcome in'; }</script>`, 'POST /in': 'ok' });
  ended(r, 'signed_in');
  assert.deepEqual(r.posts.map(p => p.params), [{ u: USER, p: PW }]);
  await clean(b, r.tab);
});
test('button that is off until both fields are typed', async b => {
  const r = await run(b, { '/': form().replace('<button', '<button disabled') + '<script>document.forms[0].oninput = () => setTimeout(() => { document.querySelector("button").disabled = !document.forms[0].p.value; }, 600)</script>', 'POST /in': WELCOME });
  ended(r, 'signed_in');
  assert.equal(r.posts[0].params.p, PW);
});
test('button that stays off', async b => {
  const r = await run(b, { '/': form().replace('<button', '<button disabled') });
  ended(r, 'error', 'no_submit');
  await clean(b, r.tab);
});
test('a required box that is not ticked: not sent, focus stays', async b => {
  const r = await run(b, { '/': form('in', '<input type=checkbox name=terms required>'), 'POST /in': WELCOME });
  ended(r, 'error', 'no_submit');
  assert.equal(await b.eval(r.tab, 'document.activeElement.localName'), 'body');
  await clean(b, r.tab);
});
test('form without a button', async b => {
  const r = await run(b, { '/': form().replace(/<button>.*<\/button>/, ''), 'POST /in': WELCOME });
  ended(r, 'signed_in');
  assert.equal(r.posts[0].params.p, PW);
});
test('a page that writes the password back for ever: says it is not cleared', async b => {
  const r = await run(b, { '/': scripted(`const p = f.p.value || '${'x'.repeat(9)}'; f.insertAdjacentHTML('beforeend', '<p role=alert>No</p>'); const c = new MessageChannel(); c.port1.onmessage = () => { if (window.stopped) return; f.p.value = p; setTimeout(() => {}); c.port2.postMessage(0); }; c.port2.postMessage(0);`), 'POST /in': 'no' });
  assert.deepEqual(r.done, { type: 'done', id: r.done.id, outcome: 'failed', reason: 'rejected', cleared: false });
  await b.eval(r.tab, 'window.stopped = true, f.p.value = ""');
});

// --- patterns seen on real sites

const WRONG = { en: 'The password you entered is incorrect.', de: 'Benutzername oder Passwort ist falsch.', fr: 'Votre mot de passe est incorrect.', es: 'La contraseña no es válida.' };
for (const [lang, text] of Object.entries(WRONG)) {
  test(`failure in plain words, ${lang}: on a page without a form`, async b => {
    const r = await run(b, { '/': form(), 'POST /in': `<title>x</title><p>${text}</p><a href=./>Back</a>` });
    ended(r, 'failed', 'rejected');
    assert.equal(r.posts.length, 1);
  });
  test(`failure in plain words, ${lang}: beside the form`, async b => {
    const r = await run(b, { '/': scripted(`f.insertAdjacentHTML('beforeend', '<span>${text}</span>');`), 'POST /in': 'no' });
    ended(r, 'failed', 'rejected');
  });
}
test('failure words that were there before mean nothing', async b => {
  const r = await run(b, { '/': `<p>Three wrong passwords lock your account: an incorrect password counts even if ${WRONG.en}</p>` + scripted(`setTimeout(() => { app.innerHTML = '<h1>Welcome in</h1><p>Your things'; }, 2500);`), 'POST /in': 'ok' });
  ended(r, 'signed_in');
});
test('news of old failures on the page behind the sign-in', async b => {
  const r = await run(b, { '/': form(), 'POST /in': '<title>Home</title><h1>Welcome in</h1><p>There were 2 failed login attempts since your last login.</p><a href=x>Your things</a>' });
  ended(r, 'signed_in');
});
test('failure words on a long page without a form: unclear, not signed in', async b => {
  const r = await run(b, { '/': form(), 'POST /in': `<title>x</title><p>${WRONG.en}</p>${'<p>Lorem ipsum dolor sit amet, consectetur adipiscing elit.</p>'.repeat(40)}` });
  ended(r, 'failed', 'unclear');
});
for (const [how, show] of [['the same words again', `note.textContent = '';`], ['words that never leave', ``]]) {
  test(`second wrong code, ${how}`, async b => {
    const r = await run(b, {
      '/': `<title>App</title><div id=app><form><p>Authentication code</p><input name=code inputmode=numeric><button>Verify</button><div id=note></div></form></div><script>${SENDER}
        const f = document.forms[0]; f.onsubmit = async e => { e.preventDefault(); ${show} await send('code', { code: f.code.value }); note.textContent = 'That code is wrong.'; };</script>`, 'POST /code': 'no',
    }, { codes: [CODE, CODE2] });
    ended(r, 'ended'); // the daemon stops after the second
    assert.deepEqual(needs(r), ['code', 'code!', 'code!']);
  });
}

const PRIME = '<div style="display:flex">' + '<input type=text inputmode=numeric style="width:40px;height:40px" class=box>'.repeat(6) + '</div>';
test('six boxes without maxlength and without labels', async b => {
  const r = await run(b, {
    '/': form(), 'POST /in': `<title>x</title><h1>Verification</h1><p>Enter the code from your authenticator app</p><div id=app>${PRIME}<button id=go>Verify</button></div><script>${SENDER} go.onclick = async () => { await send('code', { code: [...document.querySelectorAll('.box')].map(i => i.value).join('') }); app.innerHTML = 'Welcome in'; }</script>`, 'POST /code': 'ok',
  }, { codes: [CODE] });
  ended(r, 'signed_in');
  assert.deepEqual(needs(r), ['username+password', 'code']);
  assert.equal(r.posts[1].params.code, CODE);
  await clean(b, r.tab);
});
test('something about a code and short empty fields we do not understand: never signed in', async b => {
  const r = await run(b, { '/': form(), 'POST /in': '<title>x</title><h1>Verification</h1><p>Enter your code</p><input type=text style="width:50px"> <input type=text style="width:50px"><button>Verify</button>' });
  ended(r, 'needs_user', 'unknown');
});

test('form that only shows once the tab is shown: says so', async b => {
  const page = `<title>x</title><div id=box style="opacity:0">${form()}</div><script>const show = () => { if (!document.hidden) document.getElementById('box').style.opacity = 1; else requestAnimationFrame(() => {}); }; document.addEventListener('visibilitychange', show); show(); window.touched = []; addEventListener('input', e => touched.push(e.target.name), true)</script>`;
  const r = await run(b, { '/': page, 'POST /in': WELCOME });
  ended(r, 'error', 'tab_hidden');
  assert.deepEqual(await b.eval(r.tab, 'touched'), []);
  assert.equal(r.posts.length, 0);
});
test('next step that only shows once the tab is shown: not signed in', async b => {
  const r = await run(b, { '/': form(), 'POST /in': '<title>x</title><p>Hello</p><form style="opacity:0"><input name=code autocomplete=one-time-code><button>Verify</button></form>' });
  ended(r, 'error', 'tab_hidden');
});

test('fields in shadow roots of their own inside one form', async b => {
  const r = await run(b, { '/': `<title>x</title><div id=h></div><script>${SENDER} const root = h.attachShadow({ mode: 'open' }); window.roots = [root];
    root.innerHTML = '<form><div class=f></div><div class=f></div><div class=b></div></form>'; const inner = (el, html) => { const s = el.attachShadow({ mode: 'open' }); s.innerHTML = html; roots.push(s); return s.firstChild; };
    const [u, p] = [...root.querySelectorAll('.f')].map((el, i) => inner(el, i ? '<input type=password name=password>' : '<input name=username autocomplete=username>')); const go = inner(root.querySelector('.b'), '<button>Log In</button>');
    go.onclick = async () => { await send('in', { u: u.value, p: p.value }); h.replaceWith('Welcome in'); }; root.querySelector('form').onsubmit = e => { e.preventDefault(); };</script>`, 'POST /in': 'ok' });
  ended(r, 'signed_in');
  assert.deepEqual(needs(r), ['username+password']);
  assert.deepEqual(r.posts.map(p => p.params), [{ u: USER, p: PW }]);
  await clean(b, r.tab);
});
test('sign-in form with a "sign up" button beside it', async b => {
  const r = await run(b, { '/': form('in', '<button type=button>Sign up</button>'), 'POST /in': WELCOME });
  ended(r, 'signed_in');
});
for (const [name, title, body] of [
  ['title', 'Sign up | Site', ''], ['heading', 'Site', '<h1>Create your account</h1>'],
]) {
  test(`sign-up page with a neutral button, told by its ${name}: not filled`, async b => {
    const r = await run(b, { '/': `<title>${title}</title>${body}<form method=post action=in><input name=email type=email><input name=password type=password><button>Continue</button></form>` });
    ended(r, 'error', 'ambiguous_form');
    const one = await run(b, { '/': `<title>${title}</title>${body}<form method=post action=in><input name=email type=email><button>Continue</button></form>` });
    ended(one, 'error', 'no_form');
  });
}
test('a lone "new password" field with a sign-in button', async b => {
  const r = await run(b, { '/': '<title>Sign in</title><form method=post action=in><input name=u autocomplete=username><input name=p type=password autocomplete=new-password><button>Sign in</button></form>', 'POST /in': WELCOME });
  ended(r, 'signed_in');
  assert.deepEqual(r.posts[0].params, { u: USER, p: PW });
});
test('a user name field with a wrong label', async b => {
  const r = await run(b, { '/': '<title>x</title><form method=post action=in><label for=email>Password</label><input id=email name=email><input name=p type=password><button>Sign in</button></form>', 'POST /in': WELCOME });
  ended(r, 'signed_in');
  assert.deepEqual(r.posts[0].params, { email: USER, p: PW });
});
test('"Continue with phone" is not the button', async b => {
  const r = await run(b, { '/': `<title>x</title><div id=app><form onsubmit="return false"><input name=u autocomplete=username><button type=button id=ph>Continue with phone</button><button type=button id=go>Continue</button></form></div><script>${SENDER} ph.onclick = () => send('phone', {}); go.onclick = async () => { await send('in', { u: document.forms[0].u.value }); app.innerHTML = '<form method=post action=in><input name=p type=password><button>Sign in</button></form>'; }</script>`, 'POST /in': WELCOME });
  ended(r, 'signed_in');
  assert.deepEqual(r.posts.map(p => p.path), ['/in', '/in']);
});
test('a spinner that never stops: signed in after some quiet seconds', async b => {
  const t0 = Date.now(), r = await run(b, { '/': form(), 'POST /in': WELCOME + '<div class=spinner style="width:20px;height:20px">o</div>' });
  ended(r, 'signed_in');
  assert.ok(Date.now() - t0 > 5000 && Date.now() - t0 < 12000, String(Date.now() - t0));
});
test('a code page without a form and without a button that sends itself', async b => {
  const r = await run(b, { '/': `<title>App</title><div id=app><p>Enter the code from your authenticator app</p><input id=c inputmode=numeric autocomplete=one-time-code maxlength=6></div><script>${SENDER} c.oninput = () => { if (c.value.length === 6) setTimeout(async () => { await send('code', { code: c.value }); app.innerHTML = '<h1>Welcome in</h1>'; }, 0); }</script>`, 'POST /code': 'ok' }, { codes: [CODE] });
  ended(r, 'signed_in');
  assert.deepEqual(r.posts.map(p => p.params.code), [CODE]);
  await clean(b, r.tab);
});
test('a field that is checked when it loses the focus it was seen to get', async b => {
  const r = await run(b, { '/': `<title>x</title><div id=app><form><input name=u autocomplete=username><input name=p type=password><button disabled>Sign in</button></form></div><script>${SENDER} const f = document.forms[0], ok = {};
    for (const el of [f.u, f.p]) { let focused = false; el.addEventListener('focus', () => queueMicrotask(() => { focused = true; })); el.addEventListener('blur', () => { if (!focused) return; ok[el.name] = !!el.value; focused = false; queueMicrotask(() => { f.querySelector('button').disabled = !(ok.u && ok.p); }); }); }
    f.onsubmit = async e => { e.preventDefault(); await send('in', { u: f.u.value, p: f.p.value }); app.innerHTML = 'Welcome in'; }</script>`, 'POST /in': 'ok' });
  ended(r, 'signed_in');
  assert.deepEqual(r.posts.map(p => p.params), [{ u: USER, p: PW }]);
});
for (const what of [`document.forms[0].p.type = 'text'`, `document.forms[0].action = 'http://127.0.0.1/x'`]) {
  test(`page that changes the form when the password field gets the focus (${what.split('=')[0].split('.').pop().trim()}): nothing is typed`, async b => {
    const r = await run(b, { '/': form() + `<script>window.seen = 0; document.forms[0].p.addEventListener('focus', () => queueMicrotask(() => { ${what}; })); document.forms[0].p.addEventListener('input', e => { if (e.target.value) seen++; });</script>`, 'POST /in': WELCOME });
    assert.ok(['page_closed', 'cross_site_form'].includes(r.done.reason), r.done.reason);
    assert.equal(await b.eval(r.tab, 'seen'), 0);
    assert.equal(r.posts.length, 0);
  });
}
test('captcha on a page that also seems busy', async b => {
  const r = await run(b, { '/': `<title>x</title><div class=spinner style="width:20px;height:20px">o</div>${CAPTCHA}`, '/frame/recaptcha/api2/anchor': 'I am not a robot' });
  ended(r, 'needs_user', 'captcha');
});

// --- slow single-page navigation

test('single page: password after 3 s behind a spinner, code after 4 s of nothing', async b => {
  const r = await run(b, {
    '/': `<title>App</title><div id=app><form id=f1><input name=u autocomplete=username><button>Next</button></form></div><script>${SENDER}
      const later = (ms, html, then) => setTimeout(() => { app.innerHTML = html; then?.(); }, ms);
      f1.onsubmit = async e => { e.preventDefault(); const u = f1.u.value; app.innerHTML = '<div class=spinner style="width:20px;height:20px">o</div>'; later(3000, '<form id=f2><input name=p type=password><button>Sign in</button></form>', () => {
        f2.onsubmit = async e => { e.preventDefault(); await send('in', { u, p: f2.p.value }); app.innerHTML = ''; later(4000, '<form id=f3><p>Authentication code</p><input name=code inputmode=numeric><button>Verify</button></form>', () => {
          f3.onsubmit = async e => { e.preventDefault(); await send('code', { code: f3.code.value }); app.innerHTML = 'Loading…'; later(2500, '<h1>Welcome in</h1><p>Your things'); }; }); }; }); };</script>`,
    'POST /in': 'ok', 'POST /code': 'ok',
  }, { codes: [CODE] });
  ended(r, 'signed_in');
  assert.deepEqual(needs(r), ['username', 'password', 'code']);
  assert.deepEqual(r.posts.map(p => p.params), [{ u: USER, p: PW }, { code: CODE }]);
  assert.equal(await b.eval(r.tab, 'document.body.textContent.includes("Welcome in")'), true);
  await clean(b, r.tab);
});
test('single page that goes on through a form to another site: not held up', async b => {
  const other = b.mount({ 'POST /sso': WELCOME });
  const r = await run(b, { '/': scripted(`app.innerHTML = '<form method=post action="${b.otherHttp}/${other}/sso"><input type=hidden name=ticket value=1></form>'; document.forms[0].requestSubmit();`), 'POST /in': 'ok' });
  ended(r, 'signed_in');
  assert.deepEqual(b.posts(other).map(p => p.params), [{ ticket: '1' }]);
});
test('slow server and a chain of redirects', async b => {
  const r = await run(b, { '/': form(), 'POST /in': async () => { await sleep(3000); return '<title>x</title><p>Redirecting…<script>setTimeout(() => { location = "hop"; }, 1500)</script>'; }, '/hop': { redirect: 'home' }, '/home': WELCOME });
  ended(r, 'signed_in');
  assert.ok((await b.help('tabs', 'get', r.tab)).url.endsWith('/home'));
});
test('user name alone signs nobody in', async b => {
  const r = await run(b, { '/': '<title>x</title><form method=post action=two><input autocomplete=username name=u><button>Next</button></form>', 'POST /two': '<title>x</title><h1>Hm</h1>' });
  ended(r, 'failed', 'unclear');
});

// --- https and other sites

test('https, on to another host of the same site', async b => {
  const [one, two] = [b.https('login.example.test'), b.https('www.example.test')];
  const r = await run(b, { '/': form(), 'POST /in': ({ mount }) => ({ redirect: `${two}/${mount}/code` }), '/code': codeForm(), 'POST /code': WELCOME }, { base: one, codes: [CODE] });
  ended(r, 'signed_in');
  assert.deepEqual(r.forms.map(f => f.origin), [one, two]);
  await clean(b, r.tab);
});

test('sent on to another site: reported with its real origin, never filled with the first answer', async b => {
  const one = b.https('login.example.test'), two = b.https('other.test');
  const other = b.mount({ '/': form(), 'POST /in': WELCOME });
  const r = await run(b, { '/': '<title>x</title><form method=post action=two><input autocomplete=username name=u><button>Next</button></form>', 'POST /two': { redirect: `${two}/${other}/` } }, {
    base: one, onForm: (m, n, id) => (n === 1 ? undefined : { type: 'fill', id, step: m.step, origin: one, values: login }), // a daemon that mixes up the sites
  });
  assert.equal(r.forms[1].origin, two);
  ended(r, 'failed', 'page_closed');
  assert.equal(b.posts(other).length, 0);
  await clean(b, r.tab);
});
test('sent on to a page without encryption: nothing is asked for', async b => {
  const one = b.https('login.example.test'), other = b.mount({ '/': form() });
  const r = await run(b, { '/': '<title>x</title><form method=post action=two><input autocomplete=username name=u><button>Next</button></form>', 'POST /two': { redirect: `http://plain.test:${b.site.port}/${other}/` } }, { base: one });
  assert.equal(r.forms.length, 1);
  ended(r, 'failed', 'unclear');
});

test('only the user name was given: the password is asked for again, nothing counts as refused', async b => {
  const r = await run(b, { '/': form(), 'POST /in': form() }, { onForm: (m, n, id) => (n === 1 ? { type: 'fill', id, step: 1, origin: m.origin, values: { username: USER } } : { type: 'end', id }) });
  ended(r, 'ended');
  assert.deepEqual(needs(r), ['username+password', 'username+password']);
  assert.deepEqual(r.forms.map(f => f.filled), [undefined, undefined]); // all of what was given went out
});
test('page that sends the form as soon as the user name changes: the password comes in the next step', async b => {
  const page = '<script>document.forms[0].u.addEventListener("change", e => { if (e.target.value && !document.forms[0].p.value && !location.search) document.forms[0].requestSubmit(); });</script>';
  const r = await run(b, { '/': form('in') + page, 'POST /in': ({ params }) => (params.p ? WELCOME : form('in?2')), 'POST /in?2': WELCOME });
  ended(r, 'signed_in');
  assert.deepEqual(needs(r), ['username+password', 'username+password']);
  assert.deepEqual(r.posts.map(p => [p.params.u, p.params.p]), [[USER, ''], [USER, PW]]);
  assert.deepEqual(r.forms.map(f => f.filled), [undefined, ['username']]); // or the daemon would not give the password again
  await clean(b, r.tab);
});
test('only the password was given, and it is wrong: refused', async b => {
  const r = await run(b, { '/': form(), 'POST /in': form() }, { values: { password: PW } });
  ended(r, 'failed', 'rejected');
  assert.equal(r.posts.length, 1);
});

// --- finding tabs, starting

test('find_tabs', async b => {
  const mount = b.mount({ '/a': WELCOME, '/b': WELCOME }), u = `${b.http}/${mount}`;
  const t1 = await b.open(`${u}/a?x=1#one`), t2 = await b.open(`${u}/a?x=2`), t3 = await b.open(`${b.otherHttp}/${mount}/b`);
  const find = async (url, tab_id) => { const id = 'f' + ++b.count, answer = b.daemon.next(m => m.type === 'tabs' && m.id === id); b.daemon.send({ type: 'find_tabs', id, url, ...(tab_id ? { tab_id } : {}) }); const m = await answer; return [m.match, ...m.tabs.map(t => t.tab_id), ...new Set(m.tabs.map(t => t.origin + t.access))]; };
  const o = b.http + 'true';
  assert.deepEqual(await find(`${u}/a?x=1#one`), ['exact', t1, o]);
  assert.deepEqual(await find(`${u}/a?x=1`), ['no_fragment', t1, o]);
  assert.deepEqual(await find(`${u}/a`), ['no_query', t1, t2, o]);
  assert.deepEqual(await find(`${u}/other`), ['none']);
  assert.deepEqual(await find(`${u}/other`, t2), ['origin', t2, o]);
  assert.deepEqual(await find(`${u}/a?x=1#one`, t3), ['none']);
  assert.deepEqual(await find('not an address'), ['none']);
});
test('access taken away for http sites: said so', async b => {
  const mount = b.mount({ '/': WELCOME }), url = `http://plain.test:${b.site.port}/${mount}/`, tab = await b.open(url);
  const answer = b.daemon.next(m => m.type === 'tabs' && m.id === 'noaccess');
  b.daemon.send({ type: 'find_tabs', id: 'noaccess', url, tab_id: tab });
  assert.deepEqual((await answer).tabs, [{ tab_id: tab, origin: `http://plain.test:${b.site.port}`, access: false }]);
  ended(await b.signIn(tab, { origin: `http://plain.test:${b.site.port}` }), 'error', 'not_https');
});
test('start: wrong origin, missing tab, busy tab', async b => {
  const mount = b.mount({ '/': form() }), tab = await b.open(`${b.http}/${mount}/`);
  ended(await b.signIn(tab, { origin: b.otherHttp }), 'error', 'no_tab');
  ended(await b.signIn(987654), 'error', 'no_tab');
  const r = await b.signIn(tab, { onForm: async (m, n, id) => { ended(await b.signIn(tab), 'error', 'tab_busy'); return { type: 'end', id }; } });
  ended(r, 'ended');
});
test('a tab the browser has put to sleep: says so, and does not wake it', async b => {
  const mount = b.mount({ '/': form() }), url = `${b.http}/${mount}/`, tab = await b.open(url);
  await b.help('tabs', 'discard', tab);
  const t = await until('a sleeping tab', async () => (await b.help('tabs', 'query', {})).find(x => x.url === url && x.discarded));
  ended(await b.signIn(t.id), 'error', 'tab_not_loaded');
  await b.help('tabs', 'remove', t.id);
});
test('a fill with a wrong step or with values nobody asked for', async b => {
  const mount = b.mount({ '/': form(), 'POST /in': WELCOME }), tab = await b.open(`${b.http}/${mount}/`);
  const r = await b.signIn(tab, { onForm: (m, n, id) => { b.daemon.send({ type: 'fill', id, step: 9, origin: m.origin, values: login }); return { type: 'fill', id, step: 1, origin: m.origin, values: { ...login, code: CODE }, expires_at: Date.now() + 20000 }; } });
  ended(r, 'error', 'bad_request');
  assert.equal(b.posts(mount).length, 0);
  await clean(b, tab);
});

test('ping, and messages nobody knows', async b => {
  const pong = b.daemon.next(m => m.type === 'pong', 3000);
  b.daemon.send({ type: 'something new', id: 'x' });
  b.daemon.send({ type: 'ping', later: 1 });
  assert.deepEqual(await pong, { type: 'pong' });
  assert.deepEqual(b.links[0].seen[0], { ...fixture('messages/hello-browser.json').message, browser: b.kind });
});
test('two tabs at once: each gets its own values', async b => {
  const go = async who => { const r = await run(b, { '/': form(), 'POST /in': WELCOME }, { values: { username: who, password: PW } }); ended(r, 'signed_in'); assert.deepEqual(r.posts.map(p => p.params.u), [who]); };
  await Promise.all([go('one@example.com'), go('two@example.com'), go('three@example.com')]);
});

// --- things that break, at each state

const slow = () => form().replace('<button', '<button disabled') + '<script>document.forms[0].p.addEventListener("input", e => { if (e.target.value) window.typed = true; })</script>';
const typed = (b, tab) => until('the values', () => b.eval(tab, 'window.typed === true && document.forms[0].p.value !== ""'));

for (const how of ['closed', 'navigated', 'end']) {
  const act = { closed: (b, t) => b.help('tabs', 'remove', t), navigated: (b, t, u) => b.help('tabs', 'update', t, { url: u + 'away' }), end: (b, t, u, id) => b.daemon.send({ type: 'end', id }) }[how];
  const begin = async (b, page, id, options = {}) => {
    const mount = b.mount({ '/': page, '/away': '<title>Away</title><p>Something else', 'POST /in': async () => { await sleep(6000); return WELCOME; } }), url = `${b.http}/${mount}/`, tab = await b.open(url);
    return { tab, url, mount, running: b.signIn(tab, { values: login, id, ...options }) };
  };
  const over = async (b, x, state) => {
    const r = await x.running;
    if (how === 'closed') return assert.deepEqual([r.done.outcome, r.done.reason, r.done.cleared], state === 'probing' ? ['error', 'no_tab', true] : ['failed', 'page_closed', true]);
    if (how === 'end') { ended(r, 'ended'); return clean(b, x.tab); }
    if (state === 'probing') ended(r, 'error', 'no_form'); else if (state === 'asking') ended(r, 'error', 'no_form'); else ended(r, 'failed', 'page_closed');
    await b.loaded(x.tab, x.url + 'away');
    await clean(b, x.tab, state === "filled" ? 1 : 0);
  };
  test(`${how} while looking for a form`, async b => {
    const id = 'op' + ++b.count, x = await begin(b, '<title>x</title><p>Hello', id);
    await sleep(700); await act(b, x.tab, x.url, id);
    await over(b, x, 'probing');
  });
  test(`${how} while the vault is asked`, async b => {
    const x = await begin(b, form(), undefined, { onForm: async (m, n, id) => { await act(b, x.tab, x.url, id); if (how === 'navigated') { await b.loaded(x.tab, x.url + 'away'); return undefined; } return null; } });
    await over(b, x, 'asking');
    assert.equal(b.posts(x.mount).length, 0);
  });
  test(`${how} while filled and not yet sent`, async b => {
    const id = 'op' + ++b.count, x = await begin(b, slow(), id);
    await typed(b, x.tab); await act(b, x.tab, x.url, id);
    await over(b, x, 'filled');
    assert.equal(b.posts(x.mount).length, 0);
  });
}
test('end after a scripted submit: emptied at once', async b => {
  const mount = b.mount({ '/': scripted('', 60000) }), tab = await b.open(`${b.http}/${mount}/`), id = 'op' + ++b.count, running = b.signIn(tab, { values: login, id });
  await until('the value', () => b.eval(tab, 'f.p.value !== ""'));
  b.daemon.send({ type: 'end', id });
  const t0 = Date.now(), r = await running;
  assert.ok(Date.now() - t0 < 2500);
  ended(r, 'ended');
  await clean(b, tab);
});
test('tab closed after the submit', async b => {
  const mount = b.mount({ '/': form(), 'POST /in': async () => { await sleep(5000); return WELCOME; } }), tab = await b.open(`${b.http}/${mount}/`), running = b.signIn(tab, { values: login });
  await until('the post', () => b.posts(mount).length);
  await b.help('tabs', 'remove', tab);
  ended(await running, 'failed', 'page_closed');
});
test('page replaced while the vault is asked: the new form is asked for anew', async b => {
  const mount = b.mount({ '/': form(), '/second': form('in2'), 'POST /in': WELCOME, 'POST /in2': WELCOME }), url = `${b.http}/${mount}/`, tab = await b.open(url);
  const r = await b.signIn(tab, { values: login, onForm: async (m, n) => { if (n === 1) { await b.help('tabs', 'update', tab, { url: url + 'second' }); await b.loaded(tab, url + 'second'); } } });
  ended(r, 'signed_in');
  assert.deepEqual(r.forms.map(f => f.step), [1, 2]);
  assert.deepEqual(b.posts(mount).map(p => p.path), ['/in2']);
});

for (const state of ['filled and not yet sent', 'a script holds the values']) {
  test(`native host killed while ${state}: page emptied, connected again`, async b => {
    const mount = b.mount({ '/': state.startsWith('filled') ? slow() : scripted('', 60000).replace('f.onsubmit', 'window.typed = true; f.onsubmit') }), tab = await b.open(`${b.http}/${mount}/`);
    b.signIn(tab, { values: login }).catch(() => {});
    await typed(b, tab);
    const old = b.daemon, waiting = old.waiting; old.waiting = [];
    process.kill(old.pid, 'SIGKILL');
    await until('an empty field', () => b.eval(tab, 'document.forms[0].p.value === ""'), 4000);
    await clean(b, tab);
    for (const w of waiting) w.ok({ type: 'done' });
    await until('a new connection', () => b.daemon !== old && b.daemon.seen.some(m => m.type === 'hello'), 75000);
  });
}

// --- the recorded conversations

for (const file of fs.readdirSync(`${FIXTURES}/conversations`)) {
  test(`conversation ${file}`, async b => {
    const talk = fixture(`conversations/${file}`).map(x => ({ from: x.from, m: x.message }));
    const first = talk.find(x => x.m.type === 'form')?.m, last = talk.at(-1).m;
    const after = talk.filter(x => x.m.type === 'form')[1]?.m;
    let codes = 0;
    const pages = {
      '/': !first ? '<title>x</title><p>Hello' : first.needs.includes('code') ? codeForm() : file.startsWith('cancelled') ? slow() : form(),
      'POST /in': after?.needs[0] === 'code' ? codeForm() : last.reason === 'text_message' ? codeForm('We sent a code by SMS') : WELCOME,
      'POST /code': () => (codes++ === 0 && talk.some(x => x.m.rejected) ? codeForm('Wrong. Enter the code from your authenticator app') : WELCOME),
    };
    const mount = b.mount(pages), tab = await b.open(`${b.http}/${mount}/`), id = 'op' + ++b.count;
    const real = m => { const c = JSON.parse(JSON.stringify(m).replaceAll('https://github.com', b.http)); if ('id' in c) c.id = id; if ('tab_id' in c) c.tab_id = tab; return c; };
    let next = b.daemon.next(m => m.id === id);
    for (const [i, { from, m }] of talk.entries()) {
      if (from === 'daemon') {
        const c = real(m);
        if (c.expires_at) c.expires_at = Date.now() + (talk[i + 1].m.stale ? 1000 : 25000);
        if (c.type === 'end' && talk[i - 1].m.type === 'fill') await typed(b, tab);
        b.daemon.send(c);
      } else {
        assert.deepEqual(await next, real(m));
        if (m.type !== 'done') next = b.daemon.next(x => x.id === id && !(x.type === m.type && x.step === m.step));
      }
    }
    await clean(b, tab);
  });
}

// --- the user is left alone

test('no tab was activated, no window opened, no focus taken', async b => {
  const events = await b.events();
  const opened = events.filter(e => e.startsWith('created')).length;
  assert.ok(opened > 5);
  assert.deepEqual(events.filter(e => !e.startsWith('created')), b.firstEvents ?? []);
  assert.equal(opened, b.opened);
});
