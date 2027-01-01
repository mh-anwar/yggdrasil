// Addresses: which tab is meant, and where a password may go at all.

export function parse(url) {
  try {
    const u = new URL(url);
    return u.protocol === 'https:' || u.protocol === 'http:' ? u : null;
  } catch { return null; }
}

/** https everywhere, plain http only on this computer. */
export function isSafeOrigin(origin) {
  const u = parse(origin);
  if (!u || u.origin !== origin) return false;
  return u.protocol === 'https:' || ['localhost', '127.0.0.1', '[::1]'].includes(u.hostname);
}

/** Only good for telling "the same site turned us down" from "we were sent elsewhere"; the daemon knows the real rule. */
export function looksSameSite(a, b) {
  const x = parse(a), y = parse(b);
  if (!x || !y) return false;
  if (x.hostname === y.hostname) return true;
  if (/^[\d.]+$|^\[/.test(x.hostname + y.hostname)) return false;
  const end = h => h.split('.').slice(-2).join('.');
  return end(x.hostname).includes('.') && end(x.hostname) === end(y.hostname);
}

const forms = {
  exact: u => u.href,
  no_fragment: u => u.href.split('#')[0],
  no_query: u => u.origin + u.pathname,
};

/** The best group that has a tab. Only disclose private mode when the daemon requires it. */
export function matchTabs(url, tabs, tabId, privateOnly = false) {
  const want = parse(url);
  const pages = tabs.map(t => ({ id: t.id, u: parse(t.url), incognito: t.incognito })).filter(t => t.u && (tabId === undefined || t.id === tabId));
  const reply = (match, hits) => ({ match, tabs: hits.map(t => ({
    tab_id: t.id, origin: t.u.origin, access: true, ...(privateOnly && t.incognito === true ? { private: true } : {}),
  })) });
  if (want) {
    for (const [name, form] of Object.entries(forms)) {
      const hits = pages.filter(t => form(t.u) === form(want));
      if (hits.length) return reply(name, hits);
    }
    if (tabId !== undefined) {
      const hits = pages.filter(t => t.u.origin === want.origin);
      if (hits.length) return reply('origin', hits);
    }
  }
  return reply('none', []);
}
