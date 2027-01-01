// The pure parts: address groups, word lists, field choice, verdicts.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { isSafeOrigin, looksSameSite, matchTabs } from '../src/address.js';
import { judge } from '../src/judge.js';
import '../src/words.js';
import '../src/fields.js';

const W = globalThis.yggWords, F = globalThis.yggFields;

test('address groups', () => {
  const tabs = [{ id: 1, url: 'https://a.test/x?q=1#f' }, { id: 2, url: 'https://a.test/x?q=2' }, { id: 3, url: 'https://b.test/x' }, { id: 4 }, { id: 5, url: 'about:blank' }, { id: 6, url: 'https://a.test:8443/x' }];
  const ids = (...a) => { const r = matchTabs(...a); return [r.match, ...r.tabs.map(t => t.tab_id)]; };
  assert.deepEqual(ids('https://a.test/x?q=1#f', tabs), ['exact', 1]);
  assert.deepEqual(ids('https://a.test/x?q=1', tabs), ['no_fragment', 1]);
  assert.deepEqual(ids('https://a.test/x?q=9', tabs), ['no_query', 1, 2]);
  assert.deepEqual(ids('HTTPS://A.test:443/x?q=2', tabs), ['exact', 2]);
  assert.deepEqual(ids('https://a.test/else', tabs), ['none']);
  assert.deepEqual(ids('https://a.test/else', tabs, 2), ['origin', 2]);
  assert.deepEqual(ids('https://a.test/x?q=2', tabs, 3), ['none']);
  assert.deepEqual(ids('https://a.test/else', tabs, 6), ['none']);
  assert.deepEqual(ids('https://a.test.evil.test/x', tabs), ['none']);
  assert.deepEqual(ids('about:blank', tabs), ['none']);
  assert.deepEqual(ids('', tabs), ['none']);
  assert.equal(matchTabs('https://user:pw@a.test/x?q=2', [{ id: 1, url: 'https://a.test/x?q=2' }]).match, 'no_query');
});

test('private tabs disclose their mode only for a private-only request', () => {
  const url = 'https://a.test/sign-in';
  const tabs = [true, false, undefined, 'true'].map((incognito, id) => ({ url, incognito, id }));
  assert.ok(matchTabs(url, tabs).tabs.every(t => !('private' in t)));
  assert.deepEqual(matchTabs(url, tabs, undefined, true).tabs.map(t => t.private), [true, undefined, undefined, undefined]);
  assert.deepEqual(matchTabs(url, tabs, 1, true).tabs, [{ tab_id: 1, origin: 'https://a.test', access: true }]);
});

async function background(t) {
  const origin = 'https://a.test', tab = { id: 42, url: origin, incognito: true };
  const messages = [], injections = [], icons = [];
  const event = { addListener() {} };
  let receive, connect, drop;
  const host = { onMessage: { addListener(f) { receive = f; } }, onDisconnect: { addListener(f) { drop = f; } }, postMessage(m) { messages.push(m); } };
  const api = {
    runtime: {
      id: 'fixture', getURL: () => 'chrome-extension://fixture/', getManifest: () => ({ version: '1' }), connectNative: () => host,
      onConnect: { addListener(f) { connect = f; } }, onUpdateAvailable: event, onInstalled: event, onStartup: event,
    },
    tabs: { get: async () => tab, query: async () => [tab], onRemoved: event, onUpdated: event },
    permissions: { contains: async () => true },
    scripting: { async executeScript(m) { injections.push(m.target.tabId); } },
    notifications: { onClicked: event }, alarms: { onAlarm: event, create() {} }, action: { async setIcon(m) { if (!icons.length) await new Promise(ok => setTimeout(ok, 20)); icons.push(m.path[16]); }, async setBadgeText() {}, async setBadgeBackgroundColor() {} },
  };
  const previous = globalThis.chrome;
  globalThis.chrome = api;
  t.after(() => {
    receive?.({ type: 'end', id: 'op' });
    if (previous === undefined) delete globalThis.chrome; else globalThis.chrome = previous;
  });
  await import(`../src/background.js?${encodeURIComponent(t.name)}`);
  const send = async m => { receive(m); await new Promise(resolve => setImmediate(resolve)); };
  const start = { type: 'start', id: 'op', origin, tab_id: tab.id, private_only: true };
  return { origin, tab, messages, injections, icons, send, start, connect, drop: () => drop() };
}

