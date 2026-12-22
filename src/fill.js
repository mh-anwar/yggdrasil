'use strict';
// Code that runs in the login page, inside the add-on's sandbox: page scripts
// cannot see it or tamper with it. Returns what it did, never a value.

function pageLocation() { return JSON.stringify({ url: location.href, origin: location.origin }); }

function pageFill(b64) {
  const a = JSON.parse(new TextDecoder().decode(Uint8Array.from(atob(b64), c => c.charCodeAt(0))));
  const done = r => JSON.stringify(r);
  // The tab may have moved on while KeePassXC was asked.
  if (location.origin !== a.origin) return done({ status: 'origin_changed' });

  const roots = [];
  (function walk(root) {
    roots.push(root);
    for (const el of root.querySelectorAll('*')) {
      const shadow = el.openOrClosedShadowRoot || el.shadowRoot;
      if (shadow) walk(shadow);
      if (el.tagName === 'IFRAME') { // same-origin frames only; others throw or give null
        try { if (el.contentDocument && el.contentWindow.location.origin === a.origin) walk(el.contentDocument); } catch (e) { /* another site */ }
      }
    }
  })(document);
  const visible = el => {
    const r = el.getBoundingClientRect(), s = el.ownerDocument.defaultView.getComputedStyle(el);
    return r.width > 1 && r.height > 1 && s.visibility !== 'hidden' && s.display !== 'none' && Number(s.opacity) > 0.01;
  };
  const inputs = roots.flatMap(r => [...r.querySelectorAll('input')]).filter(el => !el.disabled && !el.readOnly && visible(el));
  const ac = el => String(el.getAttribute('autocomplete') || '').toLowerCase();
  const hint = el => [el.name, el.id, el.placeholder, el.getAttribute('aria-label'), ...[...(el.labels || [])].map(l => l.textContent)].join(' ').toLowerCase();
  const texty = el => ['text', 'email', 'tel', 'number', ''].includes(el.getAttribute('type') == null ? '' : el.type);

  const put = (el, value) => {
    el.focus();
    el.value = value; // the browser's own setter, so React and friends see a change
    const W = el.ownerDocument.defaultView;
    el.dispatchEvent(new W.InputEvent('input', { bubbles: true, composed: true, inputType: 'insertText' }));
    el.dispatchEvent(new W.Event('change', { bubbles: true }));
    el.dispatchEvent(new W.FocusEvent('blur'));
    el.dispatchEvent(new W.FocusEvent('focusout', { bubbles: true, composed: true }));
    return el.value === value;
  };

  const filled = [], rejected = [];
  const note = (name, ok) => (ok ? filled : rejected).push(name);

  // One-time code: one field, or a row of one-digit boxes.
  const otpish = /one.?time|\botp\b|totp|2fa|mfa|two.?factor|authenticat|verification.?code|security.?code/;
  const boxes = inputs.filter(el => texty(el) && el.maxLength === 1);
  const otp = inputs.find(el => ac(el).includes('one-time-code') && el.maxLength !== 1) ||
    inputs.find(el => (texty(el) || el.type === 'password') && el.maxLength !== 1 && otpish.test(hint(el)));

  const passwords = inputs.filter(el => el.type === 'password' && el !== otp && !ac(el).includes('new-password') && !ac(el).includes('one-time-code'));
  const pw = passwords.find(el => ac(el).includes('current-password')) || (passwords.length === 1 ? passwords[0] : null);
  if (!pw && passwords.length > 1) return done({ status: 'ambiguous', why: 'several password fields: this looks like a sign-up or change-password form' });

  const users = inputs.filter(el => texty(el) && el !== otp && el.maxLength !== 1);
  const named = el => /\b(username|email)\b/.test(ac(el));
  const looksUser = el => /user|e-?mail|log.?in|account|identifier|phone/.test(hint(el)) && !/search|newsletter|subscribe/.test(hint(el));
  let user = null;
  if (pw) {
    const same = users.filter(el => el.form === pw.form && (el.compareDocumentPosition(pw) & Node.DOCUMENT_POSITION_FOLLOWING));
    user = same.find(named) || same.filter(looksUser).pop() || same.pop() || null;
  } else if (!otp && boxes.length < 6) {
    user = users.find(el => ac(el).includes('username')) || users.find(el => named(el) && looksUser(el)) || users.find(looksUser) || null;
  }

  if (user && a.username) note('username', put(user, a.username));
  if (pw && a.password) note('password', put(pw, a.password));
  let missingTotp = false;
  if (otp || boxes.length >= 6) {
    if (!a.totp) missingTotp = true;
    else if (otp) note('totp', put(otp, a.totp));
    else note('totp', [...a.totp].every((d, i) => boxes[i] && put(boxes[i], d)));
  }
  if (rejected.length) return done({ status: 'rejected', filled, rejected });
  if (!filled.length) return done({ status: missingTotp ? 'no_totp' : 'no_field' });
  return done({ status: 'filled', filled, ...(missingTotp ? { missingTotp } : {}) });
}

const call = (fn, args) => `(${fn})(${args === undefined ? '' : JSON.stringify(Buffer.from(JSON.stringify(args)).toString('base64'))})`;
module.exports = { locationCode: () => call(pageLocation), fillCode: args => call(pageFill, args) };
