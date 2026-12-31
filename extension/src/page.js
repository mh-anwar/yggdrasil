'use strict';
// Runs in the sign-in page, in the isolated world: page scripts see the fields, not these variables.
// It reads the form, fills it, presses the button and empties it again. It never reports a value or any text of the page.
// Hidden pages have slow timers, so the background sends "check"; the only timer here is a last resort.
(() => {
  const api = globalThis.browser ?? globalThis.chrome;
  const W = globalThis.yggWords, F = globalThis.yggFields;
  const HOLD = 5000, BUTTON = 2000, SETTLE = 1000, SETTLE_HIDDEN = 2000, LAST_RESORT = 20000, CODE_MARGIN = 2000, NEAR_TEXT = 800, PAGE_TEXT = 4000, SHORT_PAGE = 1000, BOX_WIDTH = 90;
  const port = api.runtime.connect({ name: 'page' });

  // A form lets its fields shadow its own properties (<input name=action>), and so does a document (<form name=body>).
  // So everything read from a form, a document or an element that could be one goes through the prototypes.
  const getter = (proto, name) => { const g = Object.getOwnPropertyDescriptor(proto, name).get; return o => g.call(o); };
  const method = (proto, name) => { const f = proto[name]; return (o, ...a) => f.apply(o, a); };
  const [N, E, D, F_] = [Node, Element, Document, DocumentFragment].map(C => C.prototype);
  const parentOf = getter(N, 'parentNode'), docOf = getter(N, 'ownerDocument'), kindOf = getter(N, 'nodeType'), childrenOf = getter(N, 'childNodes'), attached = getter(N, 'isConnected'), baseOf = getter(N, 'baseURI');
  const rootOf = method(N, 'getRootNode'), tag = getter(E, 'localName');
  const viewOf = getter(D, 'defaultView'), addressOf = getter(D, 'URL'), bodyOf = getter(D, 'body'), htmlOf = getter(D, 'documentElement'), readyOf = getter(D, 'readyState'), hiddenOf = getter(D, 'hidden'), titleOf = getter(D, 'title');
  const boxOf = method(E, 'getBoundingClientRect'), fitsSelector = method(E, 'matches'), checkVisible = method(E, 'checkVisibility');
  const rawAttr = method(E, 'getAttribute'), attr = (el, name) => rawAttr(el, name) ?? '', has = method(E, 'hasAttribute'), setAttr = method(E, 'setAttribute');
  const on = method(EventTarget.prototype, 'addEventListener'), off = method(EventTarget.prototype, 'removeEventListener'), send = method(EventTarget.prototype, 'dispatchEvent');
  const isElement = n => kindOf(n) === 1, isDocument = n => kindOf(n) === 9;
  const query = (root, selector) => (isDocument(root) ? D : F_).querySelectorAll.call(root, selector);
  const windowOf = el => viewOf(docOf(el));
  const up = n => parentOf(n) ?? (kindOf(n) === 11 ? n.host : null) ?? null;

  // --- reading the page

  const HOSTS = /-|^(article|aside|blockquote|body|div|footer|h[1-6]|header|main|nav|p|section|span)$/;
  function shadowOf(el) {
    if (!HOSTS.test(tag(el))) return null;
    try { return el.openOrClosedShadowRoot ?? api.dom?.openOrClosedShadowRoot(el) ?? el.shadowRoot; } catch { return el.shadowRoot; }
  }
  /** The document of a frame, if it is of our own origin. */
  function frameOf(el) {
    try { return el.contentWindow.location.origin === location.origin ? el.contentDocument : null; } catch { return null; }
  }
  /** Every element in document order, through shadow roots and frames of the same origin, never into other frames. */
  function* elements(root) {
    for (const el of query(root, '*')) {
      yield el;
      const shadow = shadowOf(el);
      if (shadow) yield* elements(shadow);
      if (tag(el) === 'iframe' || tag(el) === 'frame') {
        const inner = visible(el) ? frameOf(el) : null;
        if (inner) yield* elements(inner);
      }
    }
  }
  /** Still part of the document its window or frame shows? */
  function live(el) {
    try { return attached(el) && windowOf(el)?.document === docOf(el); } catch { return false; }
  }
  function visible(el) {
    if (!live(el)) return false;
    const r = boxOf(el), view = windowOf(el);
    if (r.width <= 1 || r.height <= 1 || r.right + view.scrollX <= 0 || r.bottom + view.scrollY <= 0) return false;
    if (!checkVisible(el, { checkOpacity: true, checkVisibilityCSS: true, opacityProperty: true, visibilityProperty: true })) return false;
    const s = view.getComputedStyle(el);
    return s.visibility === 'visible' && Number(s.opacity) > 0.01;
  }
  const concealed = el => { for (let n = el; n; n = up(n)) if (isElement(n) && (attr(n, 'aria-hidden') === 'true' || has(n, 'inert'))) return true; return false; };

  const SKIP = new Set(['script', 'style', 'noscript', 'template', 'select', 'textarea', 'svg']);
  /** Visible text below a node, up to a limit. Links and buttons only offer other ways, so they can be left out. */
  function textOf(node, limit, controls) {
    let out = '';
    (function walk(n) {
      if (out.length > limit) return;
      const kind = kindOf(n), name = kind === 1 ? tag(n) : '';
      if (kind === 3) { if (n.data.trim()) out += ' ' + n.data; return; }
      if (kind === 1) {
        if (SKIP.has(name) || (!controls && (['a', 'button', 'footer', 'nav'].includes(name) || /^(button|link)$/.test(attr(n, 'role'))))) return;
        if (!checkVisible(n, { checkOpacity: true, checkVisibilityCSS: true, visibilityProperty: true })) return;
      }
      if (name === 'iframe') { const inner = frameOf(n), body = inner && bodyOf(inner); return body ? walk(body) : undefined; }
      const shadow = kind === 1 ? shadowOf(n) : null;
      if (shadow) for (const c of childrenOf(shadow)) walk(c);
      for (const c of childrenOf(n)) walk(c);
    })(node);
    return out;
  }
  const byIds = (el, ids) => {
    const root = rootOf(el), proto = isDocument(root) ? D : F_;
    return isElement(root) ? '' : ids.split(/\s+/).map(id => { const named = id && proto.getElementById.call(root, id); return named ? textOf(named, 200, true) : ''; }).join(' ');
  };
  const labelOf = el => [attr(el, 'aria-label'), byIds(el, attr(el, 'aria-labelledby')), ...[...(el.labels ?? [])].map(l => l.textContent)].join(' ');
  /** The form a field or button belongs to, also when it sits in a web component inside that form. */
  const formOf = el => {
    if (tag(el) === 'form') return null;
    if (el.form) return el.form;
    for (let n = up(el); n; n = up(n)) if (isElement(n) && tag(n) === 'form') return n;
    return null;
  };

  function describe(el) {
    return {
      type: el.type, ac: attr(el, 'autocomplete').toLowerCase().trim().replace(/\s+/g, ' '), max: el.maxLength, form: formOf(el) ?? docOf(el), own: W.hint(attr(el, 'name') + ' ' + attr(el, 'id')),
      hint: W.hint([attr(el, 'name'), attr(el, 'id'), attr(el, 'placeholder'), labelOf(el)].join(' ')),
      digit: /^(?:\W*(please enter )?(\w+ )?|(?:verification|authentication|security) code[, :.-]+)(digit|character|ziffer|zeichen|chiffre|digito|caracter)\b/.test(W.plain(attr(el, 'aria-label'))) && /\d/.test(attr(el, 'aria-label')),
    };
  }

  const buttonText = b => tag(b) === 'input' ? b.value || attr(b, 'alt') || attr(b, 'aria-label') : textOf(b, 200, true).trim() || attr(b, 'aria-label') || attr(b, 'title');
  const isSubmit = b => (tag(b) === 'button' && b.type === 'submit') || (tag(b) === 'input' && ['submit', 'image'].includes(b.type));
  const isButton = el => tag(el) === 'button' || (tag(el) === 'input' && ['submit', 'image', 'button'].includes(el.type)) || (attr(el, 'role') === 'button' && !has(el, 'href'));
  const isOff = b => fitsSelector(b, ':disabled') || attr(b, 'aria-disabled') === 'true';

  /** The button that sends this form, or null. */
  function pickButton(field, form, all) {
    const rate = b => W.rateButton(buttonText(b));
    const best = list => {
      const rated = list.map(b => ({ b, r: rate(b) })).filter(x => x.r > 0);
      return (rated.find(x => x.r === 2) ?? rated.find(x => buttonText(x.b)) ?? rated[0])?.b ?? null;
    };
    const buttons = all.filter(el => isButton(el) && visible(el) && !concealed(el));
    if (form) {
      const mine = buttons.filter(b => formOf(b) === form);
      const submits = mine.filter(isSubmit);
      return best(submits.filter(b => rate(b) === 2)) ?? (submits.some(b => rate(b) > 0) ? best(submits) : mine.find(b => rate(b) === 2) ?? null);
    }
    for (let n = up(field); n; n = up(n)) {
      if (!isElement(n)) continue;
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
    try { const u = new URL(to || addressOf(doc), to ? baseOf(doc) : undefined); origin = u.protocol === 'javascript:' ? viewOf(doc).location.origin : u.origin; } catch { /* stays null */ }
    const name = own && has(button, 'formtarget') ? attr(button, 'formtarget') : has(form, 'target') ? attr(form, 'target') : attr(query(doc, 'base[target]')[0] ?? htmlOf(doc), 'target');
    const frames = [...query(doc, 'iframe[name],frame[name]')].map(f => attr(f, 'name'));
    return { origin, get: !/^(post|dialog)$/i.test(pick('formmethod', 'method')), away: !(!name || /^_(self|parent|top)$/i.test(name) || frames.includes(name)) };
  }

  const fieldPrompt = el => [labelOf(el), attr(el, 'placeholder'), byIds(el, attr(el, 'aria-describedby'))].join(' ');
  function nearText(el, others) {
    const prompt = fieldPrompt(el);
    let text = prompt;
    for (let n = up(el); n; n = up(n)) {
      if (!isElement(n)) continue;
      if (others.some(o => { for (let p = o; p; p = up(p)) if (p === n) return true; return false; })) break;
      const t = textOf(n, NEAR_TEXT, false);
      if (t.length > NEAR_TEXT && text.trim().length > 40) break;
      text = prompt + ' ' + t;
      if (t.length > NEAR_TEXT) break;
    }
    return text;
  }

  const pageText = limit => textOf(bodyOf(document) ?? htmlOf(document), limit, false);
  /** Does the page call itself a sign-up? Asked only when its button does not say what it does. */
  function isSignUpPage(all) {
    const title = titleOf(document), heading = ['h1', 'h2'].map(h => all.find(el => tag(el) === h && visible(el))).find(Boolean);
    return !W.isLogin(title) && (W.isSignUp(title) || (!!heading && W.isSignUp(textOf(heading, 200, true))));
  }
  const isText = el => ['text', 'email', 'tel', 'number', 'url'].includes(el.type);
  /** Empty or with one character, hardly wider than one, and without a word about what it is for. */
  const isTiny = el => isText(el) && el.value.length <= 1 && el.maxLength < 0 && boxOf(el).width <= BOX_WIDTH && attr(el, 'placeholder').length <= 1 && !labelOf(el).trim();

  /** The sign-in form shown now. */
  function findForm(all) {
    const inputs = all.filter(el => tag(el) === 'input' && !fitsSelector(el, ':disabled') && !el.readOnly && visible(el) && !concealed(el));
    const list = inputs.map(describe);
    // A later step may describe its sole numeric field in the instructions instead of a label.
    const fields = inputs.filter(el => isText(el) || el.type === 'password');
    if (fields.length === 1) {
      const el = fields[0], d = list[inputs.indexOf(el)];
      if (['text', 'tel', 'number', 'password'].includes(el.type) && ['', 'off'].includes(d.ac) &&
          (el.type === 'number' || el.inputMode === 'numeric' || (d.max >= 4 && d.max <= 10))) {
        d.appCode = W.appCodePrompt(nearText(el, []), d.hint);
      }
    }
    if (inputs.filter(isTiny).length >= 4 && W.asksForCode(pageText(PAGE_TEXT))) inputs.forEach((el, i) => { list[i].tiny = isTiny(el); });
    list.forEach((d, i) => {
      if (!d.ac.includes('new-password')) return;
      const button = pickButton(inputs[i], formOf(inputs[i]), all);
      d.signIn = !!button && W.isLogin(buttonText(button)) && !W.isSignUp(titleOf(document));
    });
    const found = F.choose(list);
    const none = { needs: [], problem: found.problem };
    if (found.problem) return none;
    const at = i => (i === null ? null : inputs[i]);
    const username = at(found.username), password = at(found.password);
    const code = found.boxes ? found.boxes.map(at) : found.code === null ? null : [at(found.code)];
    const main = password ?? code?.[0] ?? username;
    if (!main) return none;
    const form = formOf(main), button = pickButton(main, form, all);
    const says = button ? buttonText(button) : form ? buttonsText(form, all) : '';
    const signsUp = () => W.isSignUp(says) || (!W.isLogin(says) && isSignUpPage(all));
    if (password && list[found.password].ac !== 'current-password' && signsUp()) return { needs: [], problem: 'ambiguous_form' };
    if (main === username) {
      const d = list[found.username];
      const words = (form ? textOf(form, NEAR_TEXT, true) : '') + ' ' + (button ? buttonText(button) : '');
      if (signsUp()) return none;
      if (!d.ac.split(' ').includes('username') && (W.isNewsletter(words) || !((button && W.rateButton(buttonText(button)) === 2) || W.isLogin(words)))) return none;
    }
    const needs = [username && 'username', password && 'password', code && 'code'].filter(Boolean);
    const delivery = () => code ? W.codeBy(fieldPrompt(code[0])) || W.codeBy(nearText(code[0], fields.filter(i => !code.includes(i)))) : null;
    return {
      needs, username, password, code, form, button, main, problem: null, target: targetOf(form, button),
      delivery, codeBy: delivery(),
      fits: value => F.fits(value, found, list),
    };
  }
  const buttonsText = (form, all) => all.filter(b => isButton(b) && formOf(b) === form && visible(b)).map(buttonText).join(' ');

  const errorsIn = all => {
    const found = new Map();
    for (const el of all) {
      const role = attr(el, 'role') === 'alert', invalid = attr(el, 'aria-invalid') === 'true';
      const named = /(^|[-_ ])(errors?|invalid|alert-danger|danger)([-_ ]|$)/i.test(attr(el, 'class') + ' ' + attr(el, 'id')) && !['body', 'html', 'form'].includes(tag(el));
      if (!(role || invalid || named) || !visible(el)) continue;
      const text = invalid ? '' : textOf(el, 400, true).trim();
      if (invalid || (text && text.length < 300 && !W.isBusy(text))) found.set(el, (invalid ? '!' : '') + text);
    }
    return found;
  };
  /** Texts that say the sign-in failed: Map of text node to text. On a long page only those near the form. */
  function failuresIn(all, main) {
    const found = new Map(), length = pageText(PAGE_TEXT).length, nearOnly = !!main && length > PAGE_TEXT;
    let near = main;
    if (nearOnly) for (let i = 0, p = up(near); i < 6 && p && isElement(p) && tag(p) !== 'body'; i++, p = up(near)) near = p;
    const inside = el => { for (let p = el; p; p = up(p)) if (p === near) return true; return false; };
    for (const el of length > PAGE_TEXT && !main ? all.slice(0, 1500) : all) {
      const own = SKIP.has(tag(el)) ? null : [...childrenOf(el)].find(n => kindOf(n) === 3 && n.data.trim());
      if (!own || (nearOnly && !inside(el))) continue;
      const text = textOf(el, 300, false);
      if (text.length <= 300 && W.saysFailed(text) && visible(el)) found.set(own, text);
    }
    found.long = length > SHORT_PAGE;
    return found;
  }
  /** Sign-in fields that are there but cannot be seen. Browsers stop animations in a hidden tab, so some never appear there. */
  const unseenIn = all => {
    if (!hiddenOf(document)) return [];
    const kinds = all.filter(el => tag(el) === 'input' && !fitsSelector(el, ':disabled') && !visible(el)).map(el => {
      const ac = attr(el, 'autocomplete').toLowerCase();
      return el.type === 'password' && !ac.includes('new-password') ? 'password' : ac.includes('one-time-code') ? 'code' : ac.includes('username') && el.type !== 'hidden' ? 'username' : null;
    });
    return [...new Set(kinds.filter(Boolean))];
  };
  /** Words about a code and short empty fields: whatever this is, it is not the end of a sign-in. */
  const isCodeish = (all, text) => W.asksForCode(text) && all.some(el => {
    if (tag(el) !== 'input' || !isText(el) || fitsSelector(el, ':disabled') || el.value !== '' || !visible(el) || concealed(el)) return false;
    const hint = describe(el).hint;
    if (/\bzip|postal|promo|coupon|search/.test(hint)) return false;
    return el.inputMode === 'numeric' || el.type === 'number' || boxOf(el).width <= BOX_WIDTH ||
      (el.maxLength > 0 && el.maxLength <= 10) || W.appCodePrompt(text, hint);
  });
  const captchasIn = all => all.filter(el => tag(el) === 'iframe' && W.isCaptchaAddress(attr(el, 'src')) && visible(el) && !concealed(el) && boxOf(el).height > 40);
  const spinner = el => (attr(el, 'aria-busy') === 'true' || tag(el) === 'progress' || attr(el, 'role') === 'progressbar' ||
    /(^|[-_ ])(spinner|loading|loader)([-_ ]|$)/i.test(attr(el, 'class'))) && !['body', 'html'].includes(tag(el)) && visible(el);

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
    const V = windowOf(el);
    if (!V) return;
    const base = { bubbles: !['focus', 'blur'].includes(type), composed: true };
    const Kind = type === 'input' ? V.InputEvent : /^key/.test(type) ? V.KeyboardEvent : /^(focus|blur)/.test(type) ? V.FocusEvent : V.Event;
    send(el, new Kind(type, { ...base, ...more }));
  }
  /** A changed form or expiring code stops the fill before this field is touched. */
  async function put(el, value, box, secret) {
    // Announced, not done: real focus() could take the keyboard from the user.
    fire(el, 'focus'); fire(el, 'focusin');
    await flush(); // a framework notes the focus only then, and looks at the field only if it had it
    const bad = over ? null : broken(step);
    if (bad || over) return bad;
    if (!box) {
      fire(el, 'keydown', { key: 'Unidentified' });
      if (over) return null;
      const changed = broken(step);
      if (changed) return changed;
    }
    // A focus or key handler can delay the final digit of an auto-submitting challenge.
    if (late(step.m)) return 'stale';
    // Only clear fields we have actually written. The site's focus handler may switch to a human step.
    if (secret) { secrets.add(el); shown.push(el); guard.secret = true; }
    setNative(el, value);
    fire(el, 'input', { inputType: 'insertText', data: box ? value : null });
    if (!box) fire(el, 'keyup', { key: 'Unidentified' });
    fire(el, 'change');
    await flush();
    fire(el, 'blur'); fire(el, 'focusout');
    await flush();
    return null;
  }

  /** Firefox takes the elements of a frame away when it loads another page: touching one throws. */
  function safely(fn, otherwise) { try { return fn(); } catch { return otherwise; } }
  /** Empties every secret field. With events, frameworks drop their own copy as well. True if all read back empty. */
  function wipe(events) {
    for (const el of secrets) safely(() => {
      const held = el.value !== '' || attr(el, 'value') !== '';
      if (el.value !== '') setNative(el, '');
      if (attr(el, 'value') !== '') setAttr(el, 'value', '');
      if (events && (held || events === 'always') && attached(el)) { fire(el, 'input', { inputType: 'deleteContentBackward', data: null }); fire(el, 'change'); }
    });
    return isClean();
  }
  const isClean = () => [...secrets].every(el => safely(() => el.value === '' && attr(el, 'value') === '', true));
  /** A framework may have replaced a field by a new one that still shows the value. */
  function adopt(all) {
    if (!secrets.size) return;
    for (const el of all) if (tag(el) === 'input' && el.type === 'password' && (el.value !== '' || attr(el, 'value') !== '')) secrets.add(el);
    const codes = [...secrets].filter(el => safely(() => el.type !== 'password' && !attached(el), false));
    if (codes.length) for (const el of all) {
      if (tag(el) === 'input' && !secrets.has(el) && el.value !== '' && codes.some(c => attr(c, 'name') === attr(el, 'name') && attr(c, 'id') === attr(el, 'id') && c.type === el.type)) secrets.add(el);
    }
  }

  let guard = null; // what a submit event did: { event, data, blocked }
  const ears = new Set([window, document]);
  /** document.open() takes every listener away without a word, so they are set again at every look: twice does no harm. */
  function listen(field) {
    for (let n = field; n; n = up(n)) if (!isElement(n)) ears.add(n);
    if (field) ears.add(windowOf(field));
    for (const t of ears) safely(() => {
      on(t, 'submit', onSubmit, true);
      on(t, 'formdata', onData, true);
      if (t === window) on(t, 'pagehide', onHide, true); else if (t.window === t) on(t, 'pagehide', onFrameHide, true);
    });
  }
  function onData() { if (guard) guard.data = true; }
  /** The last look at where the browser itself is about to send the values. A GET form would put them into the address. */
  function wrongWay(form, button) {
    const to = targetOf(form, button);
    if (to.origin !== guard.action) return ['error', 'cross_site_form'];
    return to.away || (to.get && guard.secret) ? ['error', 'no_submit'] : null;
  }
  /**
   * After a click. A handler of the page may have kept ours from running, or changed the target after it. "went": nothing
   * stopped the click, so the browser sends the form, unless a handler we cannot see stopped the submit event; that cannot
   * be told apart, and the careful answer is no.
   */
  function lastLook(form, button, went) {
    const e = guard.event, really = e ? !e.defaultPrevented : went && !(button && (isOff(button) || !isSubmit(button)));
    if (really) guard.blocked = wrongWay(form, e ? e.submitter : button);
    else if (targetOf(form, button).origin !== guard.action) guard.blocked = ['error', 'cross_site_form'];
    if (!guard.blocked) return;
    // The answer may be on its way to any window here: this one, the frame of the form, or a frame it names.
    const frames = [...elements(document)].filter(el => tag(el) === 'iframe' || tag(el) === 'frame').map(el => el.contentWindow);
    for (const w of new Set([window, windowOf(form), ...frames])) safely(() => w.stop());
  }
  function onSubmit(event) {
    if (!guard || (guard.form && event.target !== guard.form) || sent?.wiped) return; // a form of the site's own, later
    if (guard.event === event) return; // heard on the window, and now on the document
    guard.event = event;
    const t = event.currentTarget, last = t.window === t || !isDocument(t) ? t : viewOf(t);
    on(last, 'submit', e => { // registered this late, it runs after the page's own handlers
      if (!guard || e.defaultPrevented) return;
      guard.blocked = wrongWay(e.target, e.submitter);
      if (guard.blocked) e.preventDefault();
    }, { once: true });
  }
  /** A code field may send itself when the last digit is in. */
  const sentItself = () => guard.event || (guard.codeOnly && (guard.data || shown.some(el => safely(() => fitsSelector(el, ':disabled'), true))));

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
    if (form !== found.form || fields.some(el => formOf(el) !== form || docOf(el) !== docOf(found.main))) return ['failed', 'page_closed'];
    if (m.values.code !== undefined) {
      const manual = found.delivery();
      if (manual) return ['needs_user', manual];
    }
    found.button = pickButton(found.main, form, [...elements(document)]);
    found.target = targetOf(form, found.button);
    if (found.target.origin !== m.action) return ['error', 'cross_site_form'];
    if (found.target.away || (!form && !found.button && !found.code)) return ['error', 'no_submit'];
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

    guard = { form: found.form, action: m.action, event: null, data: false, blocked: null, secret: false, codeOnly: m.needs.length === 1 && m.needs[0] === 'code', typed: new Set() };
    sent = null;
    shown = [];
    listen(found.main);
    clearTimeout(timer);
    timer = setTimeout(() => { step = null; wipe(true); }, LAST_RESORT);
    const before = guard.codeOnly ? signs() : null;

    const jobs = [];
    if (v.username !== undefined && found.username.value !== v.username) jobs.push(['username', found.username, v.username]);
    if (v.password !== undefined) jobs.push(['password', found.password, v.password]);
    if (v.code !== undefined) (found.code.length > 1 ? [...v.code] : [v.code]).forEach((c, i) => jobs.push(['code', found.code[i], c, found.code.length > 1]));
    if (found.username) shown.push(found.username);
    if (v.username !== undefined && !jobs.some(([kind]) => kind === 'username')) guard.typed.add('username'); // it was there already
    for (const [kind, el, value, box] of jobs) {
      const bad = broken(step); // the page's code ran since the last look
      if (bad) return refuse(...bad);
      listen(found.main);
      // Browsers remember what was in plain text fields of a sent form and offer it again.
      if (kind === 'code' && attr(el, 'autocomplete') !== 'one-time-code') setAttr(el, 'autocomplete', 'off');
      const changed = await put(el, value, box, kind !== 'username');
      if (changed === 'stale') return stale();
      if (changed) return refuse(...changed);
      guard.typed.add(kind);
      if (over) return wipe(false);
      if (guard.event) break;
    }
    adopt([...elements(document)]);
    if (guard.blocked) return refuse(...guard.blocked);
    if (guard.event && live(found.main) && formOf(found.main)) lastLook(formOf(found.main), found.button, false);
    if (guard.blocked) return refuse(...guard.blocked);
    if (sentItself()) return pressed(); // pressing the button would send the code twice
    const plain = s => s.replace(/[\s-]/g, '').toLowerCase();
    if (jobs.some(([kind, el, value]) => (kind === 'password' ? el.value !== value : plain(el.value) !== plain(value)))) {
      const gone = shown.every(el => !visible(el));
      return gone && v.code !== undefined ? pressed() : refuse(...(broken(step) ?? ['needs_user', 'unknown']));
    }
    if (!guard.codeOnly) return press();
    Object.assign(step, { settle: performance.now(), before, wasOff: !!found.button && isOff(found.button) });
    say({ t: 'settling', filled: [...guard.typed] }); // it may still send itself without telling: watch for a second before pressing, or two in a hidden tab, whose timers run once a second
  }

  const signs = () => { const all = [...elements(document)]; return { errors: errorsIn(all), failures: failuresIn(all, step?.found.main), captchas: new Set(captchasIn(all)), busy: all.filter(spinner).length }; };
  /** Did a code that was just filled in go on its way by itself? */
  function movedOn() {
    if (sentItself() || isClean() || shown.every(el => !visible(el))) return true;
    const now = signs(), { before, found, wasOff } = step;
    if ([...now.failures].some(([n, t]) => before.failures.get(n) !== t)) return true;
    return (!wasOff && !!found.button && safely(() => isOff(found.button), true)) || shown.some(el => el.readOnly) || now.busy > before.busy || [...now.errors].some(([el, text]) => before.errors.get(el) !== text);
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
    const form = found.form, native = form && (!found.button || (isSubmit(found.button) && found.button.form === form));
    // An invalid form would not be sent; the browser would move the focus into it and show a bubble.
    if (native && !has(form, 'novalidate') && !(found.button && has(found.button, 'formnovalidate')) && !HTMLFormElement.prototype.checkValidity.call(form)) return refuse('error', 'no_submit');
    sent = signs();
    if (!form && !found.button) return pressed(); // a code field alone: it sends itself, or not at all
    listen(found.main); // the page may have written itself anew in between
    const went = found.button ? click(found.button) && native : (HTMLFormElement.prototype.requestSubmit.call(form), true);
    if (form && !guard.blocked && live(form)) lastLook(form, found.button, went);
    if (guard.blocked) { sent = null; return refuse(...guard.blocked); }
    pressed();
  }

  /** The same as el.click(), but tells whether the page stopped it, even if it hid the event from us. */
  function click(el) {
    const V = windowOf(el);
    return send(el, new (V.PointerEvent ?? V.MouseEvent)('click', { bubbles: true, cancelable: true, composed: true, view: V }));
  }

  /** In the same turn as the click: if the browser itself sends the form, its body is fixed by now. */
  function pressed() {
    const script = !guard.event || guard.event.defaultPrevented;
    sent = { errors: new Map(), failures: new Map(), captchas: new Set(), ...step.before, ...sent, at: performance.now(), script, wiped: !script, needs: [...guard.typed] };
    if (!script) wipe(false);
    step = null;
    say({ t: 'pressed', filled: sent.needs });
  }

  // --- watching

  let route = 0, lastAddress = location.href;
  function look() {
    listen();
    if (step) {
      if (guard.blocked) return refuse(...guard.blocked);
      if (step.since !== undefined) { if (sentItself()) pressed(); else press(); }
      else if (movedOn()) pressed();
      else if (performance.now() - step.settle > (hiddenOf(document) ? SETTLE_HIDDEN : SETTLE)) press();
      if (step) return;
    }
    if (location.href !== lastAddress) { lastAddress = location.href; route++; }
    const all = [...elements(document)], f = findForm(all);
    adopt(all);
    const errors = sent ? errorsIn(all) : new Map();
    const captchas = captchasIn(all);
    const failures = failuresIn(all, f.main), fresh = [...failures].filter(([n, t]) => sent?.failures.get(n) !== t);
    if (sent) for (const n of sent.failures.keys()) if (!failures.has(n)) sent.failures.delete(n); // gone: if it comes back, it is news
    const seen = {
      t: 'seen', ready: readyOf(document), route, needs: f.needs, problem: f.problem, codeBy: f.codeBy ?? null,
      action: f.target?.origin ?? null, sendable: !!f.target && !f.target.away && !!(f.form || f.button || f.code),
      failed: fresh.length ? (failures.long ? 'long' : 'short') : null, stale: !!sent && (sent.failures.size > 0 || [...errors.keys()].some(el => sent.errors.has(el))),
      unseen: unseenIn(all), codeish: false, spinner: false,
      error: !!sent && fresh.length > 0 || !!sent && [...errors].some(([el, text]) => sent.errors.get(el) !== text),
      captcha: !captchas.length ? null : sent && captchas.every(c => sent.captchas.has(c)) ? 'old' : 'new',
      gone: !!sent && shown.length > 0 && shown.every(el => !visible(el)),
      emptied: !!sent && !!sent.emptied, // by the page
      reset: !!sent && shown.some(el => safely(() => attached(el) && !live(el), true)), // its frame loaded anew
      waitsFor: null, busy: all.some(spinner),
    };
    if (!f.needs.length) {
      const text = pageText(PAGE_TEXT);
      if (text.length <= PAGE_TEXT) seen.waitsFor = W.waitsFor(text);
      const waiting = readyOf(document) !== 'complete' || W.isBusy(textOf(bodyOf(document) ?? htmlOf(document), 200, true));
      seen.spinner = seen.busy && !waiting;
      seen.busy ||= waiting;
      seen.codeish = isCodeish(all, text);
    }
    if (sent) {
      if (!sent.wiped) {
        if (secrets.size && isClean()) { sent.emptied = seen.emptied = true; sent.wiped = true; }
        const more = f.needs.some(n => !sent.needs.includes(n));
        if (seen.gone || more || seen.error || performance.now() - sent.at > HOLD) sent.wiped = true;
      }
      if (sent.wiped) wipe(false); // again each time: a framework may have written the value back
    }
    say(seen);
  }

  function onFrameHide() {
    if (step?.settle !== undefined && step.since === undefined) pressed(); // the code sent itself
    else if (step) refuse('failed', 'page_closed');
    wipe(false);
  }
  function onHide() { quit(false); port.disconnect(); } // Firefox leaves the port of a page in its cache open
  function quit(events) {
    over = true; step = null; guard = null;
    wipe(events);
    clearTimeout(timer);
    for (const t of ears) safely(() => { off(t, 'submit', onSubmit, true); off(t, 'formdata', onData, true); off(t, 'pagehide', onHide, true); off(t, 'pagehide', onFrameHide, true); });
  }
  listen();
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