test('the toolbar icon is off until Yggdrasil answers and after it is gone', async t => {
  const { icons, send, drop } = await background(t);
  const settled = () => new Promise(ok => setTimeout(ok, 50));
  await send({ type: 'welcome' }); // while the browser still loads the first icon
  await settled();
  assert.deepEqual(icons, ['off16.png', 'icon16.png']);
  drop();
  await settled();
  assert.equal(icons.at(-1), 'off16.png');
});

test('private tabs are checked again before injection and on every page connection', async t => {
  const { origin, tab, messages, injections, send, start, connect } = await background(t);
  for (const value of [false, undefined]) {
    tab.incognito = value;
    await send(start);
    assert.equal(messages.at(-1).reason, 'private_tab_only');
    assert.deepEqual(injections, []);
  }
  tab.incognito = true;
  await send({ type: 'find_tabs', id: 'find', url: origin, private_only: true });
  assert.equal(messages.at(-1).tabs[0].private, true);
  await send(start);
  assert.deepEqual(injections, [42]);
  let disconnected = false;
  await connect({
    name: 'page', sender: { id: 'fixture', tab: { ...tab, incognito: false }, frameId: 0, origin, url: origin },
    disconnect() { disconnected = true; },
  });
  assert.equal(disconnected, true);
  assert.deepEqual(messages.at(-1), { type: 'done', id: 'op', outcome: 'error', reason: 'private_tab_only', cleared: true });
});

// A synthetic document port. The browser normally closes it on navigation.
function documentPort({ connect, tab, origin }) {
  let report, disconnect;
  const fills = [];
  connect({
    name: 'page', sender: { id: 'fixture', tab, frameId: 0, origin, url: origin },
    onMessage: { addListener(f) { report = f; } }, onDisconnect: { addListener(f) { disconnect = f; } },
    postMessage(m) {
      if (m.t === 'fill') fills.push(m);
      if (m.t === 'end') report({ t: 'cleared', ok: true, touched: false });
    },
    disconnect() { disconnect(); },
  });
  const seen = (needs, more) => report({ t: 'seen', ready: 'complete', route: 0, gone: false, needs, action: origin, sendable: true, unseen: [], ...more });
  return { seen, report, disconnect, fills };
}

test('authenticator: a new form, action or route needs two matching observations', async t => {
  const bg = await background(t);
  const { send, start, messages, origin } = bg;
  await send(start);
  const page = documentPort(bg);
  page.seen(['username']);
  page.seen(['username']);
  assert.equal(messages.at(-1).step, 1);
  await send({ type: 'fill', id: 'op', step: 1, origin, values: { username: 'fixture' } });
  page.report({ t: 'pressed', filled: ['username'] });

  page.seen(['password']);
  page.seen(['code']);
  assert.equal(messages.at(-1).step, 1, 'password and code are different steps');
  const action = 'https://auth.a.test';
  page.seen(['code'], { action });
  assert.equal(messages.at(-1).step, 1, 'form action changed');
  page.seen(['code'], { action, route: 1 });
  assert.equal(messages.at(-1).step, 1, 'the page navigated');
  page.seen(['code'], { action, route: 1 });
  assert.deepEqual(messages.at(-1), { type: 'form', id: 'op', step: 2, origin, action_origin: action, needs: ['code'], rejected: false });
  const reply = { type: 'fill', id: 'op', origin, step: 2, values: { code: '123456' }, expires_at: Date.now() + 20000 };
  await send(reply);
  page.report({ t: 'stale' });
  assert.equal(messages.at(-1).step, 3);
  assert.equal(messages.at(-1).stale, true);
  await send(reply);
  assert.equal(page.fills.length, 2, 'late reply to the expired step was ignored');
  await send({ ...reply, step: 3, values: { code: '654321' } });
  assert.deepEqual(page.fills.map(m => m.values), [{ username: 'fixture' }, { code: '123456' }, { code: '654321' }]);
});

