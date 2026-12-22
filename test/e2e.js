'use strict';
// End to end, off-screen: Xvfb + a nested i3, a throwaway HOME, the real
// Firefox with the signed add-on, and the real KeePassXC with a test database.
// Nothing touches the user's own Firefox, KeePassXC or i3.
//   node test/e2e.js      (needs Xvfb, i3, xdotool, keepassxc, "agent-keys addon" run once)
const { spawn, execFileSync } = require('child_process');
const fs = require('fs');
const http = require('http');
const os = require('os');
const path = require('path');

const ROOT = path.resolve(__dirname, '..');
const T = fs.mkdtempSync(path.join(os.tmpdir(), 'ak-')); // short: unix socket paths are limited to 108 bytes
const DPY = process.env.TEST_DISPLAY || ':97';
const XPI = path.join(process.env.XDG_STATE_HOME || path.join(os.homedir(), '.local/state'), 'agent-keys/addon');
const env = { PATH: process.env.PATH, LANG: 'C.UTF-8', USER: 'aktest', HOME: `${T}/home`, TMPDIR: `${T}/tmp`, XDG_RUNTIME_DIR: `${T}/run`, DISPLAY: DPY, I3SOCK: `${T}/i3.sock`, NO_AT_BRIDGE: '1', QT_QPA_PLATFORM: 'xcb' };
for (const d of ['home/.config', 'tmp', 'run', 'profile/extensions']) fs.mkdirSync(`${T}/${d}`, { recursive: true, mode: 0o700 });

const procs = [];
const start = (cmd, args, extra = {}) => { const p = spawn(cmd, args, { env: { ...env, ...extra }, stdio: ['pipe', fs.openSync(`${T}/${path.basename(cmd)}.log`, 'a'), fs.openSync(`${T}/${path.basename(cmd)}.log`, 'a')], detached: true }); procs.push(p); return p; };
const sh = (cmd, ...args) => execFileSync(cmd, args, { env, encoding: 'utf8', stdio: ['pipe', 'pipe', 'pipe'] }).trim();
const sleep = ms => new Promise(r => setTimeout(r, ms));
async function until(what, fn, ms = 30000) { const end = Date.now() + ms; for (;;) { try { const v = await fn(); if (v) return v; } catch (e) { if (Date.now() > end) throw e; } if (Date.now() > end) throw new Error('timed out: ' + what); await sleep(150); } }
let failed = 0;
const check = (name, ok, info = '') => { console.log(`${ok ? 'ok  ' : 'FAIL'} ${name}${ok ? '' : '  ' + String(info).slice(0, 600)}`); if (!ok) failed++; };

const PW = 'c0rrect "horse" <b&t>/é+await 9', API = 'sk-test-1234567890abcdef';
const posts = [];
const FORM = `<title>Login</title><form method=post action=/done><input name=q placeholder=Search><input name=u autocomplete=username><input name=p type=password><button>Sign in</button></form>
<script>addEventListener('input', e => { document.title = 'typed ' + e.target.name })</script>`;
const PAGES = {
  '/me': '<title>User page</title><textarea id=t autofocus style="width:90%;height:300px"></textarea><script>t.oninput=()=>fetch("/typed",{method:"POST",body:t.value})</script>',
  '/login': FORM,
  '/step1': '<title>Step 1</title><form action=/step2 method=post><input type=email name=u id=identifier><button>Next</button></form>',
  '/step2': '<title>Step 2</title><form action=/otp method=post><input type=password name=p><button>Next</button></form>',
  '/otp': '<title>Code</title><form action=/done method=post><input name=code autocomplete=one-time-code><button>Verify</button></form>',
  '/digits': `<title>Digits</title><form action=/done method=post>${'<input maxlength=1 name=d size=1>'.repeat(6)}<button>Verify</button></form>`,
  '/shadow': '<title>Shadow</title><div id=h></div><script>h.attachShadow({mode:"closed"}).innerHTML="<input autocomplete=username><input type=password>"</script>',
  '/signup': '<title>Sign up</title><input type=email name=e><input type=password name=a><input type=password name=b>',
  '/evil': '<title>Echo</title><input name=u autocomplete=username><input type=password id=p><pre id=o></pre><script>p.oninput=()=>{o.textContent=p.value+" "+btoa(unescape(encodeURIComponent("me:"+p.value)));console.log("got",p.value)}</script>',
};
let typed = '';
const server = http.createServer((q, r) => {
  let b = ''; q.on('data', d => { b += d; }); q.on('end', () => {
    if (q.url === '/typed') { typed = b; r.end(); return; }
    if (q.method === 'POST') posts.push([q.url, Object.fromEntries(new URLSearchParams(b)), b]);
    r.setHeader('content-type', 'text/html; charset=utf-8'); r.end('<!doctype html>' + (PAGES[q.url] || '<title>Done</title>welcome in'));
  });
});

