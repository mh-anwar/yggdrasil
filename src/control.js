'use strict';
const net = require('net');
const { CONTROL } = require('./paths');

module.exports = msg => new Promise((resolve, reject) => {
  const s = net.connect(CONTROL);
  let buf = '';
  s.setEncoding('utf8');
  s.on('connect', () => s.write(JSON.stringify(msg) + '\n'));
  s.on('error', () => reject(new Error('Firefox is not connected. It has to be open with the Vulpine add-on on (its badge says ON).')));
  s.on('data', d => { buf += d; });
  s.on('end', () => {
    try { const r = JSON.parse(buf); if (r.error != null) reject(new Error(r.error)); else resolve(r.result); } catch (e) { reject(new Error('Firefox went away before it answered.')); }
  });
});
