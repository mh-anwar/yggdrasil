// What happened after a submit, or what a page offers at the start. Pure.

/**
 * seen: what page.js reports (see look() there).
 * op: { given: names filled in so far, changed: a new document since then,
 *       sameSite, age: ms since the submit }
 * Returns null (keep watching) or { form, rejected } or { outcome, reason } or { weak: verdict for when time is up }.
 */
export function judge(seen, op) {
  const user = reason => ({ outcome: 'needs_user', reason });
  const given = new Set(op.given);
  let needs = seen.needs;
  if (given.has('password') && needs.length === 1 && needs[0] === 'username') needs = [];
  if (needs.includes('code') && seen.codeBy) return user(seen.codeBy);
  if (needs.some(n => !given.has(n))) return { form: true, rejected: false };

  if (needs.length) {
    if (op.changed && !op.sameSite) return { form: true, rejected: false };
    if (seen.captcha === 'new') return user('captcha');
    // An emptied field says nothing at first: many pages empty it while they send the code.
    if (op.changed || seen.error || seen.reset || (seen.emptied && !seen.busy && op.age > 5000)) {
      return needs.length === 1 && needs[0] === 'code' ? { form: true, rejected: true } : { outcome: 'failed', reason: 'rejected' };
    }
    return seen.captcha === 'old' && op.age > 5000 ? user('captcha') : null;
  }

  const left = op.changed || seen.gone;
  if (seen.captcha) return user('captcha');
  if (left && seen.problem) return user('unknown'); // such as: choose a new password now
  if (seen.waitsFor) return user(seen.waitsFor);
  if (!left) return null;
  if (!given.has('password') && !given.has('code')) return null; // a user name alone signs nobody in
  const yes = { outcome: 'signed_in' };
  return seen.busy ? { weak: yes } : yes;
}