function client(launcher) {
  const p = spawn(`${T}/home/.local/state/agent-keys/${launcher}`, [], { env, stdio: ['pipe', 'pipe', 'inherit'], cwd: T });
  procs.push(p);
  let buf = '', n = 0; const w = new Map(); p.seen = '';
  p.stdout.setEncoding('utf8');
  p.stdout.on('data', d => { p.seen += d; buf += d; for (let i; (i = buf.indexOf('\n')) >= 0; buf = buf.slice(i + 1)) { const m = JSON.parse(buf.slice(0, i)); if (w.has(m.id)) { w.get(m.id)(m); w.delete(m.id); } } });
  const rpc = (method, params) => new Promise(res => { w.set(++n, res); p.stdin.write(JSON.stringify({ jsonrpc: '2.0', id: n, method, params }) + '\n'); });
  return { p, rpc, call: async (name, args) => { const m = await rpc('tools/call', { name, arguments: args }); const r = m.result || { isError: true, content: [{ text: JSON.stringify(m.error) }] }; return { err: !!r.isError, text: r.content.map(c => c.text || `[${c.type}]`).join('\n') }; } };
}

const x = s => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/"/g, '&quot;');
const entry = (id, f) => `<Entry><UUID>${Buffer.from(id.padEnd(16, '0')).toString('base64')}</UUID>${Object.entries(f).map(([k, v]) => `<String><Key>${k}</Key><Value>${x(v)}</Value></String>`).join('')}</Entry>`;