test('authenticator: navigation during approval discards the old code and checks delivery again', async t => {
  const bg = await background(t);
  const { send, start, messages, origin } = bg;
  await send(start);
  const first = documentPort(bg);
  first.seen(['code']);
  first.seen(['code'], { route: 1 });
  assert.equal(messages.some(m => m.type === 'form'), false, 'the first route did not confirm the second');
  first.seen(['code'], { route: 1 });
  assert.equal(messages.at(-1).step, 1);
  first.disconnect();
  await send({ type: 'fill', id: 'op', origin, step: 1, values: { code: '123456' }, expires_at: Date.now() + 20000 });
  const next = documentPort(bg);
  first.report({ t: 'refused', outcome: 'failed', reason: 'page_closed' });
  next.seen(['code'], { codeBy: 'email_code' });
  next.seen(['code'], { codeBy: 'email_code' });
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(messages.at(-1), { type: 'done', id: 'op', outcome: 'needs_user', reason: 'email_code', cleared: true });
  assert.deepEqual([...first.fills, ...next.fills], []);
});

test('safe origins', () => {
  for (const o of ['https://a.test', 'https://a.test:8443', 'http://localhost', 'http://localhost:3000', 'http://127.0.0.1:1', 'http://[::1]:5']) assert.equal(isSafeOrigin(o), true, o);
  for (const o of ['http://a.test', 'http://localhost.a.test', 'http://127.0.0.2', 'http://10.0.0.1', 'null', '', undefined, 'https://a.test/path', 'ftp://localhost', 'file://', 'javascript:1']) assert.equal(isSafeOrigin(o), false, String(o));
});

test('same site, roughly', () => {
  assert.ok(looksSameSite('https://login.a.test', 'https://www.a.test'));
  assert.ok(!looksSameSite('https://a.test', 'https://b.test'));
  assert.ok(!looksSameSite('http://127.0.0.1', 'http://10.0.0.1'));
  assert.ok(!looksSameSite('http://localhost', 'http://127.0.0.1'));
});

test('how a code arrives', () => {
  const cases = {
    text_message: ['We sent a text message to your phone', 'Enter the code we texted you', 'Code sent to •••• 1234', 'Wir haben eine SMS gesendet', 'Code an Ihre Handynummer gesendet', 'Un code a été envoyé par SMS', 'Numéro de téléphone', 'Te enviamos un mensaje de texto', 'We are calling you now, a phone call'],
    email_code: ['We emailed a code. Check your email', 'Code sent to m***@example.com', 'Wir haben dir eine E-Mail geschickt', 'Consultez votre courriel', 'Revisa tu correo electrónico', 'Look in your inbox'],
    null: ['Enter the 6-digit code', 'Enter the code from your authenticator app, or the one we sent by SMS', 'Authentication code', 'Two-factor authentication', 'Öffnen Sie Ihre Authentifizierungs-App', "Application d'authentification", 'Aplicación de autenticación', '', 'Code from your app, not from an email'],
  };
  for (const [want, texts] of Object.entries(cases)) for (const t of texts) assert.equal(String(W.codeBy(t)), want, t);
});

test('what a page waits for', () => {
  const cases = {
    push: ['Check your phone', 'We sent a notification to your iPhone. Tap Yes', 'Approve the sign-in request', 'Bestätige die Anmeldung auf deinem Handy', 'Approuvez la notification sur votre téléphone', 'Aprueba la notificación en tu teléfono'],
    hardware_key: ['Insert your security key', 'Touch your security key', 'Verify with your passkey', 'Stecken Sie Ihren Sicherheitsschlüssel ein', 'Utilisez votre clé de sécurité', 'Usa tu llave de seguridad'],
    email_code: ['We sent a link to mo@example.com', 'Check your inbox'],
    text_message: ['We have sent an SMS'],
    null: ['Welcome back', 'Your orders', 'Create a passkey for faster sign-in', 'Security', 'Contact us by email', ''],
  };
  for (const [want, texts] of Object.entries(cases)) for (const t of texts) assert.equal(String(W.waitsFor(t)), want, t);
});

