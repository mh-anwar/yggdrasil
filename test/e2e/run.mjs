// End to end: the real ygg, KeePassXC, Firefox and Chromium, off-screen.
//   make e2e            YGG_KEEP=1 keeps the folder with everything they wrote
import { execFileSync, spawn } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { Rig, SECRETS, sleep, until } from './rig.mjs';

const S = SECRETS, rig = new Rig();
let failed = 0;
const check = (name, ok, info = '') => { console.log(`${ok ? 'ok  ' : 'FAIL'} ${name}${ok ? '' : ': ' + String(typeof info === 'string' ? info : JSON.stringify(info)).slice(0, 800)}`); if (!ok) failed++; };

function code(at) {
  const h = crypto.createHmac('sha1', Buffer.from('Hello!\xde\xad\xbe\xef', 'latin1')).update(Buffer.from(Math.floor(at / 30000).toString(16).padStart(16, '0'), 'hex')).digest();
  return String((h.readUInt32BE(h[19] & 15) & 0x7fffffff) % 1e6).padStart(6, '0'); // the key is SECRETS.seed in base32
}
const codesNow = () => [-60000, -30000, 0].map(d => code(Date.now() + d));

const PAGES = {
  '/login': '<title>Login</title><form method=post action=otp><input name=q placeholder=Search><input name=u autocomplete=username><input name=p type=password><button>Sign in</button></form>',
  'POST /otp': '<title>Code</title><form method=post action=done><input name=code autocomplete=one-time-code><button>Verify</button></form>',
  'POST /done': '<title>Welcome</title><p>Welcome in',
};
const files = dir => fs.readdirSync(dir, { withFileTypes: true, recursive: true }).filter(e => e.isFile()).map(e => path.join(e.parentPath, e.name));
const read = f => { try { return fs.readFileSync(f); } catch { return Buffer.alloc(0); } };

/** Every way a secret is likely to be written. */
function forms(s) {
  const b = Buffer.from(s), all = [s, JSON.stringify(s).slice(1, -1), encodeURIComponent(s), new URLSearchParams({ s }).toString().slice(2), b.toString('hex')];
  for (const shift of [0, 1, 2]) all.push(Buffer.concat([Buffer.alloc(shift), b]).toString('base64').slice(shift && shift + 1, -4));
  return [...new Set(all)];
}