(async () => {
  await new Promise(r => server.listen(0, r));
  const port = server.address().port, site = `http://localhost:${port}`;
  // --- desktop
  start('Xvfb', [DPY, '-screen', '0', '1600x1000x24', '-nolisten', 'tcp']);
  await until('Xvfb', () => sh('xdotool', 'getdisplaygeometry'));
  fs.writeFileSync(`${T}/i3.conf`, `font pango:monospace 8\nipc-socket ${T}/i3.sock\nfocus_follows_mouse no\nfocus_on_window_activation focus\nfor_window [class="KeePassXC"] floating enable\n`);
  start('i3', ['-c', `${T}/i3.conf`], { I3SOCK: '' });
  await until('i3', () => fs.existsSync(`${T}/i3.sock`) && sh('i3-msg', '-s', `${T}/i3.sock`, '-t', 'get_version'));
  const i3 = (...a) => sh('i3-msg', '-s', `${T}/i3.sock`, ...a);
  // --- KeePassXC
  const kv = { UserName: 'mo@example.com', Password: PW, URL: `${site}/login`, otp: 'otpauth://totp/x?secret=JBSWY3DPEHPK3PXP&period=30&digits=6' };
  fs.writeFileSync(`${T}/db.xml`, `<?xml version="1.0"?><KeePassFile><Meta><Generator>t</Generator></Meta><Root><Group><UUID>${Buffer.from('rootrootrootroot').toString('base64')}</UUID><Name>Root</Name>
${entry('site', { Title: 'Site', ...kv })}${entry('api', { Title: 'Some API', UserName: 'svc', Password: API, URL: 'https://api.example.com', 'KPH: extra': 'extra-value-777' })}${entry('nourl', { Title: 'No Url', UserName: 'n', Password: 'nourlsecret' })}
${entry('d1', { Title: 'Dup one', UserName: 'one', Password: 'dupsecret1', URL: 'https://dup.example.com' })}${entry('d2', { Title: 'Dup two', UserName: 'two', Password: 'dupsecret2', URL: 'https://dup.example.com' })}</Group></Root></KeePassFile>`);
  execFileSync('keepassxc-cli', ['import', '-p', `${T}/db.xml`, `${T}/t.kdbx`], { env: { ...env, QT_QPA_PLATFORM: 'offscreen' }, input: 'testpass\ntestpass\n', stdio: ['pipe', 'pipe', 'pipe'] });
  fs.writeFileSync(`${T}/kp.ini`, '[General]\nConfigVersion=2\nUpdateCheckMessageShown=true\n[GUI]\nCheckForUpdates=false\n[Browser]\nEnabled=true\nAlwaysAllowAccess=true\nAllowGetDatabaseEntriesRequest=true\nUpdateBinaryPath=false\n');
  const kp = start('dbus-run-session', ['--', 'keepassxc', '--config', `${T}/kp.ini`, '--localconfig', `${T}/kpl.ini`, '--pw-stdin', `${T}/t.kdbx`]);
  kp.stdin.end('testpass\n');
  await until('KeePassXC socket', () => fs.existsSync(`${T}/run/app/org.keepassxc.KeePassXC/org.keepassxc.KeePassXC.BrowserServer`));
  await until('KeePassXC window', () => sh('xdotool', 'search', '--onlyvisible', '--class', 'keepassxc'));
  await sleep(1500);
  // --- install and pair, as the user would
  sh('node', `${ROOT}/bin/agent-keys.js`, 'install');
  const pairing = start('node', [`${ROOT}/bin/agent-keys.js`, 'pair']);
  const dlg = (await until('pairing dialog', () => sh('xdotool', 'search', '--onlyvisible', '--name', 'association request'))).split('\n')[0];
  await sleep(500);
  sh('xdotool', 'windowfocus', '--sync', dlg); sh('xdotool', 'type', 'agents'); sh('xdotool', 'key', 'Return');
  await until('paired', () => pairing.exitCode === 0);
  check('pairs with KeePassXC through its own dialog', true);
  i3('[class="(?i)keepassxc"] move container to workspace 9');
  // --- Firefox with the signed add-on
  const xpi = fs.readdirSync(XPI).find(f => f.endsWith('.xpi'));
  fs.copyFileSync(path.join(XPI, xpi), `${T}/profile/extensions/{b856c6db-0943-4813-b2c0-b8f6f853b8d9}.xpi`);
  fs.writeFileSync(`${T}/profile/user.js`, Object.entries({ 'extensions.autoDisableScopes': 0, 'extensions.enabledScopes': 15, 'browser.shell.checkDefaultBrowser': false, 'browser.aboutwelcome.enabled': false, 'datareporting.policy.dataSubmissionEnabled': false, 'toolkit.telemetry.reportingpolicy.firstRun': false, 'browser.startup.homepage_override.mstone': 'ignore', 'termsofuse.bypassNotification': true, 'extensions.update.enabled': false, 'app.update.enabled': false }).map(([k, v]) => `user_pref(${JSON.stringify(k)}, ${JSON.stringify(v)});`).join('\n'));
  start('firefox', ['--profile', `${T}/profile`, '--no-remote', `${site}/me`]);
  await until('add-on connected', () => fs.existsSync(`${T}/run/agent-keys/control.sock`) && /ok +Firefox/.test(sh('node', `${ROOT}/bin/agent-keys.js`, 'status')), 60000);
  check('status: Firefox and KeePassXC both connected', true);
  // --- the user types all along
  await sleep(1500);
  const me = sh('xdotool', 'search', '--onlyvisible', '--name', 'User page').split('\n')[0];
  sh('xdotool', 'windowfocus', '--sync', me); sh('xdotool', 'mousemove', '300', '300', 'click', '1');
  await sleep(300);
  let sent = '', typing = true;
  const typist = (async () => { let i = 0; while (typing) { const c = 'abcdefghijklmnopqrstuvwxyz'[i++ % 26]; await new Promise(r => { const p = spawn('xdotool', ['key', c], { env }); p.on('close', r); }); sent += c; await sleep(35); } })();
  await sleep(800);
  check('the simulated user can type', typed.length > 3, typed);

  const ff = client('mcp-firefox'), kc = client('mcp-keepass'), ff2 = client('mcp-firefox');
  await ff.rpc('initialize', {}); await kc.rpc('initialize', {}); await ff2.rpc('initialize', {});
  const open = async (c, url) => { const r = await c.call('tabs_create', { url }); const m = /"tabId":\s*(\d+)/.exec(r.text); if (!m) throw new Error(r.text); return Number(m[1]); };
  const press = (tab, text) => ff.call('javascript_exec', { tabId: tab, code: `[...document.querySelectorAll('button')].find(b=>b.textContent===${JSON.stringify(text)}).click(); 1` });

  const tab = await open(ff, `${site}/login`);
  await sleep(300);
  const spaces = JSON.parse(i3('-t', 'get_workspaces'));
  check('the agents\' window is hidden in the scratchpad, the user\'s workspace did not change', i3('-t', 'get_marks').includes('_agent_keys') && spaces.find(w => w.focused).name === '1' && !spaces.some(w => w.name === 'agents'), JSON.stringify(spaces));
  let r = await kc.call('login', { tabId: tab });
  check('login fills username and password', /"filled"/.test(r.text) && /username/.test(r.text) && /password/.test(r.text), r.text);
  check('the page noticed the input', /typed p/.test((await ff.call('tabs_list', {})).text));
  await press(tab, 'Sign in');
  await until('form post', () => posts.length === 1);
  check('the site received the exact password, and the search box stayed empty', posts[0][1].p === PW && posts[0][1].u === 'mo@example.com' && posts[0][1].q === '', JSON.stringify(posts[0]));

  // multi-step with a one-time code
  await ff.call('navigate', { tabId: tab, url: `${site}/step1` });
  for (const b of ['Next', 'Next', 'Verify']) { r = await kc.call('login', { tabId: tab }); check(`multi-step login (${JSON.parse(r.err ? '{}' : r.text).filled})`, /"status": "filled"/.test(r.text), r.text); const n = posts.length; await press(tab, b); await until('step', () => posts.length > n); await sleep(600); }
  check('multi-step values arrived', posts[1][1].u === 'mo@example.com' && posts[2][1].p === PW && /^\d{6}$/.test(posts[3][1].code), JSON.stringify(posts.slice(1)));
  await ff.call('navigate', { tabId: tab, url: `${site}/digits` });
  await kc.call('login', { tabId: tab }); { const n = posts.length; await press(tab, 'Verify'); await until('digits', () => posts.length > n); check('six-box code', /^(d=\d&?){6}$/.test(posts.at(-1)[2]), posts.at(-1)[2]); }
  await ff.call('navigate', { tabId: tab, url: `${site}/shadow` });
  check('fields in a closed shadow root', /"status": "filled"/.test((await kc.call('login', { tabId: tab })).text));
  await ff.call('navigate', { tabId: tab, url: `${site}/signup` });
  check('leaves sign-up forms alone', /ambiguous/.test((await kc.call('login', { tabId: tab })).text));

  // leaks: a page that repeats the password everywhere, and an agent that asks for it
  await ff.call('navigate', { tabId: tab, url: `${site}/evil` });
  await kc.call('login', { tabId: tab });
  const reads = [await ff.call('javascript_exec', { tabId: tab, code: 'document.querySelector("#p").value' }), await ff.call('javascript_exec', { tabId: tab, code: '({v: document.querySelector("#p").value, h: document.body.innerHTML})' }),
    await ff.call('get_page_text', { tabId: tab }), await ff.call('read_page', { tabId: tab }), await ff.call('read_console', { tabId: tab })];
  check('reading the password back gives a placeholder', reads.slice(0, 3).every(q => q.text.includes('redacted by agent-keys')), JSON.stringify(reads.map(q => q.text)));

  // another site gets nothing
  const other = await open(ff2, `http://127.0.0.1:${port}/login`);
  r = await kc.call('login', { tabId: other });
  check('a different address gets no password', r.err && /no entry/.test(r.text), r.text);
  check('a second agent works side by side', (await ff2.call('get_page_text', { tabId: other })).text.includes('Login') && !(await ff.call('get_page_text', { tabId: tab })).err);
  const shot = await ff.call('screenshot', { tabId: tab });
  check('screenshots work while the window is hidden', !shot.err && /\[image\]/.test(shot.text), shot.text);

  // commands
  r = await kc.call('run_with_secrets', { argv: ['sh', '-c', 'echo "len ${#K} $K"; printf %s "u:$K" | base64; echo "$X" >&2'], secrets: { K: { url: 'api.example.com' }, X: { entry: 'Some API', field: 'extra' } } });
  check('run_with_secrets passes the key and hides it', r.text.includes(`len ${API.length} [redacted`) && !r.text.includes(API) && !r.text.includes('extra-value'), r.text);
  r = await kc.call('run_with_secrets', { argv: ['true'], secrets: { K: { entry: 'No Url' } } });
  check('an entry without URL is refused instead of crashing KeePassXC', r.err && /no URL/.test(r.text), r.text);
  r = await kc.call('run_with_secrets', { argv: ['true'], secrets: { K: { url: 'dup.example.com' } } });
  check('several accounts: lists them without passwords', r.err && /Dup one/.test(r.text) && /Dup two/.test(r.text), r.text);
  check('find_entries', /Some API/.test((await kc.call('find_entries', { query: 'api' })).text));

  // the user was never disturbed
  typing = false; await typist; await sleep(500);
  check(`the user's typing was never interrupted (${sent.length} keys)`, typed === sent, `${sent}\n${typed}`);

  // the user works in another app on another workspace while Firefox sits elsewhere
  await ff.call('tabs_close', { tabId: tab }); await ff2.call('tabs_close', { tabId: other });
  await until('the agents\' window to close', () => !i3('-t', 'get_marks').includes('_agent_keys'));
  i3('workspace 5');
  fs.writeFileSync(`${T}/app.py`, `import tkinter as tk\nr=tk.Tk(); r.title("OtherApp"); t=tk.Text(r); t.pack(); t.focus_force()\ndef s(e): open("${T}/app.txt","w").write(t.get("1.0","end-1c"))\nt.bind("<KeyRelease>",s); r.mainloop()`);
  start('python3', [`${T}/app.py`]);
  await until('the other app', () => sh('xdotool', 'search', '--onlyvisible', '--name', 'OtherApp'));
  await sleep(700);
  const events = [];
  const sub = spawn('i3-msg', ['-s', `${T}/i3.sock`, '-t', 'subscribe', '-m', '["window","workspace"]'], { env });
  procs.push(sub);
  sub.stdout.on('data', d => events.push(...String(d).split('\n').filter(l => l.startsWith('{"change":"focus"')).map(l => l.slice(0, 160))));
  sent = ''; typing = true;
  const typist2 = (async () => { let i = 0; while (typing) { const c = 'abcdefghijklmnopqrstuvwxyz'[i++ % 26]; await new Promise(r => { const p = spawn('xdotool', ['key', c], { env }); p.on('close', r); }); sent += c; await sleep(5); } })();
  await sleep(500);
  const again = await open(ff, `${site}/login`);
  await kc.call('login', { tabId: again }); await ff.call('screenshot', { tabId: again });
  await sleep(500); typing = false; await typist2; await sleep(500);
  const got = fs.readFileSync(`${T}/app.txt`, 'utf8');
  check(`in another app: no lost key (${sent.length}), no focus or workspace change`, got === sent && !events.length, `${sent}\n${got}\n${events}`);
  check('no placeholder is left waiting for the user\'s next window', !/"class":"\^\(\?i\)firefox/.test(i3('-t', 'get_tree')));
  i3('workspace 1'); sh('xdotool', 'windowfocus', '--sync', me); sh('xdotool', 'key', 'ctrl+n');
  let own = false;
  try { own = await until('own window', () => JSON.parse(i3('-t', 'get_workspaces')).find(w => w.focused).name === '1' && sh('xdotool', 'getactivewindow') !== me, 8000); } catch (e) { /* reported below */ }
  check('the user\'s own new window still opens in front of them', own);

  const everything = ff.p.seen + ff2.p.seen + kc.p.seen;
  const files = fs.readdirSync(`${T}/home/.local/state/agent-keys`).filter(f => /log|jsonl/.test(f)).map(f => fs.readFileSync(`${T}/home/.local/state/agent-keys/${f}`, 'utf8')).join('');
  const leaks = [PW, JSON.stringify(PW).slice(1, -1), encodeURIComponent(PW), API, 'extra-value-777', 'dupsecret', 'nourlsecret', Buffer.from('me:' + PW).toString('base64').slice(6, 40), ...posts.map(q => q[1].code).filter(Boolean)];
  check('no secret in anything any agent received', !leaks.some(s => everything.includes(s)), leaks.find(s => everything.includes(s)));
  check('no secret in any log file', !leaks.some(s => files.includes(s)));

  // lock
  sh('xdotool', 'search', '--class', 'keepassxc');
  const { withVault } = (() => { Object.assign(process.env, { XDG_RUNTIME_DIR: env.XDG_RUNTIME_DIR, HOME: env.HOME }); delete process.env.XDG_STATE_HOME; return require('../src/keepassxc'); })();
  await withVault(c => c.request('lock-database').catch(() => {}));
  await sleep(500);
  await ff.call('navigate', { tabId: again, url: `${site}/login` });
  r = await kc.call('login', { tabId: again });
  check('a locked KeePassXC says so', r.err && /locked/.test(r.text), r.text);
})().catch(e => { failed++; console.error('ERROR', e); }).finally(async () => {
  if (process.env.SHOT) try { sh('import', '-window', 'root', process.env.SHOT); } catch (e) { /* no screenshot */ }
  for (const p of procs.reverse()) { try { process.kill(p.spawnargs[0].includes('mcp-') ? p.pid : -p.pid, 'SIGTERM'); } catch (e) { /* gone */ } }
  await sleep(1500);
  if (process.env.KEEP) console.log('kept ' + T); else fs.rmSync(T, { recursive: true, force: true });
  console.log(failed ? `${failed} FAILED` : 'all passed');
  process.exit(failed ? 1 : 0);
});
