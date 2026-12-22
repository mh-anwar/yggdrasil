'use strict';
// Keeps the agents' Firefox window away from the user under i3.
//
// Firefox cannot open a window without focus (ext-windows.js: "TODO: focused"),
// so moving it away afterwards costs the user a keystroke or two. Instead, a
// placeholder waits in the scratchpad before the window exists, and i3 puts the
// window straight into it. It has to be the scratchpad: on any other hidden
// workspace, "focus_on_window_activation focus" lets the new window pull the
// user there. The user can look at it with "scratchpad show".
const fs = require('fs');
const net = require('net');
const path = require('path');
const { RUNTIME } = require('./paths');

const MARK = '_agent_keys'; // names the window across restarts; i3 hides marks that start with _
const RUN = 0, SUBSCRIBE = 2, TREE = 4, EVENT = 0x80000000;

function frame(type, body = '') {
  const b = Buffer.from(body), h = Buffer.alloc(14);
  h.write('i3-ipc'); h.writeUInt32LE(b.length, 6); h.writeUInt32LE(type, 10);
  return Buffer.concat([h, b]);
}

class I3 {
  static open(file) {
    return new Promise((resolve, reject) => {
      const c = new I3();
      c.replies = []; c.onWindow = () => {};
      c.sock = net.connect(file);
      let buf = Buffer.alloc(0);
      c.sock.on('connect', () => resolve(c));
      c.sock.on('error', e => { reject(e); c.end(e); });
      c.sock.on('close', () => c.end(new Error('i3 closed the connection')));
      c.sock.on('data', d => {
        buf = Buffer.concat([buf, d]);
        while (buf.length >= 14 && buf.length >= 14 + buf.readUInt32LE(6)) {
          const len = buf.readUInt32LE(6), type = buf.readUInt32LE(10);
          const msg = JSON.parse(buf.subarray(14, 14 + len).toString());
          buf = buf.subarray(14 + len);
          if (type >= EVENT) c.onWindow(msg); else { const r = c.replies.shift(); if (r) r.resolve(msg); }
        }
      });
    });
  }
  end(e) { for (const r of this.replies.splice(0)) r.reject(e); }
  ask(type, body) { return new Promise((resolve, reject) => { this.replies.push({ resolve, reject }); this.sock.write(frame(type, body)); }); }
  close() { this.sock.destroy(); }
}

const isFirefox = n => !!n.window && /^firefox/i.test((n.window_properties || {}).class || '');
const isPlaceholder = n => !n.window_properties?.class?.match(/^firefox/i) && (n.swallows || []).some(s => /firefox/.test(s.class || ''));
function* nodes(n) { yield n; for (const k of [...(n.nodes || []), ...(n.floating_nodes || [])]) yield* nodes(k); }

const placeholders = tree => [...nodes(tree)].filter(isPlaceholder);

// Called before the add-on opens a tab. Returns { fresh, done }: fresh means a
// new window is about to open; done() has to be called once the tab is there.
async function prepare(log = () => {}) {
  const none = { fresh: false, done: () => {} };
  if (!process.env.I3SOCK) return none;
  let i3;
  try {
    i3 = await I3.open(process.env.I3SOCK);
    if ([...nodes(await i3.ask(TREE))].some(n => isFirefox(n) && (n.marks || []).includes(MARK))) { i3.close(); return none; }

    let caught;
    const landed = new Promise(r => { caught = r; });
    i3.onWindow = e => { if (e.change === 'new' && isFirefox(e.container)) caught(e.container.id); };
    await i3.ask(SUBSCRIBE, '["window"]');
    const file = path.join(RUNTIME, 'i3-layout.json');
    fs.writeFileSync(file, JSON.stringify({ type: 'workspace', name: 'agents', layout: 'splith', nodes: [{ type: 'con', name: 'agents', swallows: [{ class: '^(?i)firefox' }] }] }), { mode: 0o600 });
    const [r] = await i3.ask(RUN, `append_layout ${file}`);
    if (!r.success) throw new Error(r.error);
    for (const n of placeholders(await i3.ask(TREE))) await i3.ask(RUN, `[con_id=${n.id}] move scratchpad`);
    return {
      fresh: true,
      done: async () => {
        try {
          const id = await Promise.race([landed, new Promise(res => setTimeout(res, 1500, null))]);
          if (id) await i3.ask(RUN, `[con_id=${id}] mark --add ${MARK}`);
          // A placeholder still waiting would catch the user's next window.
          for (const n of placeholders(await i3.ask(TREE))) await i3.ask(RUN, `[con_id=${n.id}] kill`);
        } catch (e) { log('i3: ' + e.message); } finally { i3.close(); }
      },
    };
  } catch (e) {
    log('i3: ' + e.message);
    if (i3) i3.close();
    return none;
  }
}

module.exports = { prepare, MARK };
