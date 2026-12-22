// The desktop the end-to-end tests run on: a screen of their own (Xvfb with i3), a throwaway home, a D-Bus session,
// the real KeePassXC with a made-up database, and both browsers with the built extension. Nothing here reaches the
// user's own display, home, browser or password manager. Processes are stopped by the ids saved here.
import { execFileSync, spawn } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { Browser, sleep, until } from '../../extension/test/harness.mjs';

export { sleep, until };
export const ROOT = path.join(import.meta.dirname, '../..');

// Made up. The password has every kind of character that is written differently somewhere.
export const SECRETS = {
  password: 'c0rrect "horse" <b&t>/é+await 9', key: 'sk-test-1234567890abcdef', field: 'extra-value-777',
  dup1: 'dupsecret-one', dup2: 'dupsecret-two', bank: 'banksecret-1', seed: 'JBSWY3DPEHPK3PXP',
};

export class Rig {
  constructor() {
    this.T = fs.mkdtempSync(path.join(os.tmpdir(), 'ye-')); // short: the path of a socket has 108 bytes at most
    // Whatever goes wrong in a test, it must not end at the KeePassXC of whoever runs it.
    const real = `/run/user/${process.getuid()}`;
    for (const d of ['app/org.keepassxc.KeePassXC/', '']) if (fs.existsSync(`${real}/${d}org.keepassxc.KeePassXC.BrowserServer`)) throw new Error(`a real KeePassXC is open here (${real}); close it, or run this as another user`);
    this.home = `${this.T}/home`; this.trace = `${this.T}/trace`; this.config = `${this.T}/conf`;
    for (const d of ['conf/chromium', 'home/.mozilla/firefox', 'tmp', 'run', 'trace', 'agents']) fs.mkdirSync(`${this.T}/${d}`, { recursive: true, mode: 0o700 });
    // ygg refuses to be installed from a temporary folder, so it lies in the repository.
    this.bin = fs.mkdtempSync(path.join(ROOT, 'packaging/build/e2e-'));
    this.ygg = `${this.bin}/ygg`;
    fs.copyFileSync(path.join(ROOT, 'packaging/build/ygg'), this.ygg); fs.chmodSync(this.ygg, 0o755);
    this.procs = []; this.traces = 0; this.said = ''; this.browsers = [];
    // Only system programs and a fake codex, so that no agent of the user is found.
    this.env = { PATH: `${this.T}/agents:/usr/bin:/bin`, XDG_CONFIG_HOME: this.config, XDG_STATE_HOME: `${this.T}/state`, LANG: 'C.UTF-8', USER: 'yggtest', HOME: this.home, TMPDIR: `${this.T}/tmp`, XDG_RUNTIME_DIR: `${this.T}/run`,
      I3SOCK: `${this.T}/i3.sock`, NO_AT_BRIDGE: '1', QT_QPA_PLATFORM: 'xcb', DBUS_SESSION_BUS_ADDRESS: `unix:path=${this.T}/run/bus` };
    fs.writeFileSync(`${this.T}/agents/codex`, `#!${process.execPath}
const fs = require('fs'), file = ${JSON.stringify(`${this.T}/codex.json`)}, [, verb, ...args] = process.argv.slice(2);
const list = fs.existsSync(file) ? JSON.parse(fs.readFileSync(file)) : [];
if (verb === 'list') console.log(JSON.stringify(list));
if (verb === 'remove') fs.rmSync(file);
if (verb === 'add') {
  const i = args.indexOf('--'), env = {};
  for (let j = 1; j < i; j += 2) { const [k, ...v] = args[j + 1].split('='); env[k] = v.join('='); }
  fs.writeFileSync(file, JSON.stringify([{ name: args[0], transport: { type: 'stdio', command: args[i + 1], args: args.slice(i + 2), env } }]));
}
`, { mode: 0o755 });
    process.on('exit', () => this.kill('SIGKILL'));
  }

