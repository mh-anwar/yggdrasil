'use strict';
// Which of the visible inputs are user name, password and code. Pure: works on descriptions, not on elements.
// A description: { type, ac, hint, own, max, form, digit, tiny, signIn } in document order. own: from name and id only;
// digit, tiny: looks like one box of a code; signIn: the button of its form signs in. `form` is any value that is equal for inputs of one form.
globalThis.yggFields = (() => {
  const W = globalThis.yggWords;
  const TEXT = ['text', 'email', 'tel', 'number', 'url'];
  const has = (d, word) => d.ac.split(' ').includes(word);

  /** Runs of 4 to 10 one-character inputs that follow each other in one form. */
  function boxes(list) {
    const rows = [];
    let run = [];
    const flush = () => {
      if (!run.length) return;
      // Some sites let the first box accept the whole pasted code, then distribute the digits.
      const first = list[run[0] - 1];
      if (first && first.form === list[run[0]].form && has(first, 'one-time-code') &&
          first.max === run.length + 1 && ['text', 'tel', 'number', 'password'].includes(first.type)) run.unshift(run[0] - 1);
      if (run.length >= 4 && run.length <= 10) rows.push(run);
      run = [];
    };
    list.forEach((d, i) => {
      const box = (d.max === 1 || d.digit || d.tiny) && (TEXT.includes(d.type) || d.type === 'password');
      if (!box || (run.length && list[run[0]].form !== d.form)) flush();
      if (box) run.push(i);
    });
    flush();
    return rows;
  }

  function choose(list) {
    const none = problem => ({ username: null, password: null, code: null, boxes: null, problem });
    const rows = boxes(list);
    if (rows.length > 1) return none('ambiguous_form');
    const row = rows[0] ?? [];
    const all = list.map((d, i) => ({ ...d, i })).filter(d => !row.includes(d.i) && d.max !== 1);
    const isText = d => TEXT.includes(d.type);
    const own = d => d.own ?? ''; // name and id are for the site's own program, so they outweigh a label that says otherwise

    const codes = all.filter(d => (isText(d) || d.type === 'password') && (has(d, 'one-time-code') ||
      (!/username|password|email/.test(d.ac) && (W.isCode(d.hint, d.type === 'password') || d.appCode) && !(W.isUser(own(d)) && !W.isCode(own(d), false)))));
    if (codes.length + rows.length > 1) return none('ambiguous_form');
    const code = codes[0] ?? null;
    const secret = all.filter(d => d.type === 'password' && d !== code);
    const fresh = secret.filter(d => has(d, 'new-password'));
    let old = secret.filter(d => !has(d, 'new-password'));
    if (!old.length && fresh.length === 1 && fresh[0].signIn) old = fresh.splice(0); // some say so only to keep the browser from filling
    const password = old.find(d => has(d, 'current-password')) || (old.length === 1 ? old[0] : null);
    if (!password && old.length > 1) return none('ambiguous_form');
    if (password && (code || row.length) && password.form !== (code ?? list[row[0]]).form) return none('ambiguous_form');
    // One plain password field beside "new password" fields of the same form is a change of password.
    if (password && !has(password, 'current-password') && fresh.some(d => d.form === password.form)) return none('ambiguous_form');
    if (password && has(password, 'current-password') && secret.some(d => d !== password && d.form === password.form)) return none('ambiguous_form');

    const users = all.filter(d => isText(d) && d !== code && (W.isUser(own(d)) || !W.notUser(d.hint)));
    const named = d => has(d, 'username') || has(d, 'email');
    let username = null;
    if (password) {
      const same = users.filter(d => d.form === password.form && d.i < password.i);
      username = same.find(named) || same.filter(d => W.isUser(d.hint)).pop() || same.pop() || null;
    } else if (!code && !row.length) {
      username = users.find(d => has(d, 'username')) || users.find(d => named(d) && W.isUser(d.hint)) || users.find(d => W.isUser(d.hint)) || null;
      if (fresh.length && (!username || fresh.some(d => d.form === username.form))) return none('ambiguous_form');
    }
    const at = d => (d ? d.i : null);
    return { username: at(username), password: at(password), code: at(code), boxes: row.length ? row : null, problem: null };
  }

  /** Does this code fit into these fields? */
  const fits = (code, found, list) => (found.boxes ? found.boxes.length === [...code].length : list[found.code].max < 0 || list[found.code].max >= code.length);

  return { choose, fits };
})();