test('buttons', () => {
  for (const t of ['Sign in', 'Log In', 'Login', 'Next', 'Continue', 'Verify', 'Submit', 'Anmelden', 'Einloggen', 'Weiter', 'Se connecter', 'Suivant', 'Iniciar sesión', 'Siguiente', 'Sign in to GitHub', 'Bestätigen']) assert.equal(W.rateButton(t), 2, t);
  for (const t of ['Sign in with Google', 'Continue with Apple', 'Mit Google anmelden', 'Forgot password?', 'Sign up', 'Create account', 'Show', 'Cancel', 'Resend code', 'Use a passkey instead', 'Passwort vergessen?', 'Accept all cookies', 'Send me a code', 'Continue with phone', 'Mit Handy anmelden', 'Continuer avec téléphone', 'Continuar con teléfono']) assert.equal(W.rateButton(t), 0, t);
  assert.equal(W.rateButton(''), 1);
});

test('failure words', () => {
  for (const t of ['Incorrect username or password.', 'Invalid credentials', "That password isn't right. Try again", 'Wrong code', 'Your login attempt was not successful', 'The code you entered is incorrect', 'Login failed', "We couldn’t sign you in", 'The email or password didn’t match', 'Benutzername oder Passwort falsch', 'Anmeldung fehlgeschlagen', 'Der Code ist ungültig', 'Identifiants incorrects', 'Échec de la connexion', 'Le code est invalide', 'Contraseña incorrecta', 'El código no es válido', 'Error al iniciar sesión']) assert.ok(W.saysFailed(t), t);
  for (const t of ['Welcome back', 'Forgot password?', 'Enter your password', '2 failed login attempts since your last login', 'Letzte fehlgeschlagene Anmeldung: gestern', 'Your password was changed', 'Passwort ändern', 'Codes are valid for 30 seconds', '', 'Sign in']) assert.ok(!W.saysFailed(t), t);
});

test('busy pages', () => {
  for (const t of ['', '  ', 'Loading…', 'Please wait while we sign you in', 'Redirecting...', 'Bitte warten', 'Chargement…']) assert.ok(W.isBusy(t), t);
  for (const t of ['Welcome', 'Loading docks for sale '.repeat(20)]) assert.ok(!W.isBusy(t), t);
});

test('captcha addresses', () => {
  for (const u of ['https://www.google.com/recaptcha/api2/anchor?k=1', 'https://www.recaptcha.net/recaptcha/enterprise/bframe?x', 'https://newassets.hcaptcha.com/captcha/v1/x', 'https://challenges.cloudflare.com/cdn-cgi/x', 'https://client-api.arkoselabs.com/fc/', 'https://geo.captcha-delivery.com/captcha/?x=1']) assert.ok(W.isCaptchaAddress(u), u);
  for (const u of ['https://www.google.com/recaptcha/api2/anchor?k=1&size=invisible', 'https://example.com/hcaptcha.com/', 'https://evilhcaptcha.com/', '']) assert.ok(!W.isCaptchaAddress(u), u);
});

const input = (type, more = {}) => ({ type, ac: '', hint: '', max: -1, form: 1, digit: false, ...more });
const pick = (...list) => { const r = F.choose(list); return r.problem ?? [r.username, r.password, r.code ?? r.boxes]; };