async function main() {
  // --- install, before anything runs
  let r = await rig.run(['install', '--dry-run']);
  check('a dry run finds both browsers and writes nothing', r.code === 0 && /\.mozilla/.test(r.out) && /chromium/.test(r.out) && !fs.existsSync(`${rig.T}/state`), r);
  r = await rig.run(['install']);
  const manifests = [`${rig.home}/.mozilla/native-messaging-hosts/yggdrasil_host.json`, `${rig.config}/chromium/NativeMessagingHosts/yggdrasil_host.json`];
  check('install', r.code === 0 && manifests.every(m => JSON.parse(read(m)).path === rig.ygg), r);
  rig.traceYgg();

  await rig.desktop();
  await rig.keepassxc({
    site: { Title: 'Site', UserName: 'mo@example.com', Password: S.password, URL: 'http://localhost', otp: `otpauth://totp/x?secret=${S.seed}&period=30&digits=6` },
    bank: { Title: 'Bank', UserName: 'mo', Password: S.bank, URL: 'http://127.0.0.1' },
    api: { Title: 'Some API', UserName: 'svc', Password: S.key, URL: 'https://api.example.com', 'KPH: extra': S.field },
    d1: { Title: 'Dup one', UserName: 'one', Password: S.dup1, URL: 'https://dup.example.com' },
    d2: { Title: 'Dup two', UserName: 'two', Password: S.dup2, URL: 'https://dup.example.com' },
  });

  // --- the first command starts the daemon; pairing goes through KeePassXC's own dialog
  check('status without a daemon', /That is fine/.test((await rig.run(['status'])).out));
  const pairing = rig.run(['pair']);
  const dialog = (await until('the pairing dialog', () => rig.sh('xdotool', 'search', '--onlyvisible', '--name', 'association request'))).split('\n')[0];
  await sleep(500);
  rig.sh('xdotool', 'windowfocus', '--sync', dialog); rig.sh('xdotool', 'type', 'yggdrasil'); rig.sh('xdotool', 'key', 'Return');
  r = await pairing;
  check('pair', r.code === 0, r);
  rig.i3('[class="(?i)keepassxc"] move container to workspace 9');

  // Programs of their own, since no rule allows a shell.
  const tool = `${rig.T}/tool`;
  fs.writeFileSync(tool, `#!/bin/sh
case "$1" in
  forms) echo "len \${#K} $K"; for f in base64 base32; do printf %s "u:$K" | $f; done; python3 -c 'import os; print(os.environ["K"][::-1])'; echo "$X" >&2;;
  length) echo \${#K};;
  copy) cat; echo "$K"; exit 3;;
esac
`, { mode: 0o755 });
  const config = `${rig.config}/yggdrasil/rules.json`;
  fs.mkdirSync(path.dirname(config), { recursive: true, mode: 0o700 });
  fs.writeFileSync(config, JSON.stringify({ version: 1, default: 'ask', rules: [
    { agent: 'claude', site: 'localhost', use: 'sign_in', action: 'allow' }, { agent: '*', site: '127.0.0.1', use: '*', action: 'never' },
    ...[tool, '/usr/bin/true'].map(program => ({ agent: 'claude', site: 'example.com', use: 'command', program, action: 'allow' }))] }), { mode: 0o600 });

  rig.i3('workspace 2');
  const [firefox, chromium] = [await rig.browser('firefox'), await rig.browser('chromium')];
  const status = await until('both browsers', async () => { const s = (await rig.run(['status'])).out; return /firefox connected/.test(s) && /chrom\w+ connected/.test(s) && s; }, 90000);
  check('status names both browsers and KeePassXC', /keepassxc: ready/.test(status), status);

  // --- the user works in another window from here on
  rig.i3('workspace 5');
  fs.writeFileSync(`${rig.T}/app.py`, `import tkinter as tk\nr=tk.Tk(); r.title("OtherApp"); t=tk.Text(r); t.pack(); t.focus_force()\ndef s(e): open("${rig.T}/typed","w").write(t.get("1.0","end-1c"))\nt.bind("<KeyRelease>",s); r.mainloop()`);
  rig.start('python3', [`${rig.T}/app.py`]);
  await until('the other window', () => rig.sh('xdotool', 'search', '--onlyvisible', '--name', 'OtherApp'));
  await sleep(700);
  const events = [];
  const watch = spawn('i3-msg', ['-s', `${rig.T}/i3.sock`, '-t', 'subscribe', '-m', '["window","workspace"]'], { env: rig.env, detached: true });
  rig.procs.push(watch);
  watch.stdout.setEncoding('utf8').on('data', d => events.push(...d.split('\n').filter(l => l.startsWith('{"change":"focus"')).map(l => l.slice(0, 200))));
  let sent = '', typing = true;
  const typist = (async () => { for (let i = 0; typing; i++) { const c = 'abcdefghijklmnopqrstuvwxyz'[i % 26]; await new Promise(ok => spawn('xdotool', ['key', c], { env: rig.env }).on('close', ok)); sent += c; await sleep(30); } })();

  const claude = rig.agent('claude'), codex = rig.codex();
  await claude.rpc('initialize', { protocolVersion: '2025-11-25', capabilities: {}, clientInfo: { name: 'test', version: '1' } });
  const tools = (await claude.rpc('tools/list')).result.tools.map(t => t.name);
  check('an agent has two tools and no more', String(tools) === 'sign_in,run_with_secrets', tools);

  // --- sign in with a code, in both browsers at the same time
  const used = [];
  const visits = await Promise.all([firefox, chromium].map(async b => {
    const mount = b.mount(PAGES), url = `${b.http}/${mount}/login`;
    return { b, mount, url, tab: await b.open(url) };
  }));
  const results = await Promise.all(visits.map(v => claude.signIn({ url: v.url, tab_id: v.tab })));
  for (const [i, { b, mount }] of visits.entries()) {
    const posts = b.posts(mount), [first, second] = posts.map(p => p.params);
    used.push(second?.code);
    check(`${b.kind}: signed in with password and code`, results[i].status === 'signed_in' && results[i].account === 'mo@example.com', results[i]);
    check(`${b.kind}: the site got exactly the right values, once`, posts.length === 2 && first.u === 'mo@example.com' && first.p === S.password && first.q === '' && codesNow().includes(second.code), posts.length);
  }

  // --- the same address in both browsers
  const both = `${firefox.http}/${firefox.mount(PAGES)}/login`;
  await firefox.open(both); const other = await chromium.open(both);
  r = await claude.signIn({ url: both });
  check('a tab open in both browsers is ambiguous', r.code === 'ambiguous_tab' && r.tabs?.length === 2 && r.tabs.every(t => t.choice), r);
  const pick = r.tabs?.find(t => t.browser !== 'firefox');
  r = await claude.signIn({ url: both, choice: pick?.choice });
  check('the choice picks one of them', r.status === 'signed_in' && r.tab_id === other && r.browser === pick.browser, r);
  used.push(firefox.site.log.filter(l => l.params.code).at(-1)?.params.code);

  // --- never, also for an agent that is started with hardly any variables: it has to find the same rules
  const bank = `${firefox.otherHttp}/${firefox.mount(PAGES)}/login`;
  await firefox.open(bank);
  r = await claude.signIn({ url: bank });
  check('never: refused, and nothing reached the site', r.code === 'denied_by_rule' && !firefox.site.log.some(l => l.method === 'POST' && l.host?.startsWith('127.')), r);
  r = await codex.signIn({ url: bank });
  check('never: refused to an agent with a stripped environment, too', r.code === 'denied_by_rule', r);
  r = await claude.signIn({ url: `${firefox.http}/nowhere` });
  check('an address no tab shows', r.code === 'no_tab', r);

  // --- a question, while the user is typing
  const asked = firefox.mount(PAGES), askedUrl = `${firefox.http}/${asked}/login`;
  await firefox.open(askedUrl);
  const question = codex.signIn({ url: askedUrl });
  await sleep(3000);
  check('nothing is filled while the question is open', firefox.posts(asked).length === 0);

  // --- commands
  r = await claude.command({ argv: [tool, 'forms'], secrets: { K: { url: 'api.example.com' }, X: { url: 'api.example.com', field: 'extra' } } });
  check('a command gets the key and its output does not have it', r.status === 'exited' && r.exit_code === 0 && r.stdout.startsWith(`len ${S.key.length} [redacted`) && ![...forms(S.key), [...S.key].reverse().join('')].some(f => r.stdout.includes(f)) && r.stdout.split('[redacted').length === 5 && /^\[redacted/.test(r.stderr), r);
  r = await claude.command({ argv: ['true'], secrets: { K: { url: 'dup.example.com' } } });
  check('several accounts are named with ids', r.code === 'ambiguous_account' && r.accounts?.length === 2 && r.accounts.every(a => a.id), r);
  r = await claude.command({ argv: [tool, 'length'], secrets: { K: { url: 'dup.example.com', account: r.accounts?.[1]?.id } } });
  check('and one can be picked by its id', r.stdout === `${S.dup1.length}\n`, r);
  r = await rig.run(['run', '--agent', 'claude', 'K=api.example.com', '--', tool, 'copy'], { stdin: 'in ' });
  check('ygg run', r.code === 3 && r.out === 'in [redacted by yggdrasil]\n', r);
  r = await rig.run(['run', '--agent', 'claude', 'K=http://127.0.0.1', '--', 'touch', `${rig.T}/ran`]);
  check('ygg run: never is 125 and the command does not run', r.code === 125 && !fs.existsSync(`${rig.T}/ran`), r);

  // The rules name two programs. Everything else asks, and a shell whatever the rules say.
  const spot = claude.command({ argv: ['sh', '-c', 'echo "$K" | tr a-z b-za'], secrets: { K: { url: 'api.example.com' } } });

  // --- the user was never disturbed
  typing = false; await typist; await sleep(500);
  const typed = String(read(`${rig.T}/typed`));
  check(`typing in another window: no key of ${sent.length} was lost, no focus change`, sent.length > 50 && typed === sent && !events.length, `${sent}\n${typed}\n${events}`);
  watch.kill();

  // --- the package as it ships: the popup's page in an ordinary tab, where a browser tool could click, can do nothing
  rig.i3('workspace 2');
  for (const b of [firefox, chromium]) {
    const page = await b.popup();
    const text = await until('the refusal', () => page.js(`document.getElementById('trouble').textContent`));
    await sleep(1000);
    check(`${b.kind}: the popup in an ordinary tab is refused`, /only from the toolbar button/.test(text) && await page.js(`document.querySelectorAll('article, button[data-decision]').length`) === 0 && firefox.posts(asked).length === 0, text);
    await page.close();
  }

  // --- a tool with a debugger speaks on our connection as the extension itself: it hears of the questions, and may do nothing about them
  const rulesBefore = String(read(config));
  const forged = JSON.parse((await chromium.cdp('Runtime.evaluate', { awaitPromise: true, expression: `new Promise(ok => {
    const heard = [], port = chrome.runtime.connectNative('yggdrasil_host');
    port.onMessage.addListener(m => { heard.push(m); if (m.type === 'approvals') for (const q of m.items) port.postMessage({ type: 'answer', id: q.id, decision: 'allow_once', account_id: q.accounts[0].id }); });
    port.postMessage({ type: 'hello', protocol: 1, role: 'browser', browser: 'chromium', version: '0.1.0' });
    port.postMessage({ type: 'put_rule', id: 'r1', rule: { agent: 'codex', site: 'localhost', use: 'sign_in', action: 'allow' } });
    setTimeout(() => { port.disconnect(); ok(JSON.stringify(heard)); }, 2000);
  })` }, chromium.workerSession)).result.value);
  check('through a debugger the extension can neither answer nor make a rule', forged.some(m => m.type === 'welcome' && m.may_answer === false && m.reason === 'remote_controlled') && forged.find(m => m.type === 'approvals')?.items.length === 2
    && forged.filter(m => m.type === 'error' && m.code === 'remote_controlled').length === 3 && firefox.posts(asked).length === 0 && String(read(config)) === rulesBefore, forged);

  // --- nor can an agent in a terminal that it has made
  const forgedTerminal = rig.terminal(['approve'], { plain: true });
  await forgedTerminal.sees('(1-4)');
  forgedTerminal.types('1\n');
  await forgedTerminal.sees('in an ordinary terminal window');
  check('a terminal made by a program is refused', await forgedTerminal.ended === 1 && firefox.posts(asked).length === 0, forgedTerminal.text);

  // --- so the user answers in a terminal
  const terminal = rig.terminal(['approve']);
  await terminal.sees('codex wants to sign in to localhost');
  await terminal.sees('(1-4)');
  terminal.types('1\n');
  await terminal.sees('It runs code given on the spot, so it cannot be allowed for good.');
  await terminal.sees('(1-3)');
  check('a shell is asked about in spite of the rule, and cannot be allowed for good', /Program: \S+\/sh/.test(terminal.text) && !/Always allow for/.test(terminal.text), terminal.text);
  terminal.types('2\n');
  r = await question;
  used.push(firefox.posts(asked).at(-1)?.params.code);
  check('allowed once in a terminal: signed in', r.status === 'signed_in' && firefox.posts(asked).length === 2, r);
  r = await spot;
  check('and the shell gets nothing when refused', r.code === 'refused_by_user', r);
  check('ygg approve ends when nothing is left', await terminal.ended === 0, terminal.text);

  // --- started too early, it waits; and no browser here can show a question, so the desktop does, with a button
  const early = rig.terminal(['approve']);
  await early.sees('This waits for the next one');
  const lateUrl = `${chromium.http}/${chromium.mount(PAGES)}/login`;
  await chromium.open(lateUrl);
  const third = codex.signIn({ url: lateUrl });
  await early.sees('codex wants to sign in to localhost');
  await early.sees('(1-4)');
  early.types('3\n');
  r = await third;
  check('ygg approve waits for the question', r.code === 'refused_by_user' && await early.ended === 0, [r, early.text]);
  const fourth = codex.signIn({ url: lateUrl });
  let place = 0; // the extensions of the two browsers show notifications as well, without a button
  const win = (await until('the terminal window it opens', async () => {
    try { rig.sh('dunstctl', 'action', String(place++ % 6)); } catch { /* none there */ }
    await sleep(700);
    return rig.sh('xdotool', 'search', '--onlyvisible', '--class', 'xterm');
  })).split('\n')[0];
  await sleep(1500);
  rig.sh('xdotool', 'windowfocus', '--sync', win); rig.sh('xdotool', 'type', '3'); rig.sh('xdotool', 'key', 'Return');
  r = await fourth;
  check('the button of the notification opens a terminal window, where the answer counts', r.code === 'refused_by_user', r);

  // --- and in the popup of a browser that nobody controls, with the mouse and the keyboard
  rig.i3('workspace 6');
  const free = await rig.freeChromium();
  await until('the free browser', async () => /chromium connected, extension \d[.\d]*$/m.test((await rig.run(['status'])).out), 40000);
  const states = (await rig.run(['status'])).out;
  check('status tells which browsers cannot answer', states.split('cannot answer questions').length === 3, states);
  const againUrl = `${chromium.http}/${chromium.mount(PAGES)}/login`;
  await chromium.open(againUrl);
  const second = codex.signIn({ url: againUrl });
  await sleep(1500);
  await free.openPopup();
  await sleep(1500);
  if (process.env.YGG_SHOT) rig.shot(process.env.YGG_SHOT);
  rig.sh('xdotool', 'key', 'Tab', 'Tab', 'Tab', 'Return'); // from "Allow once" to "Never"
  r = await second;
  check('once was once, and "Never" in the real popup refuses', r.code === 'refused_by_user', r);
  r = await codex.signIn({ url: againUrl });
  check('and is remembered', r.code === 'denied_by_rule', r);
  await free.quit();
  rig.i3('workspace 2');

  // --- a locked database
  rig.lockKeepassxc(); await sleep(1000);
  const locked = `${chromium.http}/${chromium.mount(PAGES)}/login`;
  await chromium.open(locked);
  r = await claude.signIn({ url: locked });
  check('a locked database says so', r.code === 'vault_locked', r);

  // --- what the user can read afterwards
  const history = await rig.run(['history']), rules = await rig.run(['rules']);
  check('the history shows who did what', /claude +sign in to localhost as mo@example.com \(Site\).*signed in/.test(history.out) && /refused by a rule/.test(history.out) && /codex.*refused by you/.test(history.out) && /run \S+\/sh, which runs what it is given, with K from api.example.com.*refused by you/.test(history.out), history.out);
  check('the rules show the new one', /codex +localhost +signing in +never/.test(rules.out), rules.out);

  // --- stop, search, uninstall
  await firefox.quit(); firefox.stopped = true; await chromium.quit(); chromium.stopped = true;
  r = await rig.run(['stop']);
  check('stop', r.code === 0 && /has stopped/.test(r.out), r);
  await sleep(1000);

  const secrets = [...new Set([...Object.values(S).flatMap(forms), ...used.filter(Boolean)])];
  const heard = secrets.filter(s => rig.said.includes(s));
  check(`no secret in anything ygg said (${rig.said.length} characters, ${secrets.length} forms)`, used.filter(Boolean).length === 4 && heard.length === 0, heard);
  const all = [...new Set([...files(rig.T), ...rig.browsers.flatMap(b => files(b.dir))])].filter(f => !f.endsWith('t.kdbx'));
  // Six digits turn up by chance in a browser's files, so codes are only looked for in ours.
  const own = f => f.includes('/yggdrasil/') || f.startsWith(rig.trace);
  const found = all.flatMap(f => { const b = read(f); return secrets.filter(s => (s.length > 6 || own(f)) && (b.includes(s) || s.length > 6 && b.includes(Buffer.from(s, 'utf16le')))).map(s => `${f}: ${s}`); });
  check(`no secret in any of ${all.length} files`, all.length > 50 && all.some(own) && found.length === 0, found);

  const traces = files(rig.trace).map(f => String(read(f)));
  const sockets = traces.join('\n').split('\n').filter(l => /\bsocket(pair)?\(/.test(l));
  const foreign = sockets.filter(l => !/\bsocket(pair)?\(AF_UNIX,/.test(l));
  check(`every socket of ${traces.length} ygg processes is a unix socket (${sockets.length})`, traces.length >= 10 && sockets.length >= 10 && foreign.length === 0, foreign);
  check('the extension made no request except for its own files', chromium.requests.every(u => u.startsWith('chrome-extension://')), chromium.requests);

  r = await rig.run(['uninstall']);
  const left = files(rig.T).filter(f => /yggdrasil_host|install\.json|codex\.json/.test(f));
  check('uninstall removes the manifests and keeps rules and history', r.code === 0 && !left.length && fs.existsSync(config) && fs.existsSync(`${rig.T}/state/yggdrasil/history.jsonl`), [r, left]);
}

try { await main(); } catch (e) { failed++; console.error('ERROR', e); if (process.env.YGG_SHOT) try { rig.shot(process.env.YGG_SHOT); } catch { /* no picture */ } }
await rig.stop();
console.log(failed ? `${failed} FAILED` : 'all passed');
process.exit(failed ? 1 : 0);
