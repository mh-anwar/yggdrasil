'use strict';
const test = require('node:test');
const assert = require('node:assert');
const { Redactor, MARK } = require('../src/redact');
const { takeObject, nextNonce, choose, field } = require('../src/keepassxc');

test('redacts a secret in every encoding it usually turns up in', () => {
  const s = 'p"a<ss> w&rd/é+1';
  const r = new Redactor(); r.add(s);
  const b = Buffer.from(s);
  for (const f of [s, encodeURIComponent(s), JSON.stringify({ x: s }), JSON.stringify({ y: JSON.stringify({ x: s }) }), new URLSearchParams({ p: s }).toString(), b.toString('hex')]) {
    const out = r.text(`before ${f} after`);
    assert.ok(out.includes(MARK), f);
    assert.ok(!out.includes(f.slice(1, -1)), out);
  }
  for (const prefix of ['', 'u:', 'me:', 'user:']) assert.ok(r.text(Buffer.from(prefix + s + ':tail').toString('base64')).includes(MARK), prefix);
  assert.deepEqual(r.deep({ a: [s], n: 1 }), { a: [MARK], n: 1 });
});

test('leaves ordinary text and screenshots alone, and forgets expired codes', async () => {
  const r = new Redactor(); r.add('abc'); r.add('hunter22'); r.add('123456', 20);
  assert.equal(r.text('abc normal'), 'abc normal');
  assert.equal(r.deep('data:image/png;base64,hunter22'), 'data:image/png;base64,hunter22');
  assert.equal(r.text('code 123456'), `code ${MARK}`);
  await new Promise(f => setTimeout(f, 40));
  assert.equal(r.text('order 123456'), 'order 123456');
});

test('KeePassXC framing, nonce and entry choice', () => {
  assert.equal(takeObject('{"a":"}'), null);
  assert.deepEqual(takeObject('{"a":"}\\""}{"b":1}'), [{ a: '}"' }, '{"b":1}']);
  assert.deepEqual([...nextNonce([255, 255, 0])], [0, 0, 1]);
  const es = [{ name: 'A', login: 'x', uuid: '1', password: 'topsecret' }, { name: 'B', login: 'y', uuid: '2', password: 'topsecret' }];
  assert.equal(choose(es, 'y', 'site').uuid, '2');
  assert.throws(() => choose(es, null, 'site'), e => /Several/.test(e.message) && !/topsecret/.test(e.message));
  assert.throws(() => choose([], null, 'site'), /no entry/);
  assert.equal(field({ stringFields: [{ 'KPH: api-key': 'k' }] }, 'api-key'), 'k');
});