test('field choice', () => {
  const pw = more => input('password', more), text = (hint, more) => input('text', { hint, ...more });
  assert.deepEqual(pick(text('q search'), text('u', { ac: 'username' }), pw()), [1, 2, null]);
  assert.deepEqual(pick(text('email'), pw()), [0, 1, null]);
  assert.deepEqual(pick(text('x'), text('y'), pw()), [1, 2, null]);
  assert.deepEqual(pick(pw(), text('email', { form: 2 })), [null, 0, null]);
  assert.deepEqual(pick(text('email')), [0, null, null]);
  assert.deepEqual(pick(text('search users')), [null, null, null]);
  assert.deepEqual(pick(pw(), pw()), 'ambiguous_form');
  assert.deepEqual(pick(pw({ ac: 'new-password' }), pw({ ac: 'new-password' })), 'ambiguous_form');
  assert.deepEqual(pick(text('email'), pw({ ac: 'new-password' })), 'ambiguous_form');
  assert.deepEqual(pick(pw(), pw({ ac: 'new-password' })), 'ambiguous_form');
  assert.deepEqual(pick(pw({ ac: 'current-password' }), pw({ ac: 'new-password' })), 'ambiguous_form', 'change of password');
  assert.deepEqual(pick(text('login'), pw({ ac: 'current-password' }), text('email', { form: 2 }), pw({ form: 2 }), pw({ form: 2 })), [0, 1, null]);
  assert.deepEqual(pick(text('email', { form: 2 }), pw({ form: 2, ac: 'new-password' }), text('login'), pw()), [2, 3, null]);
  assert.deepEqual(pick(input('text', { ac: 'one-time-code' })), [null, null, 0]);
  assert.deepEqual(pick(input('tel', { hint: 'verification code' })), [null, null, 0]);
  assert.deepEqual(pick(pw({ hint: 'one time password' })), [null, null, 0]);
  assert.deepEqual(pick(text('user'), pw({ hint: 'authentication password' })), [0, 1, null], 'a password is not taken for a code');
  assert.deepEqual(pick(text('user'), pw({ hint: 'online passcode' })), [0, 1, null]);
  assert.deepEqual(pick(text('zip code')), [null, null, null]);
  assert.deepEqual(pick(text('promo code'), text('user'), pw()), [1, 2, null]);
  assert.deepEqual(pick(text('email'), pw({ ac: 'new-password', signIn: true })), [0, 1, null]);
  assert.deepEqual(pick(text('email'), pw({ ac: 'new-password', signIn: true }), pw({ ac: 'new-password', signIn: true })), 'ambiguous_form');
  assert.deepEqual(pick(text('password email', { own: 'email' }), pw()), [0, 1, null]);
  assert.deepEqual(pick(text('code email', { own: 'email' })), [0, null, null]);
  assert.deepEqual(pick(...Array(6).fill(input('text', { tiny: true }))), [null, null, [0, 1, 2, 3, 4, 5]]);
  const box = more => input('text', { max: 1, ...more });
  assert.deepEqual(pick(...Array(6).fill(box())), [null, null, [0, 1, 2, 3, 4, 5]]);
  assert.deepEqual(pick(...Array(6).fill(input('text', { digit: true }))), [null, null, [0, 1, 2, 3, 4, 5]]);
  assert.deepEqual(pick(...Array(3).fill(box())), [null, null, null]);
  assert.deepEqual(pick(...Array(11).fill(box())), [null, null, null]);
  assert.deepEqual(pick(...Array(3).fill(box()), ...Array(3).fill(box({ form: 2 }))), [null, null, null]);
});

test('hints', () => {
  assert.equal(W.hint('userOtp_code'), 'user otp code');
  assert.ok(W.isCode(W.hint('user[otp_attempt]'), false));
  assert.ok(W.isCode(W.hint('Bestätigungscode'), false));
  assert.ok(!W.isCode(W.hint('postal_code'), false));
});

test('authenticator: split fields, competing forms and non-app challenges', () => {
  const first = input('tel', { ac: 'one-time-code', max: 6 });
  const rest = Array(5).fill(input('text', { max: 1 }));
  assert.deepEqual(pick(first, ...rest), [null, null, [0, 1, 2, 3, 4, 5]]);
  assert.equal(pick(input('password', { form: 2 }), first, ...rest), 'ambiguous_form');
  assert.equal(pick(...rest, ...rest.map(d => ({ ...d, form: 2 }))), 'ambiguous_form');
  assert.equal(pick(first, input('tel', { ac: 'one-time-code', form: 2 })), 'ambiguous_form');
  assert.equal(W.codeBy('Enter your recovery code'), 'unknown');
  assert.equal(W.codeBy('Enter one of your backup codes'), 'unknown');
  assert.equal(W.codeBy('Approve this sign-in in your authenticator app'), 'push');
  assert.equal(W.codeBy('Touch your security key to verify'), 'hardware_key');
  const prompt = 'Enter the code from your authenticator app';
  for (const name of ['email', 'username', 'password', 'postal code', 'coupon', 'search']) assert.equal(W.appCodePrompt(prompt, name), false);
  assert.equal(W.appCodePrompt('Enter your PIN', 'pin'), false);
  assert.equal(W.appCodePrompt(prompt, 'pin'), true);
});

