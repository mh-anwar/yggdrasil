'use strict';
// Reads go through. A request that would change something waits here, unsent,
// until it is merged (sent as it is) or dropped (cancelled).
const held = new Map(); // requestId -> { resolve, what }

function changesSomething(d, body) {
  if (/^(GET|HEAD|OPTIONS)$/.test(d.method)) return false;
  // GraphQL sends reads as POST too: only a mutation changes anything.
  try {
    const ops = [].concat(JSON.parse(body));
    if (ops.length && ops.every(o => typeof o.query === 'string')) return ops.some(o => /^\s*mutation\b/m.test(o.query));
  } catch (e) { /* not GraphQL */ }
  return true;
}

function bodyText(b) {
  if (!b) return '';
  if (b.formData) return new URLSearchParams(Object.entries(b.formData).flatMap(([k, v]) => v.map(x => [k, x]))).toString();
  return (b.raw || []).map(p => (p.bytes ? new TextDecoder().decode(p.bytes) : '')).join('');
}

browser.webRequest.onBeforeRequest.addListener(d => {
  if (new URL(d.url).pathname.startsWith('/__')) return {}; // the test's own channel
  const body = bodyText(d.requestBody);
  if (!changesSomething(d, body)) return {};
  return new Promise(resolve => held.set(d.requestId, { resolve, what: { method: d.method, url: d.url, body, tab: d.tabId } }));
}, { urls: ['<all_urls>'] }, ['blocking', 'requestBody']);

// The test asks over HTTP what is held and what to do with it.
const HOME = 'http://127.0.0.1:' + 8765;
setInterval(async () => {
  try {
    const r = await fetch(HOME + '/__poll?held=' + encodeURIComponent(JSON.stringify([...held].map(([id, h]) => ({ id, ...h.what })))));
    for (const { id, action } of await r.json()) {
      const h = held.get(id);
      if (h) { held.delete(id); h.resolve({ cancel: action !== 'merge' }); }
    }
  } catch (e) { /* the test is not up yet */ }
}, 100);
