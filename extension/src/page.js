'use strict';
// Runs in the sign-in page, in the isolated world: page scripts see the fields, not these variables.
// It reads the form, fills it, presses the button and empties it again. It never reports a value or any text of the page.
// Hidden pages have slow timers, so the background sends "check"; the only timer here is a last resort.
(() => {
  const api = globalThis.browser ?? globalThis.chrome;
  const W = globalThis.yggWords, F = globalThis.yggFields;
  const HOLD = 5000, BUTTON = 2000, LAST_RESORT = 20000, CODE_MARGIN = 2000, NEAR_TEXT = 800, PAGE_TEXT = 4000;
  const port = api.runtime.connect({ name: 'page' });

  // A form lets its fields shadow its own properties (<input name=action>), so go through the prototypes.
  const attr = (el, name) => Element.prototype.getAttribute.call(el, name) ?? '';
  const has = (el, name) => Element.prototype.hasAttribute.call(el, name);
  const ownerDocument = Object.getOwnPropertyDescriptor(Node.prototype, 'ownerDocument').get;
  const docOf = el => ownerDocument.call(el);
  const up = n => n.parentNode ?? (n.nodeType === 11 ? n.host : null);

  // --- reading the page

  const HOSTS = /-|^(article|aside|blockquote|body|div|footer|h[1-6]|header|main|nav|p|section|span)$/;
  function shadowOf(el) {
    if (!HOSTS.test(el.localName)) return null;
    try { return el.openOrClosedShadowRoot ?? api.dom?.openOrClosedShadowRoot(el) ?? el.shadowRoot; } catch { return el.shadowRoot; }
  }
  /** The document of a frame, if it is of our own origin. */
  function frameOf(el) {
    try { return el.contentWindow.location.origin === location.origin ? el.contentDocument : null; } catch { return null; }
  }
  /** Every element in document order, through shadow roots and frames of the same origin, never into other frames. */
  function* elements(root) {
    for (const el of root.querySelectorAll('*')) {
      yield el;
      const shadow = shadowOf(el);
      if (shadow) yield* elements(shadow);
      if (el.localName === 'iframe' || el.localName === 'frame') {
        const inner = visible(el) ? frameOf(el) : null;
        if (inner) yield* elements(inner);
      }
    }
  }
  /** Still part of the document its window or frame shows? */
  function live(el) {
    try { return el.isConnected && docOf(el).defaultView?.document === docOf(el); } catch { return false; }
  }
  function visible(el) {
    if (!live(el)) return false;
    const r = el.getBoundingClientRect(), view = docOf(el).defaultView;
    if (r.width <= 1 || r.height <= 1 || r.right + view.scrollX <= 0 || r.bottom + view.scrollY <= 0) return false;
    if (el.checkVisibility && !el.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true, opacityProperty: true, visibilityProperty: true })) return false;
    const s = view.getComputedStyle(el);
    return s.visibility === 'visible' && Number(s.opacity) > 0.01;
  }
  const concealed = el => { for (let n = el; n; n = up(n)) if (n.nodeType === 1 && (attr(n, 'aria-hidden') === 'true' || has(n, 'inert'))) return true; return false; };

  const SKIP = new Set(['script', 'style', 'noscript', 'template', 'select', 'textarea', 'svg']);
  /** Visible text below a node, up to a limit. Links and buttons only offer other ways, so they can be left out. */
  function textOf(node, limit, controls) {
    let out = '';
    (function walk(n) {
      if (out.length > limit) return;
      if (n.nodeType === 3) { if (n.data.trim()) out += ' ' + n.data; return; }
      if (n.nodeType === 1) {
        if (SKIP.has(n.localName) || (!controls && (['a', 'button', 'footer', 'nav'].includes(n.localName) || /^(button|link)$/.test(attr(n, 'role'))))) return;
        if (n.checkVisibility && !n.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true, visibilityProperty: true })) return;
      }
      if (n.localName === 'iframe') { const inner = frameOf(n)?.body; return inner ? walk(inner) : undefined; }
      const shadow = n.nodeType === 1 ? shadowOf(n) : null;
      if (shadow) for (const c of shadow.childNodes) walk(c);
      for (const c of n.childNodes) walk(c);
    })(node);
    return out;
  }
  const byIds = (el, ids) => ids.split(/\s+/).map(id => (id && el.getRootNode().getElementById?.(id)?.textContent) || '').join(' ');
  const labelOf = el => [attr(el, 'aria-label'), byIds(el, attr(el, 'aria-labelledby')), ...[...(el.labels ?? [])].map(l => l.textContent)].join(' ');
  const formOf = el => el.form ?? null;

  function describe(el) {
    return {
      type: el.type, ac: attr(el, 'autocomplete').toLowerCase().trim().replace(/\s+/g, ' '), max: el.maxLength, form: formOf(el) ?? el.getRootNode(),
      hint: W.hint([attr(el, 'name'), attr(el, 'id'), attr(el, 'placeholder'), labelOf(el)].join(' ')),
      digit: /^\W*(please enter )?(\w+ )?(digit|character|ziffer|zeichen|chiffre|digito|caracter)\b/.test(W.plain(attr(el, 'aria-label'))) && /\d/.test(attr(el, 'aria-label')),
    };
  }

  const buttonText = b => b.localName === 'input' ? b.value || attr(b, 'alt') || attr(b, 'aria-label') : textOf(b, 200, true).trim() || attr(b, 'aria-label') || attr(b, 'title');
  const isSubmit = b => (b.localName === 'button' && b.type === 'submit') || (b.localName === 'input' && ['submit', 'image'].includes(b.type));
  const isButton = el => el.localName === 'button' || (el.localName === 'input' && ['submit', 'image', 'button'].includes(el.type)) || (attr(el, 'role') === 'button' && !has(el, 'href'));
  const isOff = b => b.matches(':disabled') || attr(b, 'aria-disabled') === 'true';

  /** The button that sends this form, or null. */
  function pickButton(field, form, all) {
    const rate = b => W.rateButton(buttonText(b));
    const best = list => {
      const rated = list.map(b => ({ b, r: rate(b) })).filter(x => x.r > 0);
      return (rated.find(x => x.r === 2) ?? rated.find(x => buttonText(x.b)) ?? rated[0])?.b ?? null;
    };
    const buttons = all.filter(el => isButton(el) && visible(el) && !concealed(el));
    if (form) {
      const mine = buttons.filter(b => formOf(b) === form || (b.form === undefined && form.contains(b)));
      const submits = mine.filter(isSubmit);
      return best(submits.filter(b => rate(b) === 2)) ?? (submits.some(b => rate(b) > 0) ? best(submits) : mine.find(b => rate(b) === 2) ?? null);
    }
    for (let n = up(field); n; n = up(n)) {
      if (n.nodeType !== 1) continue;
      const inside = buttons.filter(b => { for (let p = b; p; p = up(p)) if (p === n) return true; return false; });
      const hit = inside.find(b => rate(b) === 2) ?? inside.filter(isSubmit).find(b => rate(b) > 0);
      if (hit) return hit;
    }
    return null;
  }

  /** Where the values would go: { origin, get, away }. `away` means a new window or tab would open. */
  function targetOf(form, button) {
    if (!form) return { origin: location.origin, get: false, away: false };
    const doc = docOf(form), own = button && isSubmit(button);
    const pick = (b, f) => (own && has(button, b) ? attr(button, b) : attr(form, f)).trim();
    const to = pick('formaction', 'action');
    let origin = 'null';
    try { const u = new URL(to || doc.URL, to ? doc.baseURI : undefined); origin = u.protocol === 'javascript:' ? doc.defaultView.location.origin : u.origin; } catch { /* stays null */ }
    const name = own && has(button, 'formtarget') ? attr(button, 'formtarget') : has(form, 'target') ? attr(form, 'target') : attr(doc.querySelector('base[target]') ?? doc.documentElement, 'target');
    const frames = [...doc.querySelectorAll('iframe[name],frame[name]')].map(f => attr(f, 'name'));
    return { origin, get: !/^(post|dialog)$/i.test(pick('formmethod', 'method')), away: !(!name || /^_(self|parent|top)$/i.test(name) || frames.includes(name)) };
  }

  function nearText(el, others) {
    let text = labelOf(el);
    for (let n = up(el); n; n = up(n)) {
      if (n.nodeType !== 1) continue;
      if (others.some(o => { for (let p = o; p; p = up(p)) if (p === n) return true; return false; })) break;
      const t = textOf(n, NEAR_TEXT, false);
      if (t.length > NEAR_TEXT && text.trim().length > 40) break;
      text = labelOf(el) + ' ' + t;
      if (t.length > NEAR_TEXT) break;
    }
    return text;
  }

  /** The sign-in form shown now. */
  function findForm(all) {
    const inputs = all.filter(el => el.localName === 'input' && !el.matches(':disabled') && !el.readOnly && visible(el) && !concealed(el));
    const list = inputs.map(describe), found = F.choose(list);
    const none = { needs: [], problem: found.problem };
    if (found.problem) return none;
    const at = i => (i === null ? null : inputs[i]);
    const username = at(found.username), password = at(found.password);
    const code = found.boxes ? found.boxes.map(at) : found.code === null ? null : [at(found.code)];
    const main = password ?? code?.[0] ?? username;
    if (!main) return none;
    const form = formOf(main), button = pickButton(main, form, all);
    const about = () => [form ? buttonsText(form, all) : button ? buttonText(button) : ''].join(' ');
    if (password && list[found.password].ac !== 'current-password' && W.isSignUp(about())) return { needs: [], problem: 'ambiguous_form' };
    if (main === username) {
      const d = list[found.username];
      const words = (form ? textOf(form, NEAR_TEXT, true) : '') + ' ' + (button ? buttonText(button) : '');
      if (W.isSignUp(about())) return none;
      if (!d.ac.split(' ').includes('username') && (W.isNewsletter(words) || !((button && W.rateButton(buttonText(button)) === 2) || W.isLogin(words)))) return none;
    }
    const needs = [username && 'username', password && 'password', code && 'code'].filter(Boolean);
    return {
      needs, username, password, code, form, button, main, problem: null, target: targetOf(form, button),
      codeBy: code ? W.codeBy(nearText(code[0], inputs.filter(i => !code.includes(i)))) : null,
      fits: value => F.fits(value, found, list),
    };
  }
  const buttonsText = (form, all) => all.filter(b => isButton(b) && formOf(b) === form && visible(b)).map(buttonText).join(' ');

  const errorsIn = all => {
    const found = new Map();
    for (const el of all) {
      const role = attr(el, 'role') === 'alert', invalid = attr(el, 'aria-invalid') === 'true';
      const named = /(^|[-_ ])(errors?|invalid|alert-danger|danger)([-_ ]|$)/i.test(attr(el, 'class') + ' ' + attr(el, 'id')) && !['body', 'html', 'form'].includes(el.localName);
      if (!(role || invalid || named) || !visible(el)) continue;
      const text = invalid ? '' : textOf(el, 400, true).trim();
      if (invalid || (text && text.length < 300 && !W.isBusy(text))) found.set(el, (invalid ? '!' : '') + text);
    }
    return found;
  };
  const captchasIn = all => all.filter(el => el.localName === 'iframe' && W.isCaptchaAddress(attr(el, 'src')) && visible(el) && !concealed(el) && el.getBoundingClientRect().height > 40);
  const spinner = el => (attr(el, 'aria-busy') === 'true' || el.localName === 'progress' || attr(el, 'role') === 'progressbar' ||
    /(^|[-_ ])(spinner|loading|loader)([-_ ]|$)/i.test(attr(el, 'class'))) && !['body', 'html'].includes(el.localName) && visible(el);

  // --- filling

  let secrets = new Set(); // fields that may hold a password or a code: elements, never values
  let shown = [];          // all fields of the last fill, to see them leave
  let step = null;         // { m, found, since } while a disabled button is watched
  let sent = null;         // { at, script, wiped, errors, captchas } once pressed
  let timer = 0, over = false;
  const say = m => { try { port.postMessage(m); } catch { /* the background is gone; onDisconnect empties the fields */ } };
  const flush = async () => { for (let i = 0; i < 8; i++) await null; }; // lets the page's promise jobs run, but no other task

  const setNative = (el, v) => { el.value = v; }; // from here this is the browser's own setter, so frameworks notice the change
  function fire(el, type, more) {
    const V = docOf(el).defaultView;
    if (!V) return;
    const base = { bubbles: !['focus', 'blur'].includes(type), composed: true };
    const E = type === 'input' ? V.InputEvent : /^key/.test(type) ? V.KeyboardEvent : /^(focus|blur)/.test(type) ? V.FocusEvent : V.Event;
    el.dispatchEvent(new E(type, { ...base, ...more }));
  }
  async function put(el, value, box) {
    // Announced, not done: real focus() could take the keyboard from the user.
    fire(el, 'focus'); fire(el, 'focusin');
    if (!box) fire(el, 'keydown', { key: 'Unidentified' });
    setNative(el, value);
    fire(el, 'input', { inputType: 'insertText', data: box ? value : null });
    if (!box) fire(el, 'keyup', { key: 'Unidentified' });
    fire(el, 'change'); fire(el, 'blur'); fire(el, 'focusout');
    await flush();
  }

  /** Firefox takes the elements of a frame away when it loads another page: touching one throws. */
  function safely(fn, otherwise) { try { return fn(); } catch { return otherwise; } }
  /** Empties every secret field. With events, frameworks drop their own copy as well. True if all read back empty. */
  function wipe(events) {
    for (const el of secrets) safely(() => {
      const held = el.value !== '' || attr(el, 'value') !== '';
      if (el.value !== '') setNative(el, '');
      if (attr(el, 'value') !== '') el.setAttribute('value', '');
      if (events && (held || events === 'always') && el.isConnected) { fire(el, 'input', { inputType: 'deleteContentBackward', data: null }); fire(el, 'change'); }
    });
    return isClean();
  }
  const isClean = () => [...secrets].every(el => safely(() => el.value === '' && attr(el, 'value') === '', true));
  /** A framework may have replaced a field by a new one that still shows the value. */
  function adopt(all) {
    if (!secrets.size) return;
    for (const el of all) if (el.localName === 'input' && el.type === 'password' && (el.value !== '' || attr(el, 'value') !== '')) secrets.add(el);
    const codes = [...secrets].filter(el => safely(() => el.type !== 'password' && !el.isConnected, false));
    if (codes.length) for (const el of all) {
      if (el.localName === 'input' && !secrets.has(el) && el.value !== '' && codes.some(c => attr(c, 'name') === attr(el, 'name') && attr(c, 'id') === attr(el, 'id') && c.type === el.type)) secrets.add(el);
    }
  }

  let guard = null; // what a submit event did: { event, data, blocked }
  const heard = new Set();
  function listen(el) {
    const add = t => {
      if (heard.has(t)) return;
      heard.add(t);
      t.addEventListener('submit', onSubmit, true);
      t.addEventListener('formdata', onData, true);
    };
    for (let n = el; n; n = up(n)) if (n.nodeType === 11 || n.nodeType === 9) add(n);
    const view = docOf(el).defaultView;
    if (view !== window && !heard.has(view)) { heard.add(view); view.addEventListener('pagehide', onFrameHide, true); }
  }
  function onData() { if (guard) guard.data = true; }
  /** The last look at where the browser itself is about to send the values. A GET form would put them into the address. */
  function wrongWay(e) {
    const to = targetOf(e.target, e.submitter);
    if (to.origin !== guard.action) return ['error', 'cross_site_form'];
    return to.away || (to.get && guard.secret) ? ['error', 'no_submit'] : null;
  }
  function onSubmit(event) {
    if (!guard || (guard.form && event.target !== guard.form) || sent?.wiped) return; // a form of the site's own, later
    guard.event = event;
    const t = event.currentTarget, last = t.nodeType === 9 ? t.defaultView : t;
    last.addEventListener('submit', e => { // registered this late, it runs after the page's own handlers
      if (!guard || e.defaultPrevented) return;
      guard.blocked = wrongWay(e);
      if (guard.blocked) e.preventDefault();
    }, { once: true });
  }
  /** A code field may send itself when the last digit is in. */
  const sentItself = () => guard.event || (guard.codeOnly && (guard.data || shown.some(el => safely(() => el.matches(':disabled'), true))));

  function refuse(outcome, reason) {
    step = null;
    wipe(true);
    say({ t: 'refused', outcome, reason });
  }

  /** Is this still the form that was reported? Null, or what to answer. */
  function broken({ m, found }) {
    if (location.origin !== m.origin) return ['failed', 'page_closed'];
    const fields = [found.username, found.password, ...(found.code ?? [])].filter(Boolean);
    if (!fields.every(live)) return ['failed', 'page_closed'];
    if (found.password && found.password.type !== 'password') return ['failed', 'page_closed'];
    const form = formOf(found.main);
    if (form !== found.form) return ['failed', 'page_closed'];
    found.button = pickButton(found.main, form, [...elements(document)]);
    found.target = targetOf(form, found.button);
    if (found.target.origin !== m.action) return ['error', 'cross_site_form'];
    if (found.target.away || (!form && !found.button)) return ['error', 'no_submit'];
    return null;
  }
  const late = m => m.values.code !== undefined && !(Date.now() < m.expires_at - CODE_MARGIN);
  function stale() { step = null; wipe(true); say({ t: 'stale' }); }

  async function fill(m) {
    const all = [...elements(document)], found = findForm(all), v = m.values;
    if (location.origin !== m.origin) return refuse('failed', 'page_closed');
    if (!m.needs.every(n => found.needs.includes(n))) return refuse('failed', 'page_closed');
    step = { m, found };
    const wrong = broken(step);
    if (wrong) return refuse(...wrong);
    if (late(m)) return stale();
    if (v.code !== undefined && (!found.code || !found.fits(v.code))) return refuse('needs_user', 'unknown');
    if (v.password === undefined && v.code === undefined && v.username === undefined) return refuse('needs_user', 'unknown');

    guard = { form: found.form, action: m.action, event: null, data: false, blocked: null, secret: v.password !== undefined || v.code !== undefined, codeOnly: m.needs.length === 1 && m.needs[0] === 'code' };
    sent = null;
    shown = [];
    listen(found.main);
    clearTimeout(timer);
    timer = setTimeout(() => { step = null; wipe(true); }, LAST_RESORT);

    const jobs = [];
    if (v.username !== undefined && found.username.value !== v.username) jobs.push(['username', found.username, v.username]);
    if (v.password !== undefined) jobs.push(['password', found.password, v.password]);
    if (v.code !== undefined) (found.code.length > 1 ? [...v.code] : [v.code]).forEach((c, i) => jobs.push(['code', found.code[i], c, found.code.length > 1]));
    if (found.username) shown.push(found.username);
    for (const [kind, el, value, box] of jobs) {
      const bad = broken(step); // the page's code ran since the last look
      if (bad) return refuse(...bad);
      if (kind !== 'username') { secrets.add(el); shown.push(el); }
      // Browsers remember what was in plain text fields of a sent form and offer it again.
      if (kind === 'code' && attr(el, 'autocomplete') !== 'one-time-code') el.setAttribute('autocomplete', 'off');
      await put(el, value, box);
      if (over) return wipe(false);
      if (guard.event) break;
    }
    adopt([...elements(document)]);
    if (guard.blocked) return refuse(...guard.blocked);
    if (sentItself()) return pressed(); // pressing the button would send the code twice
    const plain = s => s.replace(/[\s-]/g, '').toLowerCase();
    if (jobs.some(([kind, el, value]) => (kind === 'password' ? el.value !== value : plain(el.value) !== plain(value)))) {
      const gone = shown.every(el => !visible(el));
      return gone && v.code !== undefined ? pressed() : refuse(...(broken(step) ?? ['needs_user', 'unknown']));
    }
    press();
  }

  function press() {
    const { m, found } = step;
    const wrong = broken(step);
    if (wrong) return refuse(...wrong);
    if (late(m)) return stale();
    if (found.button && isOff(found.button)) {
      step.since ??= performance.now();
      if (performance.now() - step.since < BUTTON) return;
      return captchasIn([...elements(document)]).length ? refuse('needs_user', 'captcha') : refuse('error', 'no_submit');
    }
    const form = found.form, native = form && (!found.button || isSubmit(found.button));
    // An invalid form would not be sent; the browser would move the focus into it and show a bubble.
    if (native && !has(form, 'novalidate') && !(found.button && has(found.button, 'formnovalidate')) && !HTMLFormElement.prototype.checkValidity.call(form)) return refuse('error', 'no_submit');
    const all = [...elements(document)];
    sent = { errors: errorsIn(all), captchas: new Set(captchasIn(all)) };
    if (found.button) HTMLElement.prototype.click.call(found.button);
    else HTMLFormElement.prototype.requestSubmit.call(form);
    if (guard.event && !guard.event.defaultPrevented && !guard.blocked && (guard.blocked = wrongWay(guard.event))) docOf(form ?? found.main).defaultView.stop(); // a handler of the page kept ours from running
    if (guard.blocked) { sent = null; return refuse(...guard.blocked); }
    pressed();
  }

  /** In the same turn as the click: if the browser itself sends the form, its body is fixed by now. */
  function pressed() {
    const script = !guard.event || guard.event.defaultPrevented;
    sent = { errors: new Map(), captchas: new Set(), ...sent, at: performance.now(), script, wiped: !script, needs: step.m.needs };
    if (!script) wipe(false);
    step = null;
    say({ t: 'pressed' });
  }

  // --- watching

  let route = 0, lastAddress = location.href;
  function look() {
    if (step?.since !== undefined) {
      if (guard.blocked) return refuse(...guard.blocked);
      if (sentItself()) pressed(); else press();
      if (step) return;
    }
    if (location.href !== lastAddress) { lastAddress = location.href; route++; }
    const all = [...elements(document)], f = findForm(all);
    adopt(all);
    const errors = sent ? errorsIn(all) : new Map();
    const captchas = captchasIn(all);
    const seen = {
      t: 'seen', ready: document.readyState, route, needs: f.needs, problem: f.problem, codeBy: f.codeBy ?? null,
      action: f.target?.origin ?? null, sendable: !!f.target && !f.target.away && !!(f.form || f.button),
      error: !!sent && [...errors].some(([el, text]) => sent.errors.get(el) !== text),
      captcha: !captchas.length ? null : sent && captchas.every(c => sent.captchas.has(c)) ? 'old' : 'new',
      gone: !!sent && shown.length > 0 && shown.every(el => !visible(el)),
      reset: !!sent && (!!sent.reset || shown.some(el => safely(() => el.isConnected && !live(el), true))), // emptied by the page, or its frame loaded anew waitsFor: null, busy: false,
    };
    if (!f.needs.length) {
      const text = textOf(document.body ?? document.documentElement, PAGE_TEXT, false);
      if (text.length <= PAGE_TEXT) seen.waitsFor = W.waitsFor(text);
      seen.busy = document.readyState !== 'complete' || W.isBusy(textOf(document.body ?? document.documentElement, 200, true)) || all.some(spinner);
    }
    if (sent) {
      if (!sent.wiped) {
        if (secrets.size && isClean()) { sent.reset = seen.reset = true; sent.wiped = true; }
        const more = f.needs.some(n => !sent.needs.includes(n));
        if (seen.gone || more || seen.error || performance.now() - sent.at > HOLD) sent.wiped = true;
      }
      if (sent.wiped) wipe(false); // again each time: a framework may have written the value back
    }
    say(seen);
  }

  function onFrameHide() { step = null; wipe(false); }
  function onHide() { quit(false); port.disconnect(); } // Firefox leaves the port of a page in its cache open
  function quit(events) {
    over = true; step = null; guard = null;
    wipe(events);
    clearTimeout(timer);
    window.removeEventListener('pagehide', onHide, true);
    for (const t of heard) safely(() => { t.removeEventListener('submit', onSubmit, true); t.removeEventListener('formdata', onData, true); t.removeEventListener('pagehide', onFrameHide, true); });
  }
  window.addEventListener('pagehide', onHide, true);
  port.onDisconnect.addListener(() => quit(true));
  port.onMessage.addListener(m => {
    const failed = () => refuse('error', 'internal'); // an exception's text could quote the page, so it is dropped
    if (over && m.t !== 'end') return;
    if (m.t === 'fill') fill(m).catch(failed);
    else if (m.t === 'check') { try { look(); } catch { failed(); } }
    else if (m.t === 'end') {
      step = null; guard = null;
      adopt([...elements(document)]);
      const before = isClean(); // asked twice, so this tells whether the page wrote a value back in between
      wipe('always');
      flush().then(() => { adopt([...elements(document)]); say({ t: 'cleared', ok: before && isClean(), touched: secrets.size > 0 }); });
    }
  });
})();