test('codes that fit', () => {
  const list = [input('text', { max: 6 })], one = { code: 0, boxes: null };
  assert.ok(F.fits('123456', one, list)); assert.ok(!F.fits('12345678', one, list)); assert.ok(F.fits('R7K2M', one, list));
  assert.ok(F.fits('123456', { boxes: [0, 1, 2, 3, 4, 5] }, [])); assert.ok(!F.fits('12345', { boxes: [0, 1, 2, 3, 4, 5] }, []));
});

test('verdicts', () => {
  const seen = more => ({ needs: [], problem: null, codeBy: null, error: false, captcha: null, gone: false, reset: false, waitsFor: null, busy: false, ...more });
  const op = more => ({ given: ['username', 'password'], changed: false, sameSite: true, age: 1000, ...more });
  const user = reason => ({ outcome: 'needs_user', reason }), rejected = { outcome: 'failed', reason: 'rejected' }, both = ['username', 'password'];
  for (const [s, o, want] of [
    [{ needs: both }, {}, null],
    [{ needs: both, error: true }, {}, rejected],
    [{ needs: both }, { changed: true }, rejected],
    [{ needs: both }, { changed: true, sameSite: false }, { form: true, rejected: false }],
    [{ needs: both, captcha: 'new' }, { changed: true }, user('captcha')],
    [{ needs: both, captcha: 'old' }, {}, null],
    [{ needs: both, captcha: 'old' }, { age: 6000 }, user('captcha')],
    [{ needs: ['code'] }, { changed: true }, { form: true, rejected: false }],
    [{ needs: ['code'], codeBy: 'email_code' }, { changed: true }, user('email_code')],
    [{ needs: ['code'] }, { given: ['code'] }, null],
    [{ needs: ['code'] }, { given: ['code'], changed: true }, { form: true, rejected: true }],
    [{ needs: ['code'], error: true }, { given: ['code'] }, { form: true, rejected: true }],
    [{ needs: ['code'], emptied: true }, { given: ['code'] }, null],
    [{ needs: ['code'], emptied: true }, { given: ['code'], age: 6000 }, { form: true, rejected: true }],
    [{ needs: ['code'], reset: true }, { given: ['code'] }, { form: true, rejected: true }],
    [{ needs: [...both, 'code'] }, { given: [...both, 'code'], changed: true }, rejected],
    [{ needs: ['username'] }, { given: ['username'], changed: true }, rejected],
    [{ needs: ['username'], gone: true }, {}, { outcome: 'signed_in' }],
    [{ gone: true }, {}, { outcome: 'signed_in' }],
    [{ gone: true, busy: true }, {}, { weak: { outcome: 'signed_in' } }],
    [{}, { changed: true }, { outcome: 'signed_in' }],
    [{}, {}, null],
    [{}, { given: ['username'], changed: true }, null],
    [{ waitsFor: 'push' }, { changed: true }, user('push')],
    [{ failed: 'short' }, { changed: true }, rejected],
    [{ failed: 'long' }, { changed: true }, { outcome: 'failed', reason: 'unclear' }],
    [{ failed: 'short' }, { changed: true, sameSite: false }, { outcome: 'failed', reason: 'unclear' }],
    [{ failed: 'short', gone: true }, {}, rejected],
    [{ unseen: ['password'] }, { changed: true }, { outcome: 'signed_in' }],
    [{ unseen: ['password'] }, { given: ['username'], changed: true }, { outcome: 'error', reason: 'tab_hidden' }],
    [{ codeish: true }, { changed: true }, user('unknown')],
    [{ unseen: ['code'] }, { changed: true }, { outcome: 'error', reason: 'tab_hidden' }],
    [{ needs: ['code'], stale: true }, { given: ['code'], age: 1000 }, null],
    [{ needs: ['code'], stale: true }, { given: ['code'], age: 6000 }, { form: true, rejected: true }],
    [{ needs: both, stale: true }, { age: 6000 }, null],
    [{ gone: true, busy: true, spinner: true }, {}, { weak: { outcome: 'signed_in' }, soon: true }],
    [{ problem: 'ambiguous_form' }, { changed: true }, user('unknown')],
  ]) assert.deepEqual(judge(seen(s), op(o)), want, JSON.stringify([s, o]));
});
