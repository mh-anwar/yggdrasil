'use strict';
// Removes known secrets, in the encodings they usually turn up in, from
// anything on its way to an agent.
const MARK = '[redacted by agent-keys]';

const html = s => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
function forms(s) {
  const buf = Buffer.from(s, 'utf8');
  const out = new Set([s, encodeURIComponent(s), encodeURIComponent(s).replace(/%20/g, '+'), new URLSearchParams([['', s]]).toString().slice(1),
    JSON.stringify(s).slice(1, -1), JSON.stringify(JSON.stringify(s).slice(1, -1)).slice(1, -1),
    html(s), html(s).replace(/"/g, '&quot;'), html(s).replace(/"/g, '&quot;').replace(/'/g, '&#39;'), buf.toString('hex'), buf.toString('hex').toUpperCase()]);
  // base64 of anything that contains the secret ("user:secret" in a Basic
  // header): the characters that depend on the secret alone, at each offset.
  if (buf.length >= 6) {
    for (let pad = 0; pad < 3; pad++) {
      const enc = Buffer.concat([Buffer.alloc(pad), buf]).toString('base64').replace(/=+$/, '');
      const core = enc.slice(pad ? pad + 1 : 0, Math.floor((pad + buf.length) / 3) * 4);
      if (core.length >= 6) { out.add(core); out.add(core.replace(/\+/g, '-').replace(/\//g, '_')); }
    }
  }
  return [...out];
}

class Redactor {
  constructor() { this.secrets = new Map(); this.sorted = []; }

  // Values under 4 characters would blank out ordinary text.
  add(value, ttlMs = 0) {
    const s = String(value || '');
    if (s.length < 4) return;
    this.secrets.set(s, { forms: forms(s), until: ttlMs ? Date.now() + ttlMs : Infinity });
    this.sort();
  }

  sort() { this.sorted = [...new Set([...this.secrets.values()].flatMap(v => v.forms))].sort((a, b) => b.length - a.length); }

  text(s) {
    let stale = false;
    for (const [k, v] of this.secrets) if (v.until < Date.now()) { this.secrets.delete(k); stale = true; }
    if (stale) this.sort();
    for (const f of this.sorted) if (s.includes(f)) s = s.replaceAll(f, MARK);
    return s;
  }

  deep(v) {
    if (!this.secrets.size) return v;
    if (typeof v === 'string') return v.startsWith('data:image/') ? v : this.text(v);
    if (Array.isArray(v)) return v.map(x => this.deep(x));
    if (v && typeof v === 'object') return Object.fromEntries(Object.entries(v).map(([k, x]) => [this.text(k), this.deep(x)]));
    return v;
  }
}

module.exports = { Redactor, MARK };