  start(cmd, args, extra = {}, options = {}) {
    const log = fs.openSync(`${this.T}/tmp/${path.basename(cmd)}.log`, 'a');
    const p = spawn(cmd, args, { env: { ...this.env, ...extra }, stdio: ['pipe', log, log], detached: true, ...options });
    fs.closeSync(log);
    this.procs.push(p);
    return p;
  }
  kill(signal) { for (const p of this.procs) if (p.pid && p.exitCode === null && p.signalCode === null) try { process.kill(-p.pid, signal); } catch { /* gone */ } }
  sh(cmd, ...args) { return execFileSync(cmd, args, { env: this.env, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trim(); }
  i3(...a) { return this.sh('i3-msg', '-s', `${this.T}/i3.sock`, ...a); }

  async desktop() {
    // Never :0, which is somebody's screen. If the number is taken, Xvfb ends and the wait below fails.
    this.env.DISPLAY = ':' + (100 + process.pid % 900);
    const x = this.start('Xvfb', [this.env.DISPLAY, '-screen', '0', '1600x1000x24', '-nolisten', 'tcp']);
    await until('Xvfb', () => { if (x.exitCode !== null) throw new Error('Xvfb did not start'); return this.sh('xdotool', 'getdisplaygeometry'); });
    // D-Bus starts dunst for the notifications. They must not lie on the toolbar.
    fs.mkdirSync(`${this.config}/dunst`, { recursive: true });
    fs.writeFileSync(`${this.config}/dunst/dunstrc`, '[global]\norigin = bottom-left\n');
    this.start('dbus-daemon', ['--session', '--nofork', '--address=' + this.env.DBUS_SESSION_BUS_ADDRESS]);
    fs.writeFileSync(`${this.T}/i3.conf`, `font pango:monospace 8\nipc-socket ${this.T}/i3.sock\nfocus_follows_mouse no\nfocus_on_window_activation focus\nfor_window [class="KeePassXC"] floating enable\n`);
    this.start('i3', ['-c', `${this.T}/i3.conf`], { I3SOCK: '' });
    await until('i3', () => fs.existsSync(`${this.T}/i3.sock`) && this.i3('-t', 'get_version'));
  }

  async keepassxc(entries) {
    const x = s => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/"/g, '&quot;');
    const id = s => Buffer.from(s.padEnd(16, '0')).toString('base64');
    const entry = ([name, f]) => `<Entry><UUID>${id(name)}</UUID>${Object.entries(f).map(([k, v]) => `<String><Key>${k}</Key><Value>${x(v)}</Value></String>`).join('')}</Entry>`;
    fs.writeFileSync(`${this.T}/db.xml`, `<?xml version="1.0"?><KeePassFile><Meta><Generator>t</Generator></Meta><Root><Group><UUID>${id('root')}</UUID><Name>Root</Name>${Object.entries(entries).map(entry).join('')}</Group></Root></KeePassFile>`);
    execFileSync('keepassxc-cli', ['import', '-p', `${this.T}/db.xml`, `${this.T}/t.kdbx`], { env: { ...this.env, QT_QPA_PLATFORM: 'offscreen' }, input: 'testpass\ntestpass\n', stdio: ['pipe', 'ignore', 'ignore'] });
    fs.rmSync(`${this.T}/db.xml`);
    fs.writeFileSync(`${this.T}/kp.ini`, '[General]\nConfigVersion=2\nUpdateCheckMessageShown=true\n[GUI]\nCheckForUpdates=false\n[Browser]\nEnabled=true\nAlwaysAllowAccess=true\nUpdateBinaryPath=false\n');
    const p = this.start('keepassxc', ['--config', `${this.T}/kp.ini`, '--localconfig', `${this.T}/kpl.ini`, '--pw-stdin', `${this.T}/t.kdbx`]);
    p.stdin.end('testpass\n');
    await until('the socket of KeePassXC', () => fs.existsSync(`${this.T}/run/app/org.keepassxc.KeePassXC/org.keepassxc.KeePassXC.BrowserServer`));
    await until('the window of KeePassXC', () => this.sh('xdotool', 'search', '--onlyvisible', '--class', 'keepassxc'));
    await sleep(1500);
  }
  lockKeepassxc() { this.sh('gdbus', 'call', '--session', '--dest', 'org.keepassxc.KeePassXC.MainWindow', '--object-path', '/keepassxc', '--method', 'org.keepassxc.KeePassXC.MainWindow.lockAllDatabases'); }

  // --- ygg
  /** Every ygg process writes down its network calls. strace -D stays out of the way: ygg keeps its id. */
  strace(program, args) { return ['-D', '-f', '-qq', '-o', `${this.trace}/${++this.traces}`, '-e', 'trace=network', '-e', 'signal=none', '--', program, ...args]; }
  /** Browsers and agents start ygg themselves, so after the installation a script that does the same takes its place. */
  traceYgg() {
    this.swapped = true;
    fs.renameSync(this.ygg, this.ygg + '.real');
    fs.writeFileSync(this.ygg, `#!/bin/sh\nexec strace -D -f -qq -o '${this.trace}/p'$$ -e trace=network -e signal=none -- "$0.real" "$@"\n`, { mode: 0o755 });
  }
  /** Runs one command to its end: {code, out}. */
  run(args, { stdin = '', env = {} } = {}) {
    return new Promise(ok => {
      const [cmd, argv] = this.swapped ? [this.ygg, args] : ['strace', this.strace(this.ygg, args)];
      const p = spawn(cmd, argv, { env: { ...this.env, ...env }, cwd: this.home, stdio: 'pipe' });
      let out = '';
      for (const s of [p.stdout, p.stderr]) s.setEncoding('utf8').on('data', d => { out += d; this.said += d; });
      p.on('exit', code => setTimeout(() => ok({ code, out }), 50)); // a daemon it started may keep the pipes open
      p.stdin.on('error', () => {}); p.stdin.end(stdin);
    });
  }
  /** An agent: one ygg mcp process. */
  agent(name) { return this.mcp(this.ygg, ['mcp', '--agent', name], this.env); }
  /** Started the way Codex does it: its few variables, and what ygg install has put into its settings. */
  codex() {
    const [{ transport: t }] = JSON.parse(fs.readFileSync(`${this.T}/codex.json`));
    return this.mcp(t.command, t.args, { HOME: this.home, PATH: this.env.PATH, LANG: this.env.LANG, USER: this.env.USER, ...t.env });
  }
  mcp(command, args, env) {
    const p = spawn(command, args, { env, cwd: this.home, stdio: 'pipe', detached: true });
    this.procs.push(p);
    let buf = '', n = 0; const waiting = new Map();
    p.stderr.on('data', d => { this.said += d; });
    p.stdout.setEncoding('utf8').on('data', d => {
      this.said += d; buf += d;
      for (let i; (i = buf.indexOf('\n')) >= 0; buf = buf.slice(i + 1)) { const m = JSON.parse(buf.slice(0, i)); waiting.get(m.id)?.(m); waiting.delete(m.id); }
    });
    const rpc = (method, params) => new Promise(ok => { waiting.set(++n, ok); p.stdin.write(JSON.stringify({ jsonrpc: '2.0', id: n, method, params }) + '\n'); });
    const call = async (tool, args) => { const m = await rpc('tools/call', { name: tool, arguments: args }); return m.result?.structuredContent ?? m; };
    return { rpc, signIn: args => call('sign_in', args), command: args => call('run_with_secrets', args) };
  }

  /**
   * ygg on a terminal of its own, with somebody who reads and types. ygg takes answers only from a terminal window, so
   * the program that makes the terminal is a copy of python with the name of one; with plain, it keeps its own name.
   */
  terminal(args, { plain } = {}) {
    const xterm = `${this.T}/window/xterm`;
    if (!fs.existsSync(xterm)) { fs.mkdirSync(path.dirname(xterm)); fs.copyFileSync(fs.realpathSync('/usr/bin/python3'), xterm); fs.chmodSync(xterm, 0o755); }
    const p = spawn(plain ? 'python3' : xterm, ['-c', 'import os, pty, sys; sys.exit(os.waitstatus_to_exitcode(pty.spawn(sys.argv[1:])))', this.ygg, ...args], { env: { ...this.env, PYTHONHOME: '/usr' }, cwd: this.home, stdio: 'pipe', detached: true });
    this.procs.push(p);
    const t = { text: '', at: 0, ended: new Promise(ok => p.on('exit', ok)) };
    for (const s of [p.stdout, p.stderr]) s.setEncoding('utf8').on('data', d => { t.text += d; this.said += d; });
    t.sees = what => until(`"${what}" on the terminal`, () => { const i = t.text.indexOf(what, t.at); if (i < 0) return false; t.at = i + what.length; return true; });
    t.types = s => p.stdin.write(s);
    return t;
  }
  shot(file) { execFileSync('import', ['-window', 'root', file], { env: this.env }); }

  // --- browsers
  /** Chromium as a user starts it: no debugger, nothing that controls it. Only the mouse and the keyboard of the screen reach it. */
  async freeChromium() {
    const profile = `${this.T}/free`, hosts = 'NativeMessagingHosts', root = `${os.homedir()}/.cache/ms-playwright`;
    fs.mkdirSync(`${profile}/Default`, { recursive: true }); fs.mkdirSync(`${profile}/${hosts}`);
    fs.copyFileSync(`${this.config}/chromium/${hosts}/yggdrasil_host.json`, `${profile}/${hosts}/yggdrasil_host.json`);
    const id = JSON.parse(fs.readFileSync(path.join(ROOT, 'testdata/protocol/extension-ids.json'))).chromium[0];
    fs.writeFileSync(`${profile}/Default/Preferences`, JSON.stringify({ extensions: { pinned_extensions: [id] } })); // so that its button is on the toolbar
    const exe = process.env.YGG_CHROMIUM || fs.readdirSync(root).filter(d => /^chromium-\d+$/.test(d)).sort().map(d => `${root}/${d}/chrome-linux64/chrome`).filter(f => fs.existsSync(f)).pop();
    const p = this.start(exe, ['--no-sandbox', '--no-first-run', '--disable-gpu', '--disable-background-networking', '--disable-component-update', '--disable-sync', '--password-store=basic', `--user-data-dir=${profile}`, `--load-extension=${path.join(ROOT, 'extension/dist/chromium')}`, 'about:blank']);
    await until('the window of the free browser', () => this.sh('xdotool', 'search', '--onlyvisible', '--name', 'about:blank'), 40000);
    return {
      /** The toolbar moves things about. The number of open questions is the only thing in this red up there. */
      openPopup: async () => {
        const [x, y] = await until('the red number on the button', () => {
          const rgb = execFileSync('import', ['-window', 'root', '-depth', '8', 'rgb:-'], { env: this.env, maxBuffer: 1e8 });
          for (let y = 60; y < 110; y++) for (let x = 0; x < 1600; x++) { const i = 3 * (1600 * y + x); if (rgb[i] === 0xb3 && rgb[i + 1] === 0x26 && rgb[i + 2] === 0x1e) return [x, y]; }
          return null;
        });
        this.sh('xdotool', 'mousemove', String(x), String(y), 'click', '1');
      },
      quit: () => new Promise(ok => { p.on('exit', ok); process.kill(-p.pid, 'SIGTERM'); fs.rmSync(`${profile}/${hosts}`, { recursive: true }); }),
    };
  }
  async browser(kind) {
    const b = new RealBrowser(kind, this);
    this.browsers.push(b);
    return b.start();
  }

  async stop() {
    for (const b of this.browsers) await b.stop().catch(() => {});
    this.kill('SIGTERM');
    await until('everything to stop', () => this.procs.every(p => p.exitCode !== null || p.signalCode !== null), 5000).catch(() => {});
    this.kill('SIGKILL');
    fs.rmSync(this.bin, { recursive: true, force: true });
    if (process.env.YGG_KEEP) console.log('kept', this.T); else fs.rmSync(this.T, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
  }
}

/** The extension's test browser, but visible, in the shared home, and connected to the real ygg. */
class RealBrowser extends Browser {
  constructor(kind, rig) {
    super(kind);
    this.rig = rig;
    this.daemon = { seen: [{ type: 'hello' }] }; // the harness waits for its fake daemon, which nobody calls here
  }
  spawn(cmd, args, extra) {
    const { home, env, config } = this.rig, ff = this.kind === 'firefox';
    const from = ff ? `${this.dir}/home/.mozilla/native-messaging-hosts` : `${this.dir}/profile/NativeMessagingHosts`;
    const to = ff ? `${home}/.mozilla/native-messaging-hosts` : `${config}/chromium/NativeMessagingHosts`;
    fs.copyFileSync(`${from}/yggdrasil_test_helper.json`, `${to}/yggdrasil_test_helper.json`);
    if (!ff) { // the normal place, where ygg install has put its manifest
      fs.rmSync(`${this.dir}/profile`, { recursive: true });
      fs.symlinkSync(`${config}/chromium`, `${this.dir}/profile`);
      args = args.map(a => a.startsWith('--user-data-dir=') ? `--user-data-dir=${config}/chromium` : a);
    }
    super.spawn(cmd, args.filter(a => !a.startsWith('--headless')), { ...extra, ...env, PATH: process.env.PATH });
  }
}
